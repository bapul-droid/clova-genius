package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultSchedulesNANDPath = "/etc/xiaozhi/schedules.json"
	defaultSchedulesRAMPath  = "/tmp/clova-mini-media-lab/schedules.json"
	schedulerTickInterval    = 1 * time.Second
	schedulerMissedGrace     = 15 * time.Minute
	schedulerDefaultSnooze   = 5 * time.Minute
	schedulerRingDuration    = 30 * time.Second
	schedulerAzanMaxDuration = 6 * time.Minute
	defaultAlarmVolume       = 80
)

// ScheduleKind distinguishes alarms, countdown timers, reminders, and auto-azan events.
type ScheduleKind string

const (
	KindAlarm    ScheduleKind = "alarm"
	KindTimer    ScheduleKind = "timer"
	KindReminder ScheduleKind = "reminder"
	KindAzan     ScheduleKind = "azan"
)

// RepeatRule defines recurrence for alarms and reminders.
type RepeatRule string

const (
	RepeatOnce     RepeatRule = "once"
	RepeatDaily    RepeatRule = "daily"
	RepeatWeekdays RepeatRule = "days"
)

// ScheduleItem represents a persistent alarm, timer, or reminder.
type ScheduleItem struct {
	ID            string       `json:"id"`
	Kind          ScheduleKind `json:"kind"`
	Label         string       `json:"label,omitempty"`
	Message       string       `json:"message,omitempty"`
	Enabled       bool         `json:"enabled"`
	Repeat        RepeatRule   `json:"repeat"`
	Hour          int          `json:"hour"`
	Minute        int          `json:"minute"`
	Days          []int        `json:"days,omitempty"` // 0=Sun..6=Sat
	FireAtUnix    int64        `json:"fire_at_unix,omitempty"`
	DurationSec   int          `json:"duration_sec,omitempty"`
	CreatedAtUnix int64        `json:"created_at_unix"`
	LastFiredKey  string       `json:"last_fired_key,omitempty"`
	LastMissedAt  string       `json:"last_missed_at,omitempty"`
	SnoozeUntil   int64        `json:"snooze_until,omitempty"`
}

type RingingEvent struct {
	ID        string       `json:"id"`
	Kind      ScheduleKind `json:"kind"`
	Label     string       `json:"label"`
	Message   string       `json:"message,omitempty"`
	StartedAt int64        `json:"started_at"`
}

type scheduleStoreFile struct {
	Version     int            `json:"version"`
	AlarmVolume int            `json:"alarm_volume,omitempty"`
	Items       []ScheduleItem `json:"items"`
}

// LocalScheduler runs inside ClovaApp (zero extra daemon) to manage persistent
// alarms, countdown timers, reminders, and integrated prayer-time auto-azan.
type LocalScheduler struct {
	mu           sync.Mutex
	items        []ScheduleItem
	alarmVolume  int
	writer       *DebouncedAtomicWriter
	nowFn        func() time.Time
	locFn        func() *time.Location
	prayerEvents func(now time.Time) []prayerDueEvent
	onFire       func(ctx context.Context, ev RingingEvent)

	ringing      *RingingEvent
	ringCancel   context.CancelFunc
	lastAzanKeys map[string]bool // "YYYY-MM-DD|subuh" -> prevents duplicate azan firing
	clockValid   bool
	missedCount  int
	firedCount   int
}

type prayerDueEvent struct {
	Key    string // "YYYY-MM-DD|subuh"
	Prayer string // "Subuh", "Dzuhur", ...
	At     time.Time
}

func resolveSchedulesPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_SCHEDULES_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultSchedulesRAMPath
	}
	return defaultSchedulesNANDPath
}

func clampAlertVolume(v, def int) int {
	if v <= 0 {
		return def
	}
	if v < 10 {
		return 10
	}
	if v > 100 {
		return 100
	}
	return v
}

func NewLocalScheduler(path string) *LocalScheduler {
	if strings.TrimSpace(path) == "" {
		path = resolveSchedulesPath()
	}
	s := &LocalScheduler{
		alarmVolume:  defaultAlarmVolume,
		writer:       NewDebouncedAtomicWriter(path, 0o644, 0),
		nowFn:        time.Now,
		locFn:        func() *time.Location { return time.FixedZone("WIB", 7*3600) },
		lastAzanKeys: make(map[string]bool),
	}
	s.load(path)
	return s
}

func (s *LocalScheduler) load(path string) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var sf scheduleStoreFile
	if json.Unmarshal(raw, &sf) == nil {
		s.items = sf.Items
		if sf.AlarmVolume > 0 {
			s.alarmVolume = clampAlertVolume(sf.AlarmVolume, defaultAlarmVolume)
		}
	}
}

func (s *LocalScheduler) persistLocked() {
	if s.writer == nil {
		return
	}
	raw, err := json.MarshalIndent(scheduleStoreFile{
		Version:     1,
		AlarmVolume: clampAlertVolume(s.alarmVolume, defaultAlarmVolume),
		Items:       s.items,
	}, "", "  ")
	if err == nil {
		_ = s.writer.WriteImmediate(raw)
	}
}

func (s *LocalScheduler) GetAlarmVolume() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clampAlertVolume(s.alarmVolume, defaultAlarmVolume)
}

func (s *LocalScheduler) SetAlarmVolume(v int) int {
	v = clampAlertVolume(v, defaultAlarmVolume)
	s.mu.Lock()
	s.alarmVolume = v
	s.persistLocked()
	s.mu.Unlock()
	return v
}

func newScheduleID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *LocalScheduler) SetTimezoneFunc(fn func() *time.Location) {
	s.mu.Lock()
	s.locFn = fn
	s.mu.Unlock()
}

func (s *LocalScheduler) SetPrayerProvider(fn func(now time.Time) []prayerDueEvent) {
	s.mu.Lock()
	s.prayerEvents = fn
	s.mu.Unlock()
}

func (s *LocalScheduler) SetOnFire(fn func(ctx context.Context, ev RingingEvent)) {
	s.mu.Lock()
	s.onFire = fn
	s.mu.Unlock()
}

func (s *LocalScheduler) currentLocalTime() time.Time {
	now := s.nowFn()
	if s.locFn != nil {
		if loc := s.locFn(); loc != nil {
			return now.In(loc)
		}
	}
	return now
}

func isClockValid(t time.Time) bool {
	yr := t.UTC().Year()
	return yr >= clockMinValidYear && yr <= clockMaxValidYear
}

// Add creates and persists a new alarm, timer, or reminder.
func (s *LocalScheduler) Add(in ScheduleItem) (ScheduleItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentLocalTime()
	if in.Kind == "" {
		in.Kind = KindAlarm
	}
	if in.Kind != KindAlarm && in.Kind != KindTimer && in.Kind != KindReminder {
		return ScheduleItem{}, fmt.Errorf("jenis jadwal tidak valid: %s", in.Kind)
	}
	if in.ID == "" {
		in.ID = newScheduleID(string(in.Kind))
	}
	in.Label = strings.TrimSpace(in.Label)
	in.Message = strings.TrimSpace(in.Message)
	in.Enabled = true
	in.CreatedAtUnix = now.Unix()

	switch in.Kind {
	case KindTimer:
		if in.DurationSec <= 0 {
			return ScheduleItem{}, errors.New("duration_sec timer harus > 0")
		}
		in.Repeat = RepeatOnce
		target := now.Add(time.Duration(in.DurationSec) * time.Second)
		in.FireAtUnix = target.Unix()
		in.Hour = target.Hour()
		in.Minute = target.Minute()
		if in.Label == "" {
			in.Label = fmt.Sprintf("Timer %s", formatDurationID(in.DurationSec))
		}
	case KindAlarm, KindReminder:
		if in.Repeat == "" {
			if len(in.Days) > 0 {
				in.Repeat = RepeatWeekdays
			} else {
				in.Repeat = RepeatOnce
			}
		}
		if in.FireAtUnix > 0 && in.Hour == 0 && in.Minute == 0 {
			t := time.Unix(in.FireAtUnix, 0).In(now.Location())
			in.Hour = t.Hour()
			in.Minute = t.Minute()
		}
		if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
			return ScheduleItem{}, errors.New("jam (0-23) atau menit (0-59) tidak valid")
		}
		if in.Repeat == RepeatWeekdays {
			in.Days = normalizeDays(in.Days)
			if len(in.Days) == 0 {
				return ScheduleItem{}, errors.New("daftar hari diperlukan untuk jadwal mingguan")
			}
		}
		if in.Repeat == RepeatOnce && in.FireAtUnix == 0 {
			cand := time.Date(now.Year(), now.Month(), now.Day(), in.Hour, in.Minute, 0, 0, now.Location())
			if !cand.After(now) {
				cand = cand.Add(24 * time.Hour)
			}
			in.FireAtUnix = cand.Unix()
		}
		if in.Label == "" {
			if in.Kind == KindReminder && in.Message != "" {
				in.Label = in.Message
			} else {
				in.Label = fmt.Sprintf("%s %02d:%02d", strings.Title(string(in.Kind)), in.Hour, in.Minute)
			}
		}
	}

	s.items = append(s.items, in)
	s.persistLocked()
	return in, nil
}

// Update modifies an existing schedule item by ID.
func (s *LocalScheduler) Update(id string, enabled *bool, label, message *string, hour, minute *int, repeat *RepeatRule, days []int) (ScheduleItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID != id {
			continue
		}
		it := &s.items[i]
		if enabled != nil {
			it.Enabled = *enabled
			if !*enabled {
				it.SnoozeUntil = 0
			}
		}
		if label != nil {
			it.Label = strings.TrimSpace(*label)
		}
		if message != nil {
			it.Message = strings.TrimSpace(*message)
		}
		if hour != nil && *hour >= 0 && *hour <= 23 {
			it.Hour = *hour
		}
		if minute != nil && *minute >= 0 && *minute <= 59 {
			it.Minute = *minute
		}
		if repeat != nil && *repeat != "" {
			it.Repeat = *repeat
		}
		if days != nil {
			it.Days = normalizeDays(days)
		}
		if it.Repeat == RepeatOnce && it.Kind != KindTimer && it.Enabled {
			now := s.currentLocalTime()
			cand := time.Date(now.Year(), now.Month(), now.Day(), it.Hour, it.Minute, 0, 0, now.Location())
			if !cand.After(now) {
				cand = cand.Add(24 * time.Hour)
			}
			it.FireAtUnix = cand.Unix()
			it.LastFiredKey = ""
		}
		s.persistLocked()
		return *it, nil
	}
	return ScheduleItem{}, fmt.Errorf("jadwal tidak ditemukan: %s", id)
}

// Delete removes a schedule item by ID or label match.
func (s *LocalScheduler) Delete(idOrLabel string) (ScheduleItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(idOrLabel))
	for i, it := range s.items {
		if strings.ToLower(it.ID) == q || (q != "" && strings.Contains(strings.ToLower(it.Label), q)) {
			removed := it
			s.items = append(s.items[:i], s.items[i+1:]...)
			s.persistLocked()
			return removed, true
		}
	}
	return ScheduleItem{}, false
}

// List returns all schedules plus active ringing state and remaining seconds for timers.
func (s *LocalScheduler) List(kindFilter string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.currentLocalTime()
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	out := make([]map[string]any, 0, len(s.items))
	for _, it := range s.items {
		if kf != "" && kf != "all" && string(it.Kind) != kf {
			continue
		}
		m := map[string]any{
			"id":              it.ID,
			"kind":            it.Kind,
			"label":           it.Label,
			"message":         it.Message,
			"enabled":         it.Enabled,
			"repeat":          it.Repeat,
			"hour":            it.Hour,
			"minute":          it.Minute,
			"time":            fmt.Sprintf("%02d:%02d", it.Hour, it.Minute),
			"days":            it.Days,
			"fire_at_unix":    it.FireAtUnix,
			"duration_sec":    it.DurationSec,
			"last_fired_key":  it.LastFiredKey,
			"last_missed_at":  it.LastMissedAt,
			"snooze_until":    it.SnoozeUntil,
		}
		if it.Kind == KindTimer && it.Enabled && it.FireAtUnix > 0 {
			rem := it.FireAtUnix - now.Unix()
			if rem < 0 {
				rem = 0
			}
			m["remaining_sec"] = rem
		}
		out = append(out, m)
	}
	var ringCopy *RingingEvent
	if s.ringing != nil {
		cp := *s.ringing
		ringCopy = &cp
	}
	return map[string]any{
		"ok":           true,
		"clock_valid":  isClockValid(now),
		"local_time":   now.Format("2006-01-02 15:04:05 MST"),
		"count":        len(out),
		"items":        out,
		"ringing":      ringCopy,
		"alarm_volume": clampAlertVolume(s.alarmVolume, defaultAlarmVolume),
		"fired_count":  s.firedCount,
		"missed_count": s.missedCount,
	}
}

// TriggerPreview starts an interruptible preview (alarm/timer/reminder/azan) tracked
// in s.ringing so Dismiss() or a subsequent trigger stops it cleanly.
func (s *LocalScheduler) TriggerPreview(ctx context.Context, ev RingingEvent, maxDur time.Duration) {
	if maxDur <= 0 {
		maxDur = 12 * time.Second
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	onFire := s.onFire
	if onFire == nil {
		s.mu.Unlock()
		return
	}
	if s.ringCancel != nil {
		s.ringCancel()
	}
	rCtx, rCancel := context.WithTimeout(ctx, maxDur)
	evCopy := ev
	if evCopy.StartedAt == 0 {
		evCopy.StartedAt = time.Now().Unix()
	}
	s.ringing = &evCopy
	s.ringCancel = rCancel
	s.mu.Unlock()

	go func(c context.Context, cancel context.CancelFunc, e RingingEvent) {
		defer cancel()
		onFire(c, e)
		s.mu.Lock()
		if s.ringing != nil && s.ringing.ID == e.ID {
			s.ringing = nil
			s.ringCancel = nil
		}
		s.mu.Unlock()
	}(rCtx, rCancel, evCopy)
}

// Dismiss stops any currently ringing alarm/timer/reminder/azan.
func (s *LocalScheduler) Dismiss() bool {
	s.mu.Lock()
	cancel := s.ringCancel
	wasRinging := s.ringing != nil
	s.ringing = nil
	s.ringCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return wasRinging
}

// Snooze stops the current ringing alarm and reschedules it after minutes (default 5).
func (s *LocalScheduler) Snooze(minutes int) (time.Time, bool) {
	if minutes <= 0 || minutes > 60 {
		minutes = int(schedulerDefaultSnooze / time.Minute)
	}
	s.mu.Lock()
	if s.ringing == nil {
		s.mu.Unlock()
		return time.Time{}, false
	}
	ringID := s.ringing.ID
	cancel := s.ringCancel
	s.ringing = nil
	s.ringCancel = nil
	now := s.currentLocalTime()
	until := now.Add(time.Duration(minutes) * time.Minute)
	for i := range s.items {
		if s.items[i].ID == ringID {
			s.items[i].SnoozeUntil = until.Unix()
			s.items[i].Enabled = true
			s.persistLocked()
			break
		}
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return until, true
}

func (s *LocalScheduler) IsRinging() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ringing != nil
}

// Start runs the lightweight background tick loop inside ClovaApp (no extra daemon).
func (s *LocalScheduler) Start(ctx context.Context) {
	go func() {
		tk := time.NewTicker(schedulerTickInterval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				s.Dismiss()
				return
			case <-tk.C:
				s.Tick(ctx)
			}
		}
	}()
}

// Tick evaluates due schedules, missed schedules, snoozes, and prayer auto-azan.
// Exported for deterministic unit/integration testing without sleeping.
func (s *LocalScheduler) Tick(ctx context.Context) []RingingEvent {
	s.mu.Lock()
	now := s.currentLocalTime()
	if !isClockValid(now) {
		s.clockValid = false
		s.mu.Unlock()
		return nil
	}
	s.clockValid = true

	var due []RingingEvent
	changed := false
	minKey := now.Format("2006-01-02 15:04")
	weekday := int(now.Weekday())

	for i := range s.items {
		it := &s.items[i]
		if !it.Enabled {
			continue
		}

		// 1. Active snooze takes precedence
		if it.SnoozeUntil > 0 {
			if now.Unix() >= it.SnoozeUntil {
				it.SnoozeUntil = 0
				it.LastFiredKey = "snooze:" + minKey
				due = append(due, RingingEvent{
					ID:        it.ID,
					Kind:      it.Kind,
					Label:     it.Label,
					Message:   it.Message,
					StartedAt: now.Unix(),
				})
				changed = true
			}
			continue
		}

		// 2. Countdown timer (exact second precision)
		if it.Kind == KindTimer {
			if it.FireAtUnix > 0 && now.Unix() >= it.FireAtUnix {
				late := now.Unix() - it.FireAtUnix
				it.Enabled = false
				it.LastFiredKey = fmt.Sprintf("timer:%d", it.FireAtUnix)
				changed = true
				if late > int64(schedulerMissedGrace/time.Second) {
					it.LastMissedAt = now.Format(time.RFC3339)
					s.missedCount++
				} else {
					due = append(due, RingingEvent{
						ID:        it.ID,
						Kind:      it.Kind,
						Label:     it.Label,
						Message:   it.Message,
						StartedAt: now.Unix(),
					})
				}
			}
			continue
		}

		// 3. One-shot alarm or reminder
		if it.Repeat == RepeatOnce {
			if it.FireAtUnix > 0 && now.Unix() >= it.FireAtUnix {
				if it.LastFiredKey == minKey {
					continue
				}
				late := now.Unix() - it.FireAtUnix
				it.Enabled = false
				it.LastFiredKey = minKey
				changed = true
				if late > int64(schedulerMissedGrace/time.Second) {
					it.LastMissedAt = now.Format(time.RFC3339)
					s.missedCount++
				} else {
					due = append(due, RingingEvent{
						ID:        it.ID,
						Kind:      it.Kind,
						Label:     it.Label,
						Message:   it.Message,
						StartedAt: now.Unix(),
					})
				}
			}
			continue
		}

		// 4. Recurring daily / day-of-week alarm or reminder
		if it.Repeat == RepeatWeekdays && !containsInt(it.Days, weekday) {
			continue
		}
		if now.Hour() == it.Hour && now.Minute() == it.Minute {
			if it.LastFiredKey != minKey {
				it.LastFiredKey = minKey
				changed = true
				due = append(due, RingingEvent{
					ID:        it.ID,
					Kind:      it.Kind,
					Label:     it.Label,
					Message:   it.Message,
					StartedAt: now.Unix(),
				})
			}
		}
	}

	// 5. Integrated Prayer Time Auto-Azan (only enabled prayers returned by provider)
	if s.prayerEvents != nil {
		for _, pe := range s.prayerEvents(now) {
			if s.lastAzanKeys[pe.Key] {
				continue
			}
			diff := now.Sub(pe.At)
			if diff >= 0 && diff < 60*time.Second {
				s.lastAzanKeys[pe.Key] = true
				due = append(due, RingingEvent{
					ID:        "azan_" + pe.Key,
					Kind:      KindAzan,
					Label:     "Waktu Salat " + pe.Prayer,
					Message:   fmt.Sprintf("Telah masuk waktu salat %s.", pe.Prayer),
					StartedAt: now.Unix(),
				})
			}
		}
		// Keep map bounded across days
		if len(s.lastAzanKeys) > 32 {
			todayPrefix := now.Format("2006-01-02")
			for k := range s.lastAzanKeys {
				if !strings.HasPrefix(k, todayPrefix) {
					delete(s.lastAzanKeys, k)
				}
			}
		}
	}

	if changed {
		s.persistLocked()
	}

	onFire := s.onFire
	var fired []RingingEvent
	for _, ev := range due {
		s.firedCount++
		fired = append(fired, ev)
		if onFire != nil {
			if s.ringCancel != nil {
				s.ringCancel()
			}
			dur := schedulerRingDuration
			if ev.Kind == KindAzan {
				dur = schedulerAzanMaxDuration
			}
			rCtx, rCancel := context.WithTimeout(ctx, dur)
			evCopy := ev
			s.ringing = &evCopy
			s.ringCancel = rCancel
			go func(c context.Context, cancel context.CancelFunc, e RingingEvent) {
				defer cancel()
				onFire(c, e)
				s.mu.Lock()
				if s.ringing != nil && s.ringing.ID == e.ID {
					s.ringing = nil
					s.ringCancel = nil
				}
				s.mu.Unlock()
			}(rCtx, rCancel, evCopy)
		}
	}
	s.mu.Unlock()
	return fired
}

// ---------- Synthesized 48 kHz Stereo PCM Chimes (0 NAND bytes, MIT/original) ----------

// synthesizeAlarmChime48k generates a clear, high-headroom melodic chime for alarms/timers/reminders
// tuned for small-speaker clarity (~-1.5 dBFS peak, soft-limited, zero clipping).
func synthesizeAlarmChime48k(kind ScheduleKind) []byte {
	switch kind {
	case KindAzan:
		return synthesizeAzanChime48k()
	case KindReminder:
		// Warm ascending major triad (C5-E5-G5-C6)
		return synthesizeNotes48k([]noteSpec{
			{523.25, 200, 0.80}, {0, 40, 0},
			{659.25, 200, 0.84}, {0, 40, 0},
			{783.99, 240, 0.86}, {0, 40, 0},
			{1046.50, 400, 0.86},
		})
	case KindTimer:
		// Crisp double-pulse countdown bell (A5-E6)
		return synthesizeNotes48k([]noteSpec{
			{880.0, 160, 0.86}, {0, 65, 0},
			{1318.5, 160, 0.88}, {0, 110, 0},
			{880.0, 160, 0.86}, {0, 65, 0},
			{1318.5, 300, 0.88},
		})
	default:
		// Clear, energetic wake alarm motif (D5-F#5-A5-D6)
		return synthesizeNotes48k([]noteSpec{
			{587.33, 200, 0.86}, {0, 45, 0},
			{739.99, 200, 0.88}, {0, 45, 0},
			{880.00, 220, 0.90}, {0, 45, 0},
			{1174.66, 380, 0.90},
		})
	}
}

// synthesizeAzanChime48k generates an original, serene Maqam Hijaz resonant bell/chime
// used only as offline fallback when local compressed Azan audio files are unavailable.
func synthesizeAzanChime48k() []byte {
	// Maqam Hijaz intervals on D4: D4 (293.66), Eb4 (311.13), F#4 (369.99), G4 (392.00), A4 (440.00)
	return synthesizeNotes48k([]noteSpec{
		{293.66, 420, 0.78}, {0, 60, 0},
		{369.99, 360, 0.82}, {0, 40, 0},
		{392.00, 460, 0.85}, {0, 60, 0},
		{440.00, 580, 0.85}, {0, 100, 0},
		{392.00, 320, 0.80}, {0, 40, 0},
		{369.99, 320, 0.80}, {0, 40, 0},
		{311.13, 360, 0.78}, {0, 50, 0},
		{293.66, 750, 0.78},
	})
}

type noteSpec struct {
	freqHz float64
	durMs  int
	amp    float64
}

func synthesizeNotes48k(notes []noteSpec) []byte {
	const (
		sr         = 48000
		peakTarget = 30500.0 // -0.62 dBFS ceiling, safe headroom below 32767
		harmNorm   = 1.25    // actual crest of 4-harmonic bell sum (~1.22)
	)
	totalSamples := 0
	for _, n := range notes {
		totalSamples += (sr * n.durMs) / 1000
	}
	out := make([]byte, totalSamples*4)
	off := 0
	for _, n := range notes {
		cnt := (sr * n.durMs) / 1000
		if n.freqHz <= 0 || n.amp <= 0 {
			off += cnt * 4
			continue
		}
		attack := sr / 125 // 8ms crisp attack
		if attack > cnt/4 {
			attack = cnt / 4
		}
		release := sr / 80 // 12.5ms click-free release
		if release > cnt/3 {
			release = cnt / 3
		}
		for i := 0; i < cnt; i++ {
			t := float64(i) / float64(sr)
			pos := float64(i) / float64(cnt)
			// Fuller sustain body so small speaker reproduces strong perceived loudness
			env := 0.62 + 0.38*math.Exp(-2.2*pos)
			if i < attack && attack > 0 {
				env *= float64(i) / float64(attack)
			}
			if rem := cnt - i; rem < release && release > 0 {
				env *= float64(rem) / float64(release)
			}
			// Rich 4-harmonic bell timbre normalized to [-1, 1]
			sig := (math.Sin(2*math.Pi*n.freqHz*t) +
				0.38*math.Sin(2*math.Pi*n.freqHz*2*t) +
				0.20*math.Sin(2*math.Pi*n.freqHz*3*t) +
				0.08*math.Sin(2*math.Pi*n.freqHz*4*t)) / harmNorm
			norm := sig * env * n.amp
			// Soft limiter guarantees zero hard clipping
			if norm > 0.92 || norm < -0.92 {
				norm = math.Tanh(norm)
			}
			v := math.Round(norm * peakTarget)
			if v > 32767 {
				v = 32767
			} else if v < -32768 {
				v = -32768
			}
			s16 := uint16(int16(v))
			binary.LittleEndian.PutUint16(out[off:off+2], s16)
			binary.LittleEndian.PutUint16(out[off+2:off+4], s16)
			off += 4
		}
	}
	return out
}

// ---------- Helpers ----------

func normalizeDays(days []int) []int {
	seen := make(map[int]bool)
	var out []int
	for _, d := range days {
		if d >= 0 && d <= 6 && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Ints(out)
	return out
}

func parseDaysArg(v any) []int {
	if v == nil {
		return nil
	}
	dayMap := map[string]int{
		"minggu": 0, "ahad": 0, "sun": 0, "sunday": 0,
		"senin": 1, "mon": 1, "monday": 1,
		"selasa": 2, "tue": 2, "tuesday": 2,
		"rabu": 3, "wed": 3, "wednesday": 3,
		"kamis": 4, "thu": 4, "thursday": 4,
		"jumat": 5, "jum'at": 5, "fri": 5, "friday": 5,
		"sabtu": 6, "sat": 6, "saturday": 6,
	}
	var raw []int
	switch x := v.(type) {
	case []any:
		for _, el := range x {
			switch e := el.(type) {
			case float64:
				raw = append(raw, int(e))
			case int:
				raw = append(raw, e)
			case string:
				if d, ok := dayMap[strings.ToLower(strings.TrimSpace(e))]; ok {
					raw = append(raw, d)
				} else if n, err := strconv.Atoi(strings.TrimSpace(e)); err == nil {
					raw = append(raw, n)
				}
			}
		}
	case string:
		for _, tok := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
			t := strings.ToLower(strings.TrimSpace(tok))
			if d, ok := dayMap[t]; ok {
				raw = append(raw, d)
			} else if n, err := strconv.Atoi(t); err == nil {
				raw = append(raw, n)
			}
		}
	}
	return normalizeDays(raw)
}

func parseHHMM(s string) (int, int, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ".", ":"))
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func formatDurationID(sec int) string {
	if sec < 60 {
		return fmt.Sprintf("%d detik", sec)
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%d jam", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%d menit", m))
	}
	if s > 0 {
		parts = append(parts, fmt.Sprintf("%d detik", s))
	}
	return strings.Join(parts, " ")
}

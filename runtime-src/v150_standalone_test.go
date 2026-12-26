package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestV150WeatherCacheStaleFallbackAndLocationSync(t *testing.T) {
	dir := t.TempDir()
	locPath := filepath.Join(dir, "location.json")
	t.Setenv("CLOVA_LOCATION_PATH", locPath)

	calls := 0
	failNext := false
	fakeNow := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	ws := NewWeatherService(nil)
	ws.nowFn = func() time.Time { return fakeNow }
	ws.runner = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		calls++
		if failNext {
			return nil, []byte(`{"ok":false,"error":"network unreachable"}`), errors.New("exit 1")
		}
		if len(args) > 0 && args[0] == "geocode" {
			return []byte(`{"ok":true,"results":[{"name":"Bandung","admin1":"Jawa Barat","country":"Indonesia","latitude":-6.9175,"longitude":107.6191,"timezone":"Asia/Jakarta"}]}`), nil, nil
		}
		return []byte(`{"ok":true,"provider":"open-meteo","location":{"name":"Bandung","latitude":-6.9175,"longitude":107.6191,"timezone":"Asia/Jakarta"},"current":{"temperature_c":24.5,"condition":"Cerah berawan"},"daily":[{"date":"2026-12-23","temp_min_c":19.0,"temp_max_c":27.0}]}`), nil, nil
	}

	ps := NewPrayerService(filepath.Join(dir, "prayer.json"), ws.GetLocation())
	ws.SetOnLocationChange(ps.SyncLocation)

	// 1. Set location by name (auto-geocodes & persists & syncs prayer location)
	saved, err := ws.SetLocation(context.Background(), WeatherLocation{Name: "Bandung"})
	if err != nil {
		t.Fatalf("SetLocation failed: %v", err)
	}
	if saved.Name != "Bandung" || ps.GetConfig().Location.Name != "Bandung" {
		t.Fatalf("expected Bandung synced to prayer, got %+v / %+v", saved, ps.GetConfig().Location)
	}

	// 2. Fresh fetch -> cached hit within TTL -> stale fallback when network fails
	calls = 0
	r1, err := ws.GetWeather(context.Background(), "", "now", 5)
	if err != nil || r1["cached"] != false || calls != 1 {
		t.Fatalf("expected fresh fetch (calls=1), got err=%v calls=%d cached=%v", err, calls, r1["cached"])
	}
	r2, err := ws.GetWeather(context.Background(), "", "tomorrow", 5)
	if err != nil || r2["cached"] != true || calls != 1 {
		t.Fatalf("expected cache hit (calls=1), got err=%v calls=%d cached=%v", err, calls, r2["cached"])
	}

	// Advance beyond 15m TTL and simulate network outage -> stale fallback must succeed
	fakeNow = fakeNow.Add(20 * time.Minute)
	failNext = true
	r3, err := ws.GetWeather(context.Background(), "", "forecast", 5)
	if err != nil || r3["stale"] != true {
		t.Fatalf("expected stale cache fallback on network failure, got err=%v stale=%v", err, r3["stale"])
	}

	// 3. Persistence across reload
	wsReload := NewWeatherService(nil)
	if wsReload.GetLocation().Name != "Bandung" {
		t.Fatalf("expected persisted location Bandung after reload, got %+v", wsReload.GetLocation())
	}
}

func TestV150SchedulerAlarmsTimersRemindersPersistenceAndGuards(t *testing.T) {
	dir := t.TempDir()
	schedPath := filepath.Join(dir, "schedules.json")
	wib := time.FixedZone("WIB", 7*3600)

	curTime := time.Date(2026, 12, 23, 6, 59, 50, 0, wib) // Wednesday (Weekday=3)
	sched := NewLocalScheduler(schedPath)
	sched.nowFn = func() time.Time { return curTime }
	sched.SetTimezoneFunc(func() *time.Location { return wib })

	var firedMu sync.Mutex
	var fired []RingingEvent
	sched.SetOnFire(func(ctx context.Context, ev RingingEvent) {
		firedMu.Lock()
		fired = append(fired, ev)
		firedMu.Unlock()
	})

	// Add daily alarm at 07:00, weekday alarm (Wed=3) at 07:00, timer 30s, reminder at 07:01
	aDaily, err := sched.Add(ScheduleItem{Kind: KindAlarm, Label: "Bangun Pagi", Repeat: RepeatDaily, Hour: 7, Minute: 0})
	if err != nil {
		t.Fatalf("add daily alarm: %v", err)
	}
	_, err = sched.Add(ScheduleItem{Kind: KindAlarm, Label: "Rapat Rabu", Repeat: RepeatWeekdays, Days: []int{3}, Hour: 7, Minute: 0})
	if err != nil {
		t.Fatalf("add weekday alarm: %v", err)
	}
	_, err = sched.Add(ScheduleItem{Kind: KindTimer, Label: "Rebus Telur", DurationSec: 30})
	if err != nil {
		t.Fatalf("add timer: %v", err)
	}
	_, err = sched.Add(ScheduleItem{Kind: KindReminder, Label: "Minum Obat", Message: "Waktunya minum vitamin", Repeat: RepeatOnce, Hour: 7, Minute: 1})
	if err != nil {
		t.Fatalf("add reminder: %v", err)
	}

	// 1. Invalid clock (1970) must NOT fire anything
	curTime = time.Date(1970, 1, 1, 7, 0, 0, 0, wib)
	if got := sched.Tick(context.Background()); len(got) != 0 {
		t.Fatalf("expected 0 fires on invalid clock, got %d", len(got))
	}

	// 2. Reboot persistence check: reload from disk
	sched2 := NewLocalScheduler(schedPath)
	sched2.nowFn = func() time.Time { return curTime }
	sched2.SetTimezoneFunc(func() *time.Location { return wib })
	list := sched2.List("all")
	if list["count"].(int) != 4 {
		t.Fatalf("expected 4 persisted schedules after reload, got %v", list["count"])
	}

	// 3. Fire at 07:00:05 -> both daily & Wednesday alarms fire ONCE; repeated ticks in same minute must NOT double-fire
	curTime = time.Date(2026, 12, 23, 7, 0, 5, 0, wib)
	got1 := sched2.Tick(context.Background())
	if len(got1) != 2 {
		t.Fatalf("expected 2 alarms at 07:00, got %d: %+v", len(got1), got1)
	}
	// Duplicate prevention even if NTP steps back 2s within same minute
	curTime = time.Date(2026, 12, 23, 7, 0, 3, 0, wib)
	if gotDup := sched2.Tick(context.Background()); len(gotDup) != 0 {
		t.Fatalf("expected 0 duplicate fires in same minute, got %d", len(gotDup))
	}

	// 4. Timer (30s from 06:59:50 = 07:00:20) fires at 07:00:20
	curTime = time.Date(2026, 12, 23, 7, 0, 20, 0, wib)
	gotTimer := sched2.Tick(context.Background())
	if len(gotTimer) != 1 || gotTimer[0].Kind != KindTimer {
		t.Fatalf("expected timer fire at 07:00:20, got %+v", gotTimer)
	}

	// 5. Missed schedule (>15m late): jump to 07:30 -> reminder at 07:01 must be marked missed, not fired!
	curTime = time.Date(2026, 12, 23, 7, 30, 0, 0, wib)
	gotMissed := sched2.Tick(context.Background())
	if len(gotMissed) != 0 {
		t.Fatalf("expected 0 fires for missed reminder (>15m late), got %+v", gotMissed)
	}
	if sched2.List("all")["missed_count"].(int) != 1 {
		t.Fatalf("expected missed_count=1, got %v", sched2.List("all")["missed_count"])
	}

	// 6. Update & Delete
	enFalse := false
	if _, err := sched2.Update(aDaily.ID, &enFalse, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("update alarm: %v", err)
	}
	if _, ok := sched2.Delete(aDaily.ID); !ok {
		t.Fatalf("delete alarm failed")
	}
}

func TestV150QuranCatalogSearchQariAndNavigation(t *testing.T) {
	if len(quranSurahs) != 114 {
		t.Fatalf("expected 114 surahs, got %d", len(quranSurahs))
	}
	for i, s := range quranSurahs {
		if s.Number != i+1 || s.Name == "" || s.ArabicName == "" || s.Ayahs <= 0 {
			t.Fatalf("invalid surah entry at index %d: %+v", i, s)
		}
	}

	cases := map[string]int{
		"1":             1,
		"Al-Fatihah":    1,
		"fatihah":       1,
		"baqoroh":       2,
		"surah 18":      18,
		"al kahfi":      18,
		"yasin":         36,
		"ya sin":        36,
		"ar rahman":     55,
		"wakiah":        56,
		"al mulk":       67,
		"qulhu":         112,
		"an nas":        114,
	}
	for q, want := range cases {
		su, ok := FindSurah(q)
		if !ok || su.Number != want {
			t.Fatalf("FindSurah(%q) = (%d, %v), want %d", q, su.Number, ok, want)
		}
	}

	dir := t.TempDir()
	qs := NewQuranService(filepath.Join(dir, "quran.json"))
	if len(qs.ListQaris()) < 5 {
		t.Fatalf("expected >=5 qaris, got %d", len(qs.ListQaris()))
	}
	qi, err := qs.SetQari("sudais")
	if err != nil || qi.ID != "sudais" {
		t.Fatalf("SetQari failed: %v %+v", err, qi)
	}
	su, _, url, err := qs.StreamURL(36, "")
	if err != nil || su.Number != 36 || url != "https://download.quranicaudio.com/quran/abdurrahmaan_as-sudays/036.mp3" {
		t.Fatalf("unexpected StreamURL: err=%v url=%s", err, url)
	}

	qs.MarkPlaying(114, "sudais")
	if qs.NextSurahNumber() != 1 {
		t.Fatalf("expected wraparound 114->1, got %d", qs.NextSurahNumber())
	}
	qs.MarkPlaying(1, "sudais")
	if qs.PrevSurahNumber() != 114 {
		t.Fatalf("expected wraparound 1->114, got %d", qs.PrevSurahNumber())
	}
}

func TestV150PrayerTimesIndonesiaAndDefaultOffAzanIntegration(t *testing.T) {
	dir := t.TempDir()
	loc := defaultIndonesianLocation() // Jakarta, DKI Jakarta
	ps := NewPrayerService(filepath.Join(dir, "prayer.json"), loc)

	// 1. Default auto-azan MUST be OFF for all 5 prayers
	cfg := ps.GetConfig()
	for _, k := range []string{"subuh", "dzuhur", "ashar", "maghrib", "isya"} {
		if cfg.AzanEnabled[k] {
			t.Fatalf("expected default auto-azan OFF for %s", k)
		}
	}

	// 2. Calculate prayer times for Jakarta on 2026-12-23 (Kemenag RI)
	wib := ResolveTimezone("Asia/Jakarta", loc.Longitude)
	day := time.Date(2026, 12, 23, 10, 0, 0, 0, wib)
	pt := ps.Calculate(day)
	if pt.Method != "kemenag" || pt.Subuh == "" || pt.Dzuhur == "" || pt.Ashar == "" || pt.Maghrib == "" || pt.Isya == "" {
		t.Fatalf("incomplete prayer times: %+v", pt)
	}
	sh, _, _ := parseHHMM(pt.Subuh)
	dh, _, _ := parseHHMM(pt.Dzuhur)
	mh, mm, _ := parseHHMM(pt.Maghrib)
	if sh != 4 || dh < 11 || dh > 12 || mh < 17 || mh > 18 {
		t.Fatalf("Jakarta prayer times out of astronomical sanity bounds: %+v", pt)
	}

	// 3. Scheduler integration: when all OFF, 0 azan events; when Maghrib ON, fires exactly once
	sched := NewLocalScheduler(filepath.Join(dir, "sched.json"))
	sched.SetTimezoneFunc(ps.LocationTZ)
	sched.SetPrayerProvider(ps.DueEventsForScheduler)

	maghribAt := time.Date(2026, 12, 23, mh, mm, 5, 0, wib)
	sched.nowFn = func() time.Time { return maghribAt }
	if due := sched.Tick(context.Background()); len(due) != 0 {
		t.Fatalf("expected 0 azan fires when default OFF, got %+v", due)
	}

	if _, err := ps.UpdateConfig(nil, "kemenag", map[string]bool{"maghrib": true}); err != nil {
		t.Fatalf("enable maghrib azan: %v", err)
	}
	due1 := sched.Tick(context.Background())
	if len(due1) != 1 || due1[0].Kind != KindAzan || due1[0].Label != "Waktu Salat Maghrib" {
		t.Fatalf("expected 1 Maghrib azan fire, got %+v", due1)
	}
	// Second tick in same minute must NOT double-fire
	if due2 := sched.Tick(context.Background()); len(due2) != 0 {
		t.Fatalf("expected no duplicate azan fire, got %+v", due2)
	}

	// 4. Synthesized Maqam Hijaz azan chime must be valid 48kHz stereo PCM
	pcm := synthesizeAzanChime48k()
	if len(pcm) < 48000*4 {
		t.Fatalf("expected >=1s stereo 48kHz PCM chime, got %d bytes", len(pcm))
	}
}

func TestV150ConcurrentSchedulerAndMediaAndHTTPRoutes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLOVA_LOCATION_PATH", filepath.Join(dir, "loc.json"))
	t.Setenv("CLOVA_PRAYER_CONFIG_PATH", filepath.Join(dir, "prayer.json"))
	t.Setenv("CLOVA_QURAN_CONFIG_PATH", filepath.Join(dir, "quran.json"))
	t.Setenv("CLOVA_SCHEDULES_PATH", filepath.Join(dir, "sched.json"))

	app := &ClovaApp{
		deviceID: "d4:12:43:00:00:02",
		player:   NewAudioPlayer(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.initV150Services(nil, ctx)

	// Concurrently hit scheduler ticks, alarms API, quran catalog, and prayer times under -race
	mux := app.newLabControlMux()
	var wg sync.WaitGroup
	var okCount atomic.Int32
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				app.scheduler.Tick(ctx)
				req := httptest.NewRequest(http.MethodGet, "/api/v1/quran/catalog?q=yasin", nil)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code == http.StatusOK {
					okCount.Add(1)
				}
				req2 := httptest.NewRequest(http.MethodGet, "/api/v1/prayer/times", nil)
				rec2 := httptest.NewRecorder()
				mux.ServeHTTP(rec2, req2)
				if rec2.Code == http.StatusOK {
					okCount.Add(1)
				}
			}
		}(g)
	}

	// Create an alarm via HTTP POST concurrently
	body := bytes.NewBufferString(`{"kind":"alarm","label":"Subuh Test","time":"04:35","repeat":"daily"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/alarms", body)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/alarms failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp["ok"] != true {
		t.Fatalf("unexpected alarm response: %s", rec.Body.String())
	}

	wg.Wait()
	if okCount.Load() != 120 {
		t.Fatalf("expected 120 OK concurrent API responses, got %d", okCount.Load())
	}
}

func BenchmarkPrayerCalculation(b *testing.B) {
	loc := defaultIndonesianLocation()
	wib := ResolveTimezone("Asia/Jakarta", loc.Longitude)
	day := time.Date(2026, 12, 23, 10, 0, 0, 0, wib)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = CalculatePrayerTimesFor(day, loc, "kemenag", nil)
	}
}

func BenchmarkSurahSearch(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = FindSurah("al kahfi")
	}
}

func BenchmarkChimeSynthesis(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = synthesizeAzanChime48k()
	}
}

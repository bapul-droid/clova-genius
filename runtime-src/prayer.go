package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultPrayerNANDPath = "/etc/xiaozhi/prayer-config.json"
	defaultPrayerRAMPath  = "/tmp/clova-mini-media-lab/prayer-config.json"
	defaultAzanVolume     = 75
)

type PrayerMethodSpec struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	FajrAngle   float64 `json:"fajr_angle"`
	IshaAngle   float64 `json:"isha_angle"`
	IshaMinutes int     `json:"isha_minutes,omitempty"` // if >0, Isha = Maghrib + IshaMinutes
	AsrFactor   float64 `json:"asr_factor"`             // 1 = Shafi'i/Maliki/Hanbali, 2 = Hanafi
	IhtiyatiMin int     `json:"ihtiyati_min"`           // safety margin in minutes
}

var prayerMethods = map[string]PrayerMethodSpec{
	"kemenag": {
		ID: "kemenag", Name: "Kemenag RI (SIHAT)",
		FajrAngle: 20.0, IshaAngle: 18.0, AsrFactor: 1.0, IhtiyatiMin: 2,
	},
	"muhammadiyah": {
		ID: "muhammadiyah", Name: "Muhammadiyah (18°/18°)",
		FajrAngle: 18.0, IshaAngle: 18.0, AsrFactor: 1.0, IhtiyatiMin: 2,
	},
	"mwl": {
		ID: "mwl", Name: "Muslim World League",
		FajrAngle: 18.0, IshaAngle: 17.0, AsrFactor: 1.0, IhtiyatiMin: 0,
	},
	"umm_al_qura": {
		ID: "umm_al_qura", Name: "Umm al-Qura (Makkah)",
		FajrAngle: 18.5, IshaMinutes: 90, AsrFactor: 1.0, IhtiyatiMin: 0,
	},
	"egypt": {
		ID: "egypt", Name: "Egyptian General Authority",
		FajrAngle: 19.5, IshaAngle: 17.5, AsrFactor: 1.0, IhtiyatiMin: 0,
	},
	"isna": {
		ID: "isna", Name: "ISNA (North America)",
		FajrAngle: 15.0, IshaAngle: 15.0, AsrFactor: 1.0, IhtiyatiMin: 0,
	},
}

// PrayerConfig holds user-configurable prayer calculation and per-prayer auto-azan settings.
// All auto-azan toggles default to FALSE (OFF).
type PrayerConfig struct {
	Location    WeatherLocation `json:"location"`
	Method      string          `json:"method"`
	AzanEnabled map[string]bool `json:"azan_enabled"` // subuh, dzuhur, ashar, maghrib, isya (default all false)
	AzanVolume  int             `json:"azan_volume,omitempty"`
	CustomAudio string          `json:"custom_audio,omitempty"`
}

func defaultPrayerConfig(loc WeatherLocation) PrayerConfig {
	return PrayerConfig{
		Location:   loc,
		Method:     "kemenag",
		AzanVolume: defaultAzanVolume,
		AzanEnabled: map[string]bool{
			"subuh":   false,
			"dzuhur":  false,
			"ashar":   false,
			"maghrib": false,
			"isya":    false,
		},
	}
}

// DailyPrayerTimes represents computed local prayer times for a specific calendar day.
type DailyPrayerTimes struct {
	Date            string          `json:"date"`
	Location        WeatherLocation `json:"location"`
	Method          string          `json:"method"`
	MethodName      string          `json:"method_name"`
	Timezone        string          `json:"timezone"`
	Imsak           string          `json:"imsak"`
	Subuh           string          `json:"subuh"`
	Terbit          string          `json:"terbit"`
	Dzuhur          string          `json:"dzuhur"`
	Ashar           string          `json:"ashar"`
	Maghrib         string          `json:"maghrib"`
	Isya            string          `json:"isya"`
	NextPrayer      string          `json:"next_prayer,omitempty"`
	NextTime        string          `json:"next_time,omitempty"`
	Azan            map[string]bool `json:"azan_enabled"`
	AzanVolume      int             `json:"azan_volume"`
	Valid           bool            `json:"valid"`
	ValidationError string          `json:"validation_error,omitempty"`
}

type PrayerService struct {
	mu     sync.RWMutex
	cfg    PrayerConfig
	writer *DebouncedAtomicWriter
}

func resolvePrayerConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_PRAYER_CONFIG_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultPrayerRAMPath
	}
	return defaultPrayerNANDPath
}

func NewPrayerService(path string, initialLoc WeatherLocation) *PrayerService {
	if strings.TrimSpace(path) == "" {
		path = resolvePrayerConfigPath()
	}
	ps := &PrayerService{
		cfg:    defaultPrayerConfig(initialLoc),
		writer: NewDebouncedAtomicWriter(path, 0o644, 0),
	}
	ps.load(path)
	return ps
}

func (p *PrayerService) load(path string) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var loaded PrayerConfig
	if json.Unmarshal(raw, &loaded) == nil {
		if _, ok := prayerMethods[strings.ToLower(loaded.Method)]; !ok {
			loaded.Method = "kemenag"
		}
		if loaded.Location.Name == "" {
			loaded.Location = defaultIndonesianLocation()
		}
		loaded.AzanEnabled = normalizeAzanMap(loaded.AzanEnabled)
		loaded.AzanVolume = clampAlertVolume(loaded.AzanVolume, defaultAzanVolume)
		p.cfg = loaded
	}
}

func normalizeAzanMap(in map[string]bool) map[string]bool {
	out := map[string]bool{
		"subuh":   false,
		"dzuhur":  false,
		"ashar":   false,
		"maghrib": false,
		"isya":    false,
	}
	for k, v := range in {
		kl := strings.ToLower(strings.TrimSpace(k))
		if _, ok := out[kl]; ok {
			out[kl] = v
		}
	}
	return out
}

func (p *PrayerService) persistLocked() {
	if p.writer == nil {
		return
	}
	if raw, err := json.MarshalIndent(p.cfg, "", "  "); err == nil {
		_ = p.writer.WriteImmediate(raw)
	}
}

func (p *PrayerService) GetConfig() PrayerConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	cp := p.cfg
	cp.AzanEnabled = normalizeAzanMap(p.cfg.AzanEnabled)
	cp.AzanVolume = clampAlertVolume(p.cfg.AzanVolume, defaultAzanVolume)
	return cp
}

func (p *PrayerService) SyncLocation(loc WeatherLocation) {
	p.mu.Lock()
	p.cfg.Location = loc
	p.persistLocked()
	p.mu.Unlock()
}

func (p *PrayerService) UpdateConfig(loc *WeatherLocation, method string, azanUpdates map[string]bool) (PrayerConfig, error) {
	return p.UpdateConfigWithVolume(loc, method, azanUpdates, nil)
}

func (p *PrayerService) UpdateConfigWithVolume(loc *WeatherLocation, method string, azanUpdates map[string]bool, azanVolume *int) (PrayerConfig, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if loc != nil {
		if loc.Latitude < -90 || loc.Latitude > 90 || loc.Longitude < -180 || loc.Longitude > 180 {
			return PrayerConfig{}, fmt.Errorf("koordinat tidak valid")
		}
		if loc.Timezone == "" {
			loc.Timezone = inferIndonesiaTimezone(loc.Longitude)
		}
		p.cfg.Location = *loc
	}
	if strings.TrimSpace(method) != "" {
		m := strings.ToLower(strings.TrimSpace(method))
		if _, ok := prayerMethods[m]; !ok {
			return PrayerConfig{}, fmt.Errorf("metode perhitungan tidak dikenal: %s", method)
		}
		p.cfg.Method = m
	}
	if azanUpdates != nil {
		if p.cfg.AzanEnabled == nil {
			p.cfg.AzanEnabled = normalizeAzanMap(nil)
		}
		for k, v := range azanUpdates {
			kl := normalizePrayerKey(k)
			if kl == "all" {
				for pk := range p.cfg.AzanEnabled {
					p.cfg.AzanEnabled[pk] = v
				}
			} else if _, ok := p.cfg.AzanEnabled[kl]; ok {
				p.cfg.AzanEnabled[kl] = v
			}
		}
	}
	if azanVolume != nil {
		p.cfg.AzanVolume = clampAlertVolume(*azanVolume, defaultAzanVolume)
	}
	p.persistLocked()
	cp := p.cfg
	cp.AzanEnabled = normalizeAzanMap(p.cfg.AzanEnabled)
	cp.AzanVolume = clampAlertVolume(p.cfg.AzanVolume, defaultAzanVolume)
	return cp, nil
}

// resolveLocalAzanAudioPath locates the local offline compressed Azan audio file
// (azan_regular.ogg used consistently for all 5 daily prayers, including Subuh).
func resolveLocalAzanAudioPath(custom string) string {
	fileOK := func(p string) bool {
		p = strings.TrimSpace(p)
		if p == "" {
			return false
		}
		st, err := os.Stat(p)
		return err == nil && !st.IsDir() && st.Size() > 1024
	}
	if fileOK(custom) {
		return strings.TrimSpace(custom)
	}
	if p := strings.TrimSpace(os.Getenv("CLOVA_AZAN_REGULAR_PATH")); fileOK(p) {
		return p
	}
	dirs := []string{
		"/tmp/clova-v150-ram",
		"/tmp/clova-mini-media-lab",
		"/usr/local/share/clova",
		"/etc/xiaozhi/audio",
	}
	if exe, err := os.Executable(); err == nil {
		ed := filepath.Dir(exe)
		dirs = append(dirs, ed, filepath.Join(ed, "assets"))
	}
	dirs = append(dirs, "assets", "../assets")
	for _, d := range dirs {
		cand := filepath.Join(d, "azan_regular.ogg")
		if fileOK(cand) {
			return cand
		}
	}
	return ""
}

func normalizePrayerKey(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "subuh", "fajr", "shubuh":
		return "subuh"
	case "dzuhur", "zuhur", "dhuhr", "dhuhur", "lohor":
		return "dzuhur"
	case "ashar", "asar", "asr":
		return "ashar"
	case "maghrib", "magrib":
		return "maghrib"
	case "isya", "isha", "isa":
		return "isya"
	case "all", "semua":
		return "all"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

// ResolveTimezone returns a *time.Location resilient to embedded Linux without zoneinfo.
func ResolveTimezone(tzName string, lon float64) *time.Location {
	tzName = strings.TrimSpace(tzName)
	if tzName != "" {
		if loc, err := time.LoadLocation(tzName); err == nil {
			return loc
		}
	}
	switch strings.ToLower(tzName) {
	case "asia/jakarta", "wib", "utc+7", "+07:00":
		return time.FixedZone("WIB", 7*3600)
	case "asia/makassar", "asia/ujung_pandang", "wita", "utc+8", "+08:00":
		return time.FixedZone("WITA", 8*3600)
	case "asia/jayapura", "wit", "utc+9", "+09:00":
		return time.FixedZone("WIT", 9*3600)
	}
	// Fallback from longitude (rounded to nearest hour)
	offHours := int(math.Round(lon / 15.0))
	if offHours == 7 {
		return time.FixedZone("WIB", 7*3600)
	}
	if offHours == 8 {
		return time.FixedZone("WITA", 8*3600)
	}
	if offHours == 9 {
		return time.FixedZone("WIT", 9*3600)
	}
	return time.FixedZone(fmt.Sprintf("UTC%+d", offHours), offHours*3600)
}

func (p *PrayerService) LocationTZ() *time.Location {
	cfg := p.GetConfig()
	return ResolveTimezone(cfg.Location.Timezone, cfg.Location.Longitude)
}

// Calculate computes local prayer times for the given date (in configured timezone).
func (p *PrayerService) Calculate(date time.Time) DailyPrayerTimes {
	cfg := p.GetConfig()
	pt := CalculatePrayerTimesFor(date, cfg.Location, cfg.Method, cfg.AzanEnabled)
	pt.AzanVolume = clampAlertVolume(cfg.AzanVolume, defaultAzanVolume)
	return pt
}

// DueEventsForScheduler returns today's enabled auto-azan prayer times for LocalScheduler.
func (p *PrayerService) DueEventsForScheduler(now time.Time) []prayerDueEvent {
	cfg := p.GetConfig()
	tz := ResolveTimezone(cfg.Location.Timezone, cfg.Location.Longitude)
	localNow := now.In(tz)
	pt := CalculatePrayerTimesFor(localNow, cfg.Location, cfg.Method, cfg.AzanEnabled)
	if !pt.Valid || ValidatePrayerTimes(pt) != nil {
		return nil
	}
	dateStr := localNow.Format("2006-01-02")

	entries := []struct {
		key   string
		label string
		hhmm  string
	}{
		{"subuh", "Subuh", pt.Subuh},
		{"dzuhur", "Dzuhur", pt.Dzuhur},
		{"ashar", "Ashar", pt.Ashar},
		{"maghrib", "Maghrib", pt.Maghrib},
		{"isya", "Isya", pt.Isya},
	}
	var out []prayerDueEvent
	for _, e := range entries {
		if !cfg.AzanEnabled[e.key] {
			continue
		}
		h, m, ok := parseHHMM(e.hhmm)
		if !ok {
			continue
		}
		at := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), h, m, 0, 0, tz)
		out = append(out, prayerDueEvent{
			Key:    dateStr + "|" + e.key,
			Prayer: e.label,
			At:     at,
		})
	}
	return out
}

// ValidatePrayerTimes verifies that all 7 daily times are valid HH:MM values
// and strictly ordered: Imsak < Subuh < Terbit < Dzuhur < Ashar < Maghrib < Isya.
func ValidatePrayerTimes(pt DailyPrayerTimes) error {
	ordered := []struct {
		name string
		hhmm string
	}{
		{"Imsak", pt.Imsak},
		{"Subuh", pt.Subuh},
		{"Terbit", pt.Terbit},
		{"Dzuhur", pt.Dzuhur},
		{"Ashar", pt.Ashar},
		{"Maghrib", pt.Maghrib},
		{"Isya", pt.Isya},
	}
	prevMin := -1
	prevName := ""
	for _, slot := range ordered {
		h, m, ok := parseHHMM(slot.hhmm)
		if !ok || h < 0 || h > 23 || m < 0 || m > 59 {
			return fmt.Errorf("waktu %s tidak valid (%q)", slot.name, slot.hhmm)
		}
		curMin := h*60 + m
		if prevMin >= 0 && curMin <= prevMin {
			return fmt.Errorf("urutan waktu salat tidak valid: %s (%s) <= %s (%02d:%02d)",
				slot.name, slot.hhmm, prevName, prevMin/60, prevMin%60)
		}
		prevMin = curMin
		prevName = slot.name
	}
	return nil
}

// CalculatePrayerTimesFor performs pure-Go astronomical prayer time calculation.
func CalculatePrayerTimesFor(date time.Time, loc WeatherLocation, methodID string, azan map[string]bool) DailyPrayerTimes {
	spec, ok := prayerMethods[strings.ToLower(strings.TrimSpace(methodID))]
	if !ok {
		spec = prayerMethods["kemenag"]
	}
	tz := ResolveTimezone(loc.Timezone, loc.Longitude)
	localDate := date.In(tz)
	_, tzOffSec := localDate.Zone()
	tzHours := float64(tzOffSec) / 3600.0

	y, m, d := localDate.Year(), int(localDate.Month()), localDate.Day()
	// Base Julian Date at 00:00 local time (UTC midnight minus longitude/15h)
	jdBase := julianDate(y, m, d) - loc.Longitude/(15.0*24.0)

	// Per-prayer solar position refinement (standard 2-pass ephemeris evaluation)
	calcDhuhr := func(dayFrac float64) (float64, float64) {
		decl, eqt := sunPosition(jdBase + dayFrac)
		return fixHour(12.0 + tzHours - loc.Longitude/15.0 - eqt), decl
	}

	dhuhr, declNoon := calcDhuhr(0.5)

	// Fajr (depression below horizon -> negative elevation)
	dhuhrFajr, declFajr := calcDhuhr(5.0 / 24.0)
	haFajr, okFajr := hourAngleForElevation(-spec.FajrAngle, loc.Latitude, declFajr)
	fajr := dhuhrFajr - haFajr/15.0

	// Sunrise / Terbit (refraction + solar semi-diameter = -0.833 deg)
	dhuhrRise, declRise := calcDhuhr(6.0 / 24.0)
	haRise, okRise := hourAngleForElevation(-0.833, loc.Latitude, declRise)
	sunrise := dhuhrRise - haRise/15.0

	// Asr (POSITIVE elevation angle above horizon: arccot(asrFactor + tan(|lat - decl|)))
	dhuhrAsr, declAsr := calcDhuhr(15.0 / 24.0)
	asrElevDeg := radToDeg(math.Atan(1.0 / (spec.AsrFactor + math.Tan(degToRad(math.Abs(loc.Latitude-declAsr))))))
	haAsr, okAsr := hourAngleForElevation(asrElevDeg, loc.Latitude, declAsr)
	asr := dhuhrAsr + haAsr/15.0

	// Maghrib / Sunset (-0.833 deg)
	dhuhrMag, declMag := calcDhuhr(18.0 / 24.0)
	haMag, okMag := hourAngleForElevation(-0.833, loc.Latitude, declMag)
	maghrib := dhuhrMag + haMag/15.0

	// Isha (depression below horizon -> negative elevation, or fixed minutes after Maghrib)
	var isha float64
	okIsha := true
	if spec.IshaMinutes > 0 {
		isha = maghrib + float64(spec.IshaMinutes)/60.0
	} else {
		dhuhrIsha, declIsha := calcDhuhr(19.5 / 24.0)
		haIsha, okI := hourAngleForElevation(-spec.IshaAngle, loc.Latitude, declIsha)
		okIsha = okI
		isha = dhuhrIsha + haIsha/15.0
	}
	_ = declNoon

	// Apply ihtiyati safety margin (Kemenag RI: +2m on 5 obligatory prayers, -2m on Terbit)
	iht := float64(spec.IhtiyatiMin) / 60.0
	subuhFinal := fajr + iht
	imsakFinal := subuhFinal - 10.0/60.0
	terbitFinal := sunrise - iht
	dzuhurFinal := dhuhr + iht
	asharFinal := asr + iht
	maghribFinal := maghrib + iht
	isyaFinal := isha + iht

	pt := DailyPrayerTimes{
		Date:       localDate.Format("2006-01-02"),
		Location:   loc,
		Method:     spec.ID,
		MethodName: spec.Name,
		Timezone:   loc.Timezone,
		Azan:       normalizeAzanMap(azan),
	}

	if !okFajr || !okRise || !okAsr || !okMag || !okIsha {
		pt.Valid = false
		pt.ValidationError = "kalkulasi sudut matahari di luar domain (lintang ekstrem)"
		return pt
	}

	pt.Imsak = formatHoursHHMM(imsakFinal)
	pt.Subuh = formatHoursHHMM(subuhFinal)
	pt.Terbit = formatHoursHHMM(terbitFinal)
	pt.Dzuhur = formatHoursHHMM(dzuhurFinal)
	pt.Ashar = formatHoursHHMM(asharFinal)
	pt.Maghrib = formatHoursHHMM(maghribFinal)
	pt.Isya = formatHoursHHMM(isyaFinal)

	if err := ValidatePrayerTimes(pt); err != nil {
		pt.Valid = false
		pt.ValidationError = err.Error()
		return pt
	}
	pt.Valid = true

	// Compute next upcoming prayer relative to localDate time-of-day
	nowMin := localDate.Hour()*60 + localDate.Minute()
	slots := []struct {
		name string
		hhmm string
	}{
		{"Subuh", pt.Subuh},
		{"Dzuhur", pt.Dzuhur},
		{"Ashar", pt.Ashar},
		{"Maghrib", pt.Maghrib},
		{"Isya", pt.Isya},
	}
	for _, sl := range slots {
		if h, mm, ok := parseHHMM(sl.hhmm); ok && h*60+mm > nowMin {
			pt.NextPrayer = sl.name
			pt.NextTime = sl.hhmm
			break
		}
	}
	if pt.NextPrayer == "" {
		pt.NextPrayer = "Subuh (besok)"
		pt.NextTime = pt.Subuh
	}
	return pt
}

func julianDate(year, month, day int) float64 {
	if month <= 2 {
		year--
		month += 12
	}
	a := math.Floor(float64(year) / 100.0)
	b := 2.0 - a + math.Floor(a/4.0)
	return math.Floor(365.25*float64(year+4716)) + math.Floor(30.6001*float64(month+1)) + float64(day) + b - 1524.5
}

func sunPosition(jd float64) (declDeg float64, eqtHours float64) {
	d := jd - 2451545.0
	g := fixAngle(357.529 + 0.98560028*d)
	q := fixAngle(280.459 + 0.98564736*d)
	l := fixAngle(q + 1.915*math.Sin(degToRad(g)) + 0.020*math.Sin(degToRad(2*g)))
	e := 23.439 - 0.00000036*d
	ra := radToDeg(math.Atan2(math.Cos(degToRad(e))*math.Sin(degToRad(l)), math.Cos(degToRad(l)))) / 15.0
	ra = fixHour(ra)
	declDeg = radToDeg(math.Asin(math.Sin(degToRad(e)) * math.Sin(degToRad(l))))
	eqtHours = q/15.0 - ra
	if eqtHours > 12 {
		eqtHours -= 24
	}
	if eqtHours < -12 {
		eqtHours += 24
	}
	return declDeg, eqtHours
}

// hourAngleForElevation returns the hour angle in degrees (0..180) when the sun
// reaches altitude elevDeg above the horizon (positive above, negative below).
func hourAngleForElevation(elevDeg, latDeg, declDeg float64) (float64, bool) {
	num := math.Sin(degToRad(elevDeg)) - math.Sin(degToRad(latDeg))*math.Sin(degToRad(declDeg))
	den := math.Cos(degToRad(latDeg)) * math.Cos(degToRad(declDeg))
	if math.Abs(den) < 1e-12 {
		return 0, false
	}
	v := num / den
	if math.IsNaN(v) || math.IsInf(v, 0) || v < -1.0 || v > 1.0 {
		return 0, false
	}
	return radToDeg(math.Acos(v)), true
}

func degToRad(d float64) float64 { return d * math.Pi / 180.0 }
func radToDeg(r float64) float64 { return r * 180.0 / math.Pi }

func fixAngle(a float64) float64 {
	a = math.Mod(a, 360.0)
	if a < 0 {
		a += 360.0
	}
	return a
}

func fixHour(h float64) float64 {
	h = math.Mod(h, 24.0)
	if h < 0 {
		h += 24.0
	}
	return h
}

func formatHoursHHMM(h float64) string {
	h = fixHour(h)
	totalMin := int(math.Round(h * 60.0))
	hh := (totalMin / 60) % 24
	mm := totalMin % 60
	return fmt.Sprintf("%02d:%02d", hh, mm)
}

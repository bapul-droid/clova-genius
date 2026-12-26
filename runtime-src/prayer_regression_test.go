package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func hhmmToMin(t *testing.T, s string) int {
	t.Helper()
	h, m, ok := parseHHMM(s)
	if !ok {
		t.Fatalf("invalid HH:MM: %q", s)
	}
	return h*60 + m
}

func TestPrayerDepok20261223KemenagReference(t *testing.T) {
	wib := time.FixedZone("WIB", 7*3600)
	depok := WeatherLocation{
		Name:      "Depok",
		Latitude:  -6.4025,
		Longitude: 106.7942,
		Timezone:  "Asia/Jakarta",
	}
	dt := time.Date(2026, 12, 23, 14, 0, 0, 0, wib)
	pt := CalculatePrayerTimesFor(dt, depok, "kemenag", nil)

	t.Logf("Depok 2026-12-23 (Kemenag): Imsak=%s Subuh=%s Terbit=%s Dzuhur=%s Ashar=%s Maghrib=%s Isya=%s Next=%s(%s) Valid=%v",
		pt.Imsak, pt.Subuh, pt.Terbit, pt.Dzuhur, pt.Ashar, pt.Maghrib, pt.Isya, pt.NextPrayer, pt.NextTime, pt.Valid)

	if !pt.Valid {
		t.Fatalf("expected valid prayer times, got error: %s", pt.ValidationError)
	}
	if err := ValidatePrayerTimes(pt); err != nil {
		t.Fatalf("order validation failed: %v", err)
	}

	// Official Kemenag RI reference for Kota Depok, 23 Dec 2026:
	// Subuh ~04:13-04:14, Terbit ~05:34, Dzuhur ~11:53-11:55, Ashar ~15:21-15:22, Maghrib ~18:08-18:10, Isya ~19:25-19:26
	refs := []struct {
		name string
		got  string
		want string
		tol  int
	}{
		{"Subuh", pt.Subuh, "04:14", 3},
		{"Terbit", pt.Terbit, "05:34", 3},
		{"Dzuhur", pt.Dzuhur, "11:54", 3},
		{"Ashar", pt.Ashar, "15:21", 3},
		{"Maghrib", pt.Maghrib, "18:09", 3},
		{"Isya", pt.Isya, "19:25", 3},
	}
	for _, r := range refs {
		diff := int(math.Abs(float64(hhmmToMin(t, r.got) - hhmmToMin(t, r.want))))
		if diff > r.tol {
			t.Errorf("%s mismatch: got %s, ref %s (diff %dm > tol %dm)", r.name, r.got, r.want, diff, r.tol)
		}
	}
	if pt.NextPrayer != "Ashar" {
		t.Errorf("at 14:00 WIB expected NextPrayer=Ashar, got %q (%s)", pt.NextPrayer, pt.NextTime)
	}
}

func TestPrayerIndonesiaMultiZoneAndDates(t *testing.T) {
	cities := []WeatherLocation{
		{Name: "Banda Aceh", Latitude: 5.5483, Longitude: 95.3238, Timezone: "Asia/Jakarta"},
		{Name: "Jakarta", Latitude: -6.2088, Longitude: 106.8456, Timezone: "Asia/Jakarta"},
		{Name: "Depok", Latitude: -6.4025, Longitude: 106.7942, Timezone: "Asia/Jakarta"},
		{Name: "Surabaya", Latitude: -7.2575, Longitude: 112.7521, Timezone: "Asia/Jakarta"},
		{Name: "Denpasar", Latitude: -8.6705, Longitude: 115.2126, Timezone: "Asia/Makassar"},
		{Name: "Makassar", Latitude: -5.1477, Longitude: 119.4327, Timezone: "Asia/Makassar"},
		{Name: "Balikpapan", Latitude: -1.2379, Longitude: 116.8529, Timezone: "Asia/Makassar"},
		{Name: "Ambon", Latitude: -3.6954, Longitude: 128.1814, Timezone: "Asia/Jayapura"},
		{Name: "Jayapura", Latitude: -2.5916, Longitude: 140.6690, Timezone: "Asia/Jayapura"},
	}
	dates := [][3]int{
		{2026, 3, 21},
		{2026, 6, 21},
		{2026, 9, 23},
		{2026, 12, 23},
	}
	methods := []string{"kemenag", "muhammadiyah", "mwl", "umm_al_qura", "egypt", "isna"}

	for _, city := range cities {
		tz := ResolveTimezone(city.Timezone, city.Longitude)
		for _, ymd := range dates {
			dt := time.Date(ymd[0], time.Month(ymd[1]), ymd[2], 12, 0, 0, 0, tz)
			for _, m := range methods {
				pt := CalculatePrayerTimesFor(dt, city, m, nil)
				if !pt.Valid {
					t.Errorf("%s %s (%s): invalid: %s", city.Name, pt.Date, m, pt.ValidationError)
					continue
				}
				if err := ValidatePrayerTimes(pt); err != nil {
					t.Errorf("%s %s (%s): order error: %v", city.Name, pt.Date, m, err)
				}
				asharMin := hhmmToMin(t, pt.Ashar)
				maghribMin := hhmmToMin(t, pt.Maghrib)
				dzuhurMin := hhmmToMin(t, pt.Dzuhur)
				if asharMin <= dzuhurMin+120 || asharMin >= maghribMin-60 {
					t.Errorf("%s %s (%s): suspicious Ashar=%s (Dzuhur=%s, Maghrib=%s)",
						city.Name, pt.Date, m, pt.Ashar, pt.Dzuhur, pt.Maghrib)
				}
			}
		}
	}
}

func TestPrayerNextSelectionAllWindows(t *testing.T) {
	wib := time.FixedZone("WIB", 7*3600)
	depok := WeatherLocation{Name: "Depok", Latitude: -6.4025, Longitude: 106.7942, Timezone: "Asia/Jakarta"}
	cases := []struct {
		hour, min int
		wantNext  string
	}{
		{3, 30, "Subuh"},
		{8, 0, "Dzuhur"},
		{13, 0, "Ashar"},
		{16, 30, "Maghrib"},
		{18, 30, "Isya"},
		{21, 0, "Subuh (besok)"},
	}
	for _, tc := range cases {
		dt := time.Date(2026, 12, 23, tc.hour, tc.min, 0, 0, wib)
		pt := CalculatePrayerTimesFor(dt, depok, "kemenag", nil)
		if pt.NextPrayer != tc.wantNext {
			t.Errorf("at %02d:%02d expected NextPrayer=%q, got %q (%s)", tc.hour, tc.min, tc.wantNext, pt.NextPrayer, pt.NextTime)
		}
	}
}

func TestPrayerInvalidCalculationDisablesAutoAzan(t *testing.T) {
	utc := time.FixedZone("UTC", 0)
	// Extreme arctic latitude during summer solstice -> sun never reaches -20 deg depression
	arctic := WeatherLocation{Name: "Svalbard", Latitude: 78.2232, Longitude: 15.6267, Timezone: "UTC"}
	dt := time.Date(2026, 6, 21, 12, 0, 0, 0, utc)

	pt := CalculatePrayerTimesFor(dt, arctic, "kemenag", map[string]bool{"subuh": true, "ashar": true, "maghrib": true})
	if pt.Valid {
		t.Fatalf("expected invalid prayer calculation at arctic summer solstice, got valid: %+v", pt)
	}
	if pt.ValidationError == "" {
		t.Fatalf("expected non-empty ValidationError")
	}

	ps := NewPrayerService(filepath.Join(t.TempDir(), "prayer.json"), arctic)
	_, err := ps.UpdateConfig(&arctic, "kemenag", map[string]bool{"all": true})
	if err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	events := ps.DueEventsForScheduler(dt)
	if len(events) != 0 {
		t.Fatalf("expected 0 auto-azan events for invalid calculation, got %d: %+v", len(events), events)
	}
}

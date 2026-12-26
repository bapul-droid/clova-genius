package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClockSyncRejectsStaleHTTPBackwardJump(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	stale := now.Add(-31 * time.Hour) // ISP transparent cache returning ~31h stale Date

	var gotHeaderCC, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaderCC = r.Header.Get("Cache-Control")
		gotQuery = r.URL.RawQuery
		w.Header().Set("Date", stale.Format(http.TimeFormat))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var setCalled atomic.Int32
	cs := newClockSyncer()
	cs.ntpServers = []string{"127.0.0.1:1"}
	cs.querySNTPFn = func(string) (time.Time, error) { return time.Time{}, errors.New("udp blocked") }
	cs.httpProbes = []string{srv.URL}
	cs.nowFn = func() time.Time { return now }
	cs.setClockFn = func(time.Time) error {
		setCalled.Add(1)
		return nil
	}

	if ok := cs.syncOnce(); ok {
		t.Fatalf("expected stale HTTP Date to be rejected when local clock is already valid")
	}
	if setCalled.Load() != 0 {
		t.Fatalf("setClockFn must NOT be called for backward HTTP Date, got %d", setCalled.Load())
	}
	if !strings.Contains(gotHeaderCC, "no-cache") {
		t.Fatalf("missing Cache-Control: no-cache header, got %q", gotHeaderCC)
	}
	if !strings.Contains(gotQuery, "_ts=") {
		t.Fatalf("missing cache-buster _ts query parameter, got %q", gotQuery)
	}
}

func TestClockSyncRejectsHighAgeHeaderHTTP(t *testing.T) {
	coldBoot := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	cachedDate := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", cachedDate.Format(http.TimeFormat))
		w.Header().Set("Age", "3600")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var setCalled atomic.Int32
	cs := newClockSyncer()
	cs.querySNTPFn = func(string) (time.Time, error) { return time.Time{}, errors.New("offline") }
	cs.httpProbes = []string{srv.URL}
	cs.nowFn = func() time.Time { return coldBoot }
	cs.setClockFn = func(time.Time) error {
		setCalled.Add(1)
		return nil
	}

	if ok := cs.syncOnce(); ok {
		t.Fatalf("expected HTTP Date with Age=3600 to be rejected")
	}
	if setCalled.Load() != 0 {
		t.Fatalf("setClockFn must not run on Age=3600 response")
	}
}

func TestClockSyncAllowsHTTPForwardOnColdBootAndBackgroundSNTPRetry(t *testing.T) {
	coldBoot := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	freshHTTP := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	freshSNTP := time.Date(2026, 12, 21, 12, 0, 2, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", freshHTTP.Format(http.TimeFormat))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var sntpAttempts atomic.Int32
	var lastApplied atomic.Int64
	cs := newClockSyncer()
	cs.ntpServers = []string{"mock-sntp:123"}
	cs.httpProbes = []string{srv.URL}
	cs.nowFn = func() time.Time { return coldBoot }
	cs.querySNTPFn = func(string) (time.Time, error) {
		if sntpAttempts.Add(1) <= 2 {
			return time.Time{}, errors.New("wifi still settling")
		}
		return freshSNTP, nil
	}
	cs.setClockFn = func(utc time.Time) error {
		lastApplied.Store(utc.Unix())
		return nil
	}

	// Initial sync: SNTP fails (attempt 1), HTTP fallback succeeds on cold-boot 2015
	if ok := cs.syncOnce(); !ok {
		t.Fatalf("expected HTTP fallback to succeed on cold-boot 2015")
	}
	if lastApplied.Load() != freshHTTP.Unix() {
		t.Fatalf("expected HTTP time %d, got %d", freshHTTP.Unix(), lastApplied.Load())
	}
	if cs.sntpSynced.Load() {
		t.Fatalf("sntpSynced should still be false after HTTP-only fallback")
	}

	// Background retry recovers SNTP within a few fast ticks
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs.startBackgroundLoop(ctx, 15*time.Millisecond, 40*time.Millisecond, time.Hour)

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && !cs.sntpSynced.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !cs.sntpSynced.Load() {
		t.Fatalf("background SNTP retry did not recover")
	}
	if lastApplied.Load() != freshSNTP.Unix() {
		t.Fatalf("expected SNTP time %d, got %d", freshSNTP.Unix(), lastApplied.Load())
	}
}

func TestClockSyncOfflineGracefulNoPanic(t *testing.T) {
	cs := newClockSyncer()
	cs.ntpServers = []string{"mock-offline:123"}
	cs.httpProbes = []string{"http://127.0.0.1:1/unreachable"}
	cs.httpClient.Timeout = 100 * time.Millisecond
	cs.querySNTPFn = func(string) (time.Time, error) { return time.Time{}, errors.New("no route") }
	if ok := cs.syncOnce(); ok {
		t.Fatalf("expected syncOnce to return false when completely offline")
	}
}

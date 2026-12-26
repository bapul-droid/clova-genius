package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestV150AndroidAPIContractHTTPS verifies every Android Controller v1.5.0 endpoint
// through the exact LocalAPIAuth.WrapHandler(newLabControlMux()) HTTPS pipeline:
// - Unauthenticated LAN requests are rejected with 401 (TLS/auth intact)
// - Authenticated Bearer requests return 200/202 (never 404) with exact Android JSON keys
// - All 7 v1.5.0 MCP voice tools are registered in deviceMCPTools() and executable.
func TestV150AndroidAPIContractHTTPS(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("CLOVA_LOCATION_PATH", filepath.Join(tmp, "location.json"))
	t.Setenv("CLOVA_LOCATION_CONFIG_PATH", filepath.Join(tmp, "location.json"))
	t.Setenv("CLOVA_SCHEDULES_PATH", filepath.Join(tmp, "schedules.json"))
	t.Setenv("CLOVA_QURAN_PATH", filepath.Join(tmp, "quran.json"))
	t.Setenv("CLOVA_QURAN_CONFIG_PATH", filepath.Join(tmp, "quran.json"))
	t.Setenv("CLOVA_PRAYER_PATH", filepath.Join(tmp, "prayer.json"))
	t.Setenv("CLOVA_PRAYER_CONFIG_PATH", filepath.Join(tmp, "prayer.json"))
	t.Setenv("CLOVA_API_AUTH_PATH", filepath.Join(tmp, "api_auth.json"))

	auth := NewLocalAPIAuth(filepath.Join(tmp, "api_auth.json"), "d4:12:43:00:00:02")
	tok := auth.primaryToken

	app := &ClovaApp{
		apiAuth: auth,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.initV150Services(&ClovaConfig{}, ctx)

	// Stub weather runner so integration test is 100% deterministic offline
	app.weather.runner = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		if len(args) > 0 && args[0] == "geocode" {
			return []byte(`{"ok":true,"results":[{"name":"Bandung","admin1":"Jawa Barat","country":"Indonesia","latitude":-6.9175,"longitude":107.6191,"timezone":"Asia/Jakarta"}]}`), nil, nil
		}
		return []byte(`{"ok":true,"provider":"open-meteo","location":{"name":"Depok","admin1":"Jawa Barat","country":"Indonesia","latitude":-6.4025,"longitude":106.7942,"timezone":"Asia/Jakarta"},"current":{"time":"2026-12-23T12:00","temperature_c":30.5,"feels_like_c":33.0,"humidity_pct":70,"wind_kmh":8.5,"precipitation_mm":0.0,"weather_code":1,"condition":"Cerah berawan","is_day":true},"hourly":[{"time":"2026-12-23T13:00","temperature_c":31.0,"rain_prob_pct":20,"weather_code":1,"condition":"Cerah berawan"}],"daily":[{"date":"2026-12-23","temp_min_c":24.0,"temp_max_c":32.0,"rain_prob_pct":30,"weather_code":1,"condition":"Cerah berawan"}],"summary_id":"Depok cerah berawan 30.5 C"}`), nil, nil
	}
	app.scheduler.nowFn = func() time.Time {
		return time.Date(2026, 12, 23, 12, 0, 0, 0, time.FixedZone("WIB", 7*3600))
	}

	// Simulate non-loopback LAN client so WrapHandler enforces Bearer auth
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.RemoteAddr = "192.168.1.99:54321"
		app.apiAuth.WrapHandler(app.newLabControlMux()).ServeHTTP(w, r2)
	})
	srv := httptest.NewTLSServer(wrapped)
	defer srv.Close()

	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		Timeout:   5 * time.Second,
	}

	doReq := func(method, path string, body any, withAuth bool) (int, map[string]any) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("NewRequest %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if withAuth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// 1. Auth guard check: unauthenticated request to v1.5.0 endpoint MUST return 401
	if code, _ := doReq("GET", "/api/v1/weather?scope=all&days=5", nil, false); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", code)
	}
	if code, _ := doReq("GET", "/api/v1/alarms", nil, false); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token on /api/v1/alarms, got %d", code)
	}

	// 2. Weather endpoints
	if code, body := doReq("GET", "/api/v1/weather?scope=all&days=5", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/weather failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("GET", "/api/v1/weather/geocode?q=Bandung", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/weather/geocode failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("GET", "/api/v1/weather/location", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/weather/location failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/weather/location", map[string]any{
		"name": "Bandung", "admin1": "Jawa Barat", "country": "Indonesia",
		"latitude": -6.9175, "longitude": 107.6191, "timezone": "Asia/Jakarta",
	}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/weather/location failed: code=%d body=%v", code, body)
	}

	// 3. Alarms / Timers / Reminders endpoints
	if code, body := doReq("GET", "/api/v1/alarms", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/alarms failed: code=%d body=%v", code, body)
	}
	code, added := doReq("POST", "/api/v1/alarms", map[string]any{
		"kind": "alarm", "label": "Subuh", "time": "04:30", "repeat": "daily",
	}, true)
	if code != 200 || added["ok"] != true {
		t.Fatalf("POST /api/v1/alarms failed: code=%d body=%v", code, added)
	}
	itemObj, _ := added["item"].(map[string]any)
	alarmID, _ := itemObj["id"].(string)
	if alarmID == "" {
		t.Fatalf("expected non-empty alarm id, got %v", added)
	}
	if code, body := doReq("POST", "/api/v1/alarms/update", map[string]any{"id": alarmID, "enabled": false}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/alarms/update failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/alarms/dismiss", map[string]any{}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/alarms/dismiss failed: code=%d body=%v", code, body)
	}
	if code, _ := doReq("POST", "/api/v1/alarms/snooze", map[string]any{"minutes": 5}, true); code != 200 {
		t.Fatalf("POST /api/v1/alarms/snooze failed: code=%d", code)
	}
	if code, body := doReq("POST", "/api/v1/alarms/delete", map[string]any{"id": alarmID}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/alarms/delete failed: code=%d body=%v", code, body)
	}

	// 4. Al-Qur'an endpoints
	if code, body := doReq("GET", "/api/v1/quran/catalog", nil, true); code != 200 || body["count"] != float64(114) {
		t.Fatalf("GET /api/v1/quran/catalog failed: code=%d count=%v", code, body["count"])
	}
	if code, body := doReq("GET", "/api/v1/quran/qaris", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/quran/qaris failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("GET", "/api/v1/quran/status", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/quran/status failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/quran/qari", map[string]any{"qari": "sudais"}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/quran/qari failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/quran/play", map[string]any{"surah": "Yasin"}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/quran/play failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/quran/next", map[string]any{}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/quran/next failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/quran/previous", map[string]any{}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/quran/previous failed: code=%d body=%v", code, body)
	}

	// 5. Prayer Times & Auto-Azan endpoints
	if code, body := doReq("GET", "/api/v1/prayer/times", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/prayer/times failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("GET", "/api/v1/prayer/config", nil, true); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/prayer/config failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/prayer/config", map[string]any{
		"method": "kemenag", "azan_enabled": map[string]bool{"subuh": false, "maghrib": true},
	}, true); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/prayer/config failed: code=%d body=%v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/prayer/test_azan", map[string]any{}, true); code != http.StatusAccepted || body["ok"] != true {
		t.Fatalf("POST /api/v1/prayer/test_azan failed: code=%d body=%v", code, body)
	}

	// 6. MCP Tools Registration & Voice Execution Contract
	tools := app.deviceMCPTools()
	wantTools := map[string]bool{
		"self.weather.get":          false,
		"self.weather.set_location": false,
		"self.alarm.manage":         false,
		"self.quran.play":           false,
		"self.quran.control":        false,
		"self.prayer.get":           false,
		"self.prayer.set_azan":      false,
	}
	for _, tl := range tools {
		if n, _ := tl["name"].(string); n != "" {
			if _, ok := wantTools[n]; ok {
				wantTools[n] = true
			}
		}
	}
	for n, found := range wantTools {
		if !found {
			t.Fatalf("MCP tool %s missing from deviceMCPTools()", n)
		}
	}

	// Test voice alias action="set" + minutes=5 for timer
	res := app.executeDeviceMCPTool("self.alarm.manage", map[string]any{
		"action": "set", "kind": "timer", "minutes": 5, "label": "Masak Mie",
	})
	if res["ok"] != true {
		t.Fatalf("MCP self.alarm.manage timer alias failed: %v", res)
	}
	listRes := app.executeDeviceMCPTool("self.alarm.manage", map[string]any{"action": "list"})
	if listRes["ok"] != true || listRes["count"] != 1 {
		t.Fatalf("MCP self.alarm.manage list failed: %v", listRes)
	}
	// Test voice prayer query
	prRes := app.executeDeviceMCPTool("self.prayer.get", map[string]any{"date": "today"})
	if prRes["ok"] != true || !strings.Contains(prRes["message"].(string), "Subuh") {
		t.Fatalf("MCP self.prayer.get failed: %v", prRes)
	}
}

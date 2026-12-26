package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV151QuranRadio24hCatalogAndMCP(t *testing.T) {
	tmp := t.TempDir()
	q := NewQuranService(filepath.Join(tmp, "quran.json"))
	radios := q.ListRadioStations()
	if len(radios) < 6 {
		t.Fatalf("expected >=6 verified 24h Quran radio stations, got %d", len(radios))
	}
	seenID := map[string]bool{}
	for _, st := range radios {
		if st.ID == "" || st.Name == "" || !strings.HasPrefix(st.URL, "https://") {
			t.Fatalf("invalid Quran radio entry: %+v", st)
		}
		if seenID[st.ID] {
			t.Fatalf("duplicate Quran radio id: %s", st.ID)
		}
		seenID[st.ID] = true
	}

	// Default & Indonesian alias matching
	if st, ok := FindQuranRadio(""); !ok || st.ID != "quran_main" {
		t.Fatalf("empty query should default to quran_main, got ok=%v st=%+v", ok, st)
	}
	if st, ok := FindQuranRadio("radio al quran 24 jam"); !ok || st.ID != "quran_main" {
		t.Fatalf("generic Indonesian query failed: ok=%v st=%+v", ok, st)
	}
	if st, ok := FindQuranRadio("Mishary Alafasy"); !ok || st.ID != "quran_alafasy" {
		t.Fatalf("reciter query failed: ok=%v st=%+v", ok, st)
	}
	if st, ok := FindQuranRadio("mujawwad"); !ok || st.ID != "quran_abdulbasit_mujawwad" {
		t.Fatalf("mujawwad alias query failed: ok=%v st=%+v", ok, st)
	}

	// MCP tool registration + execution + play_radio fallback from self.media.play_radio
	app := &ClovaApp{
		quran:   q,
		library: NewMediaLibrary(filepath.Join(tmp, "library.json")),
	}
	foundTool := false
	for _, tl := range app.deviceMCPTools() {
		if tl["name"] == "self.quran.play_radio" {
			foundTool = true
			break
		}
	}
	if !foundTool {
		t.Fatalf("self.quran.play_radio missing from deviceMCPTools()")
	}

	res := app.executeDeviceMCPTool("self.quran.play_radio", map[string]any{"station": "alafasy"})
	if res["ok"] != true || res["mode"] != "radio" {
		t.Fatalf("self.quran.play_radio failed: %v", res)
	}
	stMap := q.StatusMap()
	if stMap["mode"] != "radio" || stMap["active"] != true {
		t.Fatalf("expected active radio status, got %v", stMap)
	}
	listRes := app.executeDeviceMCPTool("self.quran.control", map[string]any{"action": "list_radio"})
	if listRes["ok"] != true {
		t.Fatalf("self.quran.control list_radio failed: %v", listRes)
	}
	// Fallback via self.media.play_radio when LLM routes Quran radio there
	fb := app.executeDeviceMCPTool("self.media.play_radio", map[string]any{"station": "radio al quran ghamdi"})
	if fb["ok"] != true || fb["kind"] != "quran_radio" {
		t.Fatalf("self.media.play_radio Quran fallback failed: %v", fb)
	}
}

func TestV151QueueReorderPersistsWithoutInterruptingActiveTrack(t *testing.T) {
	tmp := t.TempDir()
	libPath := filepath.Join(tmp, "library.json")
	lib := NewMediaLibrary(libPath)
	items := []MediaItem{
		{ID: "yt:aaa", Kind: "youtube", Title: "Track A", VideoID: "aaa"},
		{ID: "yt:bbb", Kind: "youtube", Title: "Track B", VideoID: "bbb"},
		{ID: "yt:ccc", Kind: "youtube", Title: "Track C", VideoID: "ccc"},
		{ID: "yt:ddd", Kind: "youtube", Title: "Track D", VideoID: "ddd"},
	}
	first, ok := lib.SetQueue(items, 1, "playlist:test", nil)
	if !ok || first.ID != "yt:bbb" {
		t.Fatalf("expected initial active yt:bbb, got %+v", first)
	}
	genBefore := lib.playGen.Load()

	// Move item 3 (Track D) before active item 1 (Track B -> shifts to index 2)
	snap, err := lib.ReorderQueue(3, 0)
	if err != nil {
		t.Fatalf("ReorderQueue(3,0) failed: %v", err)
	}
	if lib.playGen.Load() != genBefore {
		t.Fatalf("ReorderQueue must NOT bump playGen / disturb active track")
	}
	if snap.Current == nil || snap.Current.ID != "yt:bbb" || snap.Index != 2 {
		t.Fatalf("active track shifted unexpectedly: idx=%d cur=%+v", snap.Index, snap.Current)
	}
	if snap.Items[0].ID != "yt:ddd" || snap.Items[1].ID != "yt:aaa" || snap.Items[2].ID != "yt:bbb" || snap.Items[3].ID != "yt:ccc" {
		t.Fatalf("unexpected order after ReorderQueue(3,0): %+v", snap.Items)
	}

	// Move active track itself from index 2 -> 0: still active, still undisturbed!
	snap2, err := lib.ReorderQueue(2, 0)
	if err != nil {
		t.Fatalf("ReorderQueue(2,0) failed: %v", err)
	}
	if snap2.Current == nil || snap2.Current.ID != "yt:bbb" || snap2.Index != 0 {
		t.Fatalf("moving active item broke tracking: idx=%d cur=%+v", snap2.Index, snap2.Current)
	}
	if err := lib.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	// Reload from disk and verify queue order & active position persisted
	reloaded := NewMediaLibrary(libPath)
	rs := reloaded.QueueSnapshot()
	if rs.Total != 4 || rs.Index != 0 || rs.Current == nil || rs.Current.ID != "yt:bbb" {
		t.Fatalf("persisted queue mismatch after reload: %+v", rs)
	}
	if rs.Items[0].ID != "yt:bbb" || rs.Items[1].ID != "yt:ddd" || rs.Items[2].ID != "yt:aaa" || rs.Items[3].ID != "yt:ccc" {
		t.Fatalf("persisted order mismatch: %+v", rs.Items)
	}
}

func TestV151HistoryDedupNewestFirstPreservesFavorites(t *testing.T) {
	tmp := t.TempDir()
	libPath := filepath.Join(tmp, "library.json")

	// Seed a legacy v1.5.0 library.json with duplicate out-of-order history AND original favorites
	seed := `{
  "version": 1,
  "playlists": [],
  "favorites": [
    {"id": "yt:fav1", "kind": "youtube", "title": "Favorit Asli 1", "video_id": "fav1"},
    {"id": "radio:iradio_jakarta", "kind": "radio", "title": "iRadio Jakarta", "station_id": "iradio_jakarta", "station_url": "https://example.com/iradio"}
  ],
  "history": [
    {"id": "yt:a", "kind": "youtube", "title": "Lagu A", "video_id": "a", "played_at": 100},
    {"id": "yt:b", "kind": "youtube", "title": "Lagu B", "video_id": "b", "played_at": 300},
    {"id": "yt:a", "kind": "youtube", "title": "Lagu A", "video_id": "a", "played_at": 200},
    {"id": "yt:fav1", "kind": "youtube", "title": "Favorit Asli 1", "video_id": "fav1", "played_at": 150},
    {"id": "yt:fav1", "kind": "youtube", "title": "Favorit Asli 1", "video_id": "fav1", "played_at": 250}
  ]
}`
	if err := os.WriteFile(libPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	lib := NewMediaLibrary(libPath)
	hist := lib.ListHistory(20)
	if len(hist) != 3 {
		t.Fatalf("expected 3 deduplicated history entries, got %d: %+v", len(hist), hist)
	}
	if hist[0].ID != "yt:b" || hist[1].ID != "yt:fav1" || hist[2].ID != "yt:a" {
		t.Fatalf("expected newest-first [yt:b, yt:fav1, yt:a], got [%s, %s, %s]", hist[0].ID, hist[1].ID, hist[2].ID)
	}

	// Re-playing yt:a moves it to top without duplicating
	lib.RecordHistory(MediaItem{ID: "yt:a", Kind: "youtube", Title: "Lagu A", VideoID: "a"}, "youtube", "")
	hist2 := lib.ListHistory(20)
	if len(hist2) != 3 || hist2[0].ID != "yt:a" {
		t.Fatalf("expected yt:a promoted to top with len=3, got %+v", hist2)
	}

	// Clearing history MUST NOT touch original favorites!
	lib.ClearHistory()
	favs := lib.ListFavorites("all")
	if len(favs) != 2 || favs[0].ID != "yt:fav1" || favs[1].ID != "radio:iradio_jakarta" {
		t.Fatalf("original favorites were unexpectedly modified: %+v", favs)
	}
}

func TestV151HTTPSContractQuranRadioAndQueueReorder(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("CLOVA_LOCATION_PATH", filepath.Join(tmp, "location.json"))
	t.Setenv("CLOVA_SCHEDULES_PATH", filepath.Join(tmp, "schedules.json"))
	t.Setenv("CLOVA_QURAN_CONFIG_PATH", filepath.Join(tmp, "quran.json"))
	t.Setenv("CLOVA_PRAYER_CONFIG_PATH", filepath.Join(tmp, "prayer.json"))

	auth := NewLocalAPIAuth(filepath.Join(tmp, "api_auth.json"), "d4:12:43:00:00:02")
	lib := NewMediaLibrary(filepath.Join(tmp, "library.json"))
	lib.SetQueue([]MediaItem{
		{ID: "yt:1", Kind: "youtube", Title: "One", VideoID: "1"},
		{ID: "yt:2", Kind: "youtube", Title: "Two", VideoID: "2"},
	}, 0, "test", nil)

	app := &ClovaApp{
		apiAuth: auth,
		library: lib,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.initV150Services(&ClovaConfig{}, ctx)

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
	doReq := func(method, path string, body any) (int, map[string]any) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rdr)
		req.Header.Set("Authorization", "Bearer "+auth.primaryToken)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	if code, body := doReq("GET", "/api/v1/quran/radios", nil); code != 200 || body["ok"] != true {
		t.Fatalf("GET /api/v1/quran/radios failed: %d %v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/quran/radio/play", map[string]any{"station": "quran_main"}); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/quran/radio/play failed: %d %v", code, body)
	}
	if code, body := doReq("POST", "/api/v1/queue/reorder", map[string]any{"from": 1, "to": 0}); code != 200 || body["ok"] != true {
		t.Fatalf("POST /api/v1/queue/reorder failed: %d %v", code, body)
	}
}

func TestPublicV151PhysicalButtonPairingAndActivationStatus(t *testing.T) {
	tmp := t.TempDir()
	devID := "02:00:00:00:00:09"
	tlsCfg, err := LoadOrCreateLocalAPITLS(tmp, devID)
	if err != nil {
		t.Fatalf("LoadOrCreateLocalAPITLS: %v", err)
	}
	auth := NewLocalAPIAuth(filepath.Join(tmp, "api-auth.json"), devID)
	app := &ClovaApp{
		deviceID:              devID,
		apiAuth:               auth,
		apiTLS:                tlsCfg,
		pendingActivationCode: "482913",
	}

	// 1. Closed pairing window -> MUST reject physical_confirm (403)
	if _, code, err := auth.PairWithPhysicalConfirm(tlsCfg.SHA256Hex, tlsCfg.SHA256Hex, "TestPhone"); err == nil || code != 403 {
		t.Fatalf("closed window must fail 403, got code=%d err=%v", code, err)
	}

	// 2. Open physical window -> wrong TLS SHA-256 MUST fail (403)
	_, _ = auth.OpenPairingWindow(3 * time.Minute)
	if _, code, err := auth.PairWithPhysicalConfirm(strings.Repeat("0", 64), tlsCfg.SHA256Hex, "TestPhone"); err == nil || code != 403 {
		t.Fatalf("mismatched TLS SHA256 must fail 403, got code=%d err=%v", code, err)
	}

	// 3. Matching TLS SHA-256 while window active -> succeeds & immediately closes window (single-use)
	tok, code, err := auth.PairWithPhysicalConfirm(tlsCfg.SHA256Hex, tlsCfg.SHA256Hex, "TestPhone")
	if err != nil || code != 200 || len(tok.Token) < 32 {
		t.Fatalf("expected physical confirm 200, got code=%d tok=%+v err=%v", code, tok, err)
	}
	if active, _ := auth.PairingWindowStatus(); active {
		t.Fatal("physical pairing window must close immediately after single successful pair")
	}

	// 4. Status payload exposes pending_activation_code for authenticated Android app
	st := app.labStatusPayload()
	if st["pending_activation_code"] != "482913" {
		t.Fatalf("expected pending_activation_code=482913 in status, got %v", st["pending_activation_code"])
	}
}

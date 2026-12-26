package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaLibraryMetadataOnlyPersistenceAndNoTempURLs(t *testing.T) {
	libPath := filepath.Join("/tmp", "clova-test-stage5-"+t.Name()+".json")
	t.Cleanup(func() { _ = os.Remove(libPath) })

	lib := NewMediaLibrary(libPath)
	pl, created, err := lib.CreatePlaylist("Santai Malam")
	if err != nil || !created || pl.ID != "santai_malam" {
		t.Fatalf("CreatePlaylist failed: pl=%+v created=%v err=%v", pl, created, err)
	}

	// Attempt to store a YouTube item with a temporary googlevideo URL -> MUST be stripped!
	badYT := MediaItem{
		Kind:       "youtube",
		VideoID:    "5uDjVyawLPA",
		Title:      "Bagimu Negeri",
		Artist:     "Lagu Nasional",
		StationURL: "https://rr1---sn-example.googlevideo.com/videoplayback?expire=9999999999",
	}
	pl2, saved, err := lib.AddItemToPlaylist("Santai Malam", badYT, false)
	if err != nil || len(pl2.Items) != 1 || saved.StationURL != "" {
		t.Fatalf("AddItemToPlaylist failed or leaked temp URL: pl=%+v saved=%+v err=%v", pl2, saved, err)
	}

	// Add song + radio favorites
	if _, added, err := lib.AddFavorite(badYT); err != nil || !added {
		t.Fatalf("AddFavorite YT failed: added=%v err=%v", added, err)
	}
	radioItem, ok := findCatalogRadioItem("iRadio")
	if !ok {
		t.Fatalf("catalog iRadio missing")
	}
	if _, added, err := lib.AddFavorite(radioItem); err != nil || !added {
		t.Fatalf("AddFavorite radio failed: added=%v err=%v", added, err)
	}
	lib.RecordHistory(badYT, "playlist:Santai Malam", "")
	lib.RecordHistory(radioItem, "radio", "ENAU - SESI POTRET")
	if err := lib.Flush(); err != nil {
		t.Fatalf("lib.Flush failed: %v", err)
	}

	raw, err := os.ReadFile(libPath)
	if err != nil {
		t.Fatalf("library.json not persisted: %v", err)
	}
	if strings.Contains(string(raw), "googlevideo.com") || strings.Contains(string(raw), "expire=") {
		t.Fatalf("CRITICAL: temporary YouTube URL leaked into library.json: %s", string(raw))
	}

	// Reload from disk and verify exact metadata restoration
	lib2 := NewMediaLibrary(libPath)
	if got := lib2.ListPlaylists(); len(got) != 1 || len(got[0].Items) != 1 || got[0].Items[0].VideoID != "5uDjVyawLPA" {
		t.Fatalf("reloaded playlists mismatch: %+v", got)
	}
	if favYT := lib2.ListFavorites("youtube"); len(favYT) != 1 {
		t.Fatalf("reloaded YT favorites mismatch: %+v", favYT)
	}
	if favRadio := lib2.ListFavorites("radio"); len(favRadio) != 1 || favRadio[0].StationID != "iradio_jakarta" {
		t.Fatalf("reloaded radio favorites mismatch: %+v", favRadio)
	}
	if hist := lib2.ListHistory(10); len(hist) != 2 || hist[0].Kind != "radio" || hist[1].VideoID != "5uDjVyawLPA" {
		t.Fatalf("reloaded history mismatch: %+v", hist)
	}
}

func TestQueueNextPrevShuffleRepeatAndAutoNext(t *testing.T) {
	lib := NewMediaLibrary("")
	tracks := []MediaItem{
		{Kind: "youtube", VideoID: "vid1", Title: "Lagu Satu"},
		{Kind: "youtube", VideoID: "vid2", Title: "Lagu Dua"},
		{Kind: "youtube", VideoID: "vid3", Title: "Lagu Tiga"},
		{Kind: "youtube", VideoID: "vid4", Title: "Lagu Empat"},
	}
	first, ok := lib.SetQueue(tracks, 0, "playlist:test", nil)
	if !ok || first.VideoID != "vid1" {
		t.Fatalf("SetQueue failed: first=%+v ok=%v", first, ok)
	}

	// 1. RepeatOff sequential auto-next
	it, reason, ok := lib.AdvanceAutoNext()
	if !ok || reason != "auto_next" || it.VideoID != "vid2" {
		t.Fatalf("auto_next #1 got (%+v, %s, %v), want vid2", it, reason, ok)
	}

	// 2. RepeatOne: auto-next replays vid2, while manual Next() skips to vid3!
	rOne := RepeatOne
	lib.SetMode(nil, &rOne)
	it, reason, ok = lib.AdvanceAutoNext()
	if !ok || reason != "repeat_one" || it.VideoID != "vid2" {
		t.Fatalf("repeat_one auto_next got (%+v, %s, %v), want vid2", it, reason, ok)
	}
	nx, ok := lib.Next()
	if !ok || nx.VideoID != "vid3" {
		t.Fatalf("manual Next during repeat_one should skip to vid3, got %+v ok=%v", nx, ok)
	}

	// 3. RepeatOff at end of queue stops cleanly
	rOff := RepeatOff
	lib.SetMode(nil, &rOff)
	nx, ok = lib.Next()
	if !ok || nx.VideoID != "vid4" {
		t.Fatalf("Next to last got %+v ok=%v", nx, ok)
	}
	if _, reason, ok := lib.AdvanceAutoNext(); ok || reason != "queue_end" {
		t.Fatalf("expected queue_end at tail with repeat=off, got reason=%s ok=%v", reason, ok)
	}

	// 4. RepeatAll wraps forward & backward
	rAll := RepeatAll
	lib.SetMode(nil, &rAll)
	it, reason, ok = lib.AdvanceAutoNext()
	if !ok || reason != "repeat_all" || it.VideoID != "vid1" {
		t.Fatalf("repeat_all wrap got (%+v, %s, %v), want vid1", it, reason, ok)
	}
	pv, ok := lib.Previous()
	if !ok || pv.VideoID != "vid4" {
		t.Fatalf("Previous wrap during repeat_all got %+v ok=%v", pv, ok)
	}

	// 5. Shuffle keeps active track pinned at current position and preserves all 4 unique items
	shOn := true
	snap := lib.SetMode(&shOn, nil)
	if !snap.Shuffle || snap.Current == nil || snap.Current.VideoID != "vid4" || snap.Position != 1 || snap.Total != 4 {
		t.Fatalf("shuffle enable broke current item pin: %+v", snap)
	}
	seen := map[string]bool{}
	for _, it := range snap.Items {
		seen[it.VideoID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("shuffle lost/duplicated items: %+v", snap.Items)
	}

	// 6. Enqueue play_next inserts right after current position
	snap2, err := lib.Enqueue(MediaItem{Kind: "youtube", VideoID: "vid5", Title: "Lagu Lima"}, true)
	if err != nil || snap2.Total != 5 || snap2.UpNext == nil || snap2.UpNext.VideoID != "vid5" {
		t.Fatalf("Enqueue play_next failed: snap=%+v err=%v", snap2, err)
	}

	// 7. Turn shuffle off -> sequential order pinned on current track (vid4 at index 3)
	shOff := false
	snap3 := lib.SetMode(&shOff, nil)
	if snap3.Shuffle || snap3.Current == nil || snap3.Current.VideoID != "vid4" {
		t.Fatalf("shuffle disable lost current track: %+v", snap3)
	}
}

func TestStage5IndonesianVoiceIntentsAndNoRegressions(t *testing.T) {
	cases := []struct {
		text   string
		kind   VoiceIntentKind
		q      string
		pl     string
		val    int
	}{
		{"Alexa lagu selanjutnya", IntentNext, "", "", 0},
		{"skip lagu", IntentNext, "", "", 0},
		{"lagu sebelumnya", IntentPrevious, "", "", 0},
		{"aktifkan mode acak", IntentShuffle, "", "", 1},
		{"matikan shuffle", IntentShuffle, "", "", 0},
		{"ulang lagu ini", IntentRepeat, "one", "", 0},
		{"ulang semua playlist", IntentRepeat, "all", "", 0},
		{"matikan repeat", IntentRepeat, "off", "", 0},
		{"simpan ke favorit", IntentFavoriteAdd, "", "", 0},
		{"suka lagu ini", IntentFavoriteAdd, "", "", 0},
		{"hapus dari favorit", IntentFavoriteRemove, "", "", 0},
		{"putar favorit", IntentFavoritePlay, "all", "", 0},
		{"putar radio favorit", IntentFavoritePlay, "radio", "", 0},
		{"putar lagu favorit", IntentFavoritePlay, "youtube", "", 0},
		{"buat playlist santai sore", IntentPlaylistCreate, "", "santai sore", 0},
		{"simpan ke playlist santai sore", IntentPlaylistAdd, "", "santai sore", 0},
		{"tambah lagu Armada Pemilik Hati ke playlist santai sore", IntentPlaylistAdd, "armada pemilik hati", "santai sore", 0},
		{"putar playlist santai sore", IntentPlaylistPlay, "", "santai sore", 0},
		{"tambah lagu Tulus Hati-Hati di Jalan ke antrean", IntentQueueAdd, "tulus hati-hati di jalan", "", 0},
		// Regression guards: Stage 3B & 4 intents untouched!
		{"putar iRadio", IntentPlayRadio, "iradio", "", 0},
		{"putar Prambors", IntentPlayRadio, "prambors", "", 0},
		{"putar lagu Armada Pemilik Hati", IntentPlayYouTube, "armada pemilik hati", "", 0},
		{"equalizer rock", IntentSetEQPreset, "rock", "", 0},
		{"jeda lagu", IntentPause, "", "", 0},
		{"lanjutkan", IntentResume, "", "", 0},
	}
	for _, tc := range cases {
		got := parseIndonesianVoiceIntent(tc.text)
		if got.Kind != tc.kind || got.Query != tc.q || got.Playlist != tc.pl || got.Value != tc.val {
			t.Errorf("parseIndonesianVoiceIntent(%q) = {Kind:%q Query:%q Playlist:%q Val:%d}, want {Kind:%q Query:%q Playlist:%q Val:%d}",
				tc.text, got.Kind, got.Query, got.Playlist, got.Value, tc.kind, tc.q, tc.pl, tc.val)
		}
	}
}

func TestStage5AndroidLocalAPIAndMCPTools(t *testing.T) {
	libPath := filepath.Join(t.TempDir(), "stage5-api-library.json")

	ap := &AudioPlayer{volume: 45}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	app := &ClovaApp{
		player:  ap,
		media:   NewMediaPlayer(ap.mixer, nil),
		yt:      NewYouTubeRunner(),
		library: NewMediaLibrary(libPath),
	}
	mux := app.newLabControlMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		var buf *bytes.Buffer
		if body != "" {
			buf = bytes.NewBufferString(body)
		} else {
			buf = bytes.NewBuffer(nil)
		}
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, buf))
		return rr
	}

	// 1. Create playlist & add 2 YouTube items by metadata
	if rr := doReq(http.MethodPost, "/api/v1/playlists", `{"name":"Kerja Fokus"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/playlists -> %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/playlists/items/add", `{"playlist":"Kerja Fokus","video_id":"5uDjVyawLPA","title":"Bagimu Negeri","artist":"Nasional"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/playlists/items/add #1 -> %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/playlists/items/add", `{"playlist":"Kerja Fokus","video_id":"s2iouw38zB4","title":"Armada Pemilik Hati","artist":"Armada"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/playlists/items/add #2 -> %d %s", rr.Code, rr.Body.String())
	}

	// 2. Add Favorites (1 radio + 1 YT) and verify GET /api/v1/favorites
	if rr := doReq(http.MethodPost, "/api/v1/favorites/add", `{"kind":"radio","station":"iRadio"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/favorites/add radio -> %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/favorites/add", `{"video_id":"5uDjVyawLPA","title":"Bagimu Negeri"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/favorites/add yt -> %d %s", rr.Code, rr.Body.String())
	}
	rrFav := doReq(http.MethodGet, "/api/v1/favorites", "")
	if rrFav.Code != 200 || !strings.Contains(rrFav.Body.String(), "iRadio 101.4 FM Jakarta") || !strings.Contains(rrFav.Body.String(), "5uDjVyawLPA") {
		t.Fatalf("GET /api/v1/favorites unexpected: %d %s", rrFav.Code, rrFav.Body.String())
	}

	// 3. Queue add + mode (shuffle & repeat_all) + GET /api/v1/queue
	if rr := doReq(http.MethodPost, "/api/v1/queue/add", `{"video_id":"5uDjVyawLPA","title":"Bagimu Negeri"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/queue/add #1 -> %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/queue/add", `{"kind":"radio","station":"Prambors"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/queue/add #2 -> %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/queue/mode", `{"shuffle":true,"repeat":"all"}`); rr.Code != 200 {
		t.Fatalf("POST /api/v1/queue/mode -> %d %s", rr.Code, rr.Body.String())
	}
	rrQ := doReq(http.MethodGet, "/api/v1/queue", "")
	var qResp struct {
		OK    bool          `json:"ok"`
		Queue QueueSnapshot `json:"queue"`
	}
	if err := json.Unmarshal(rrQ.Body.Bytes(), &qResp); err != nil || !qResp.OK || qResp.Queue.Total != 2 || !qResp.Queue.Shuffle || qResp.Queue.Repeat != RepeatAll {
		t.Fatalf("GET /api/v1/queue mismatch: %s", rrQ.Body.String())
	}

	// 4. Verify MCP Stage 5 tools registered and set mcpMediaHandledInTurn=true (no stuck ducking!)
	wantTools := map[string]bool{
		"self.media.next":      false,
		"self.media.previous":  false,
		"self.media.set_mode":  false,
		"self.media.favorite":  false,
		"self.media.playlist":  false,
		"self.media.queue_add": false,
	}
	for _, tl := range app.deviceMCPTools() {
		name, _ := tl["name"].(string)
		if _, ok := wantTools[name]; ok {
			wantTools[name] = true
		}
	}
	for k, found := range wantTools {
		if !found {
			t.Fatalf("MCP tool %s missing from deviceMCPTools()", k)
		}
	}
	app.mcpMediaHandledInTurn.Store(false)
	app.pendingVoiceSTT.Store("ulang semua")
	res := app.executeDeviceMCPTool("self.media.set_mode", map[string]any{"repeat": "all", "shuffle": false})
	if ok, _ := res["ok"].(bool); !ok || !app.mcpMediaHandledInTurn.Load() {
		t.Fatalf("MCP self.media.set_mode failed or skipped mcpMediaHandledInTurn: %+v", res)
	}
	if rem, _ := app.pendingVoiceSTT.Load().(string); rem != "" {
		t.Fatalf("MCP self.media.set_mode left pendingVoiceSTT=%q", rem)
	}
}

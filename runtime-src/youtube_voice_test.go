package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseIndonesianVoiceIntent(t *testing.T) {
	cases := []struct {
		text  string
		kind  VoiceIntentKind
		query string
		val   int
	}{
		{"Alexa putar lagu Armada Pemilik Hati", IntentPlayYouTube, "armada pemilik hati", 0},
		{"Tolong putarkan lagu Denny Caknan Wirang dong", IntentPlayYouTube, "denny caknan wirang", 0},
		{"cari lagu Tulus Hati-Hati di Jalan", IntentPlayYouTube, "tulus hati-hati di jalan", 0},
		{"mainkan musik akustik santai", IntentPlayYouTube, "akustik santai", 0},
		{"putar youtube Noah Separuh Aku", IntentPlayYouTube, "noah separuh aku", 0},
		{"putar Peterpan Bintang di Surga di youtube", IntentPlayYouTube, "peterpan bintang di surga", 0},
		{"ganti ke radio Gen FM Surabaya", IntentPlayRadio, "gen fm surabaya", 0},
		{"putar radio Jak FM", IntentPlayRadio, "jak fm", 0},
		{"nyalakan radio", IntentPlayRadio, "gen fm surabaya", 0},
		{"jeda lagu", IntentPause, "", 0},
		{"pause", IntentPause, "", 0},
		{"lanjutkan musik", IntentResume, "", 0},
		{"resume", IntentResume, "", 0},
		{"stop musik", IntentStop, "", 0},
		{"matikan lagu", IntentStop, "", 0},
		{"berhenti", IntentStop, "", 0},
		{"atur volume 55 persen", IntentSetVolume, "", 55},
		{"besarkan volume", IntentAdjustVolume, "", 15},
		{"kecilkan suara", IntentAdjustVolume, "", -15},
		// Non-media chat must pass through untouched
		{"siapa penyanyi lagu pemilik hati", IntentNone, "", 0},
		{"jam berapa sekarang", IntentNone, "", 0},
		{"apa kabar hari ini", IntentNone, "", 0},
		{"putar lagu", IntentNone, "", 0},
	}
	for _, tc := range cases {
		got := parseIndonesianVoiceIntent(tc.text)
		if got.Kind != tc.kind || got.Query != tc.query || got.Value != tc.val {
			t.Errorf("parseIndonesianVoiceIntent(%q) = {Kind:%q Query:%q Value:%d}, want {Kind:%q Query:%q Value:%d}",
				tc.text, got.Kind, got.Query, got.Value, tc.kind, tc.query, tc.val)
		}
	}
}

func TestMatchStandaloneRadio(t *testing.T) {
	name, u, ok := matchStandaloneRadio("gen fm jakarta")
	if !ok || name != "Gen FM Jakarta" || !strings.Contains(u, "mpa_genfm") {
		t.Fatalf("unexpected jakarta match: name=%q url=%q ok=%v", name, u, ok)
	}
	name, u, ok = matchStandaloneRadio("Gen FM Surabaya")
	if !ok || name != "Gen FM Surabaya" || !strings.Contains(u, "gensbyfm") {
		t.Fatalf("unexpected surabaya match: name=%q url=%q ok=%v", name, u, ok)
	}
	name, u, ok = matchStandaloneRadio("https://example.com/live.aac")
	if !ok || u != "https://example.com/live.aac" {
		t.Fatalf("unexpected direct URL match: name=%q url=%q ok=%v", name, u, ok)
	}
	if _, _, ok := matchStandaloneRadio("stasiun fiktif xyz"); ok {
		t.Fatalf("expected unknown station to return ok=false")
	}
}

func TestYouTubeRunnerOnDemandAndFaults(t *testing.T) {
	tmp := t.TempDir()
	stub := filepath.Join(tmp, "fake-yt")
	script := `#!/bin/sh
case "$2" in
  "ok-song")
    echo '{"ok":true,"video_id":"s2iouw38zB4","title":"Armada - Pemilik Hati","channel":"Emotion","duration_sec":252,"client":"VISIONOS","itag":140,"expire_ts":1899999999,"ttl_sec":21600,"search_ms":50,"extract_ms":20,"url":"https://rr1.googlevideo.com/videoplayback?itag=140"}'
    exit 0
    ;;
  "bad-url")
    echo '{"ok":true,"video_id":"abc12345678","title":"Bad","url":"file:///etc/passwd"}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"error":"video tidak ditemukan"}' >&2
    exit 1
    ;;
esac
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	yr := NewYouTubeRunner()
	yr.binOverride = stub
	yr.memCheckFn = func() int64 { return 40000 }

	// 1. Happy path: resolves and guarantees zero residual active PID
	res, err := yr.Resolve(context.Background(), "ok-song")
	if err != nil {
		t.Fatalf("Resolve ok-song failed: %v", err)
	}
	if res.VideoID != "s2iouw38zB4" || res.ITag != 140 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if yr.activePID.Load() != 0 {
		t.Fatalf("expected activePID=0 after exit, got %d", yr.activePID.Load())
	}

	// 2. Non-http(s) URL rejected
	if _, err := yr.Resolve(context.Background(), "bad-url"); err == nil {
		t.Fatalf("expected bad-url to fail URL validation")
	}

	// 3. Extraction failure
	if _, err := yr.Resolve(context.Background(), "nonexistent"); err == nil || !strings.Contains(err.Error(), "video tidak ditemukan") {
		t.Fatalf("expected extraction failure, got %v", err)
	}

	// 4. OOM floor guard blocks spawn
	yr.memCheckFn = func() int64 { return 8192 }
	if _, err := yr.Resolve(context.Background(), "ok-song"); err == nil || !strings.Contains(err.Error(), "RAM tersedia") {
		t.Fatalf("expected OOM RAM guard error, got %v", err)
	}

	// 5. Missing binary fails cleanly
	yr.memCheckFn = func() int64 { return 40000 }
	yr.binOverride = filepath.Join(tmp, "does-not-exist")
	t.Setenv("CLOVA_YT_BIN", filepath.Join(tmp, "does-not-exist"))
	if _, err := yr.Resolve(context.Background(), "ok-song"); err == nil {
		t.Fatalf("expected missing binary error")
	}
}

func TestReadTimeoutReaderPauseSafeAndHungReadCancels(t *testing.T) {
	// 1. Hung read cancels within timeout
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	rt := newReadTimeoutReader(pr, 80*time.Millisecond, cancel)
	defer rt.Stop()

	done := make(chan struct{})
	go func() {
		buf := make([]byte, 16)
		_, _ = rt.Read(buf)
		close(done)
	}()
	select {
	case <-ctx.Done():
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected hung Read() to trigger timeout cancel")
	}
	_ = pw.Close()
	<-done

	// 2. Idle between Read() calls (e.g. paused YouTube song) must NOT cancel!
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	rt2 := newReadTimeoutReader(strings.NewReader("hello"), 60*time.Millisecond, cancel2)
	defer rt2.Stop()
	buf := make([]byte, 5)
	if _, err := rt2.Read(buf); err != nil {
		t.Fatalf("unexpected read err: %v", err)
	}
	time.Sleep(150 * time.Millisecond) // longer than 60ms timeout while paused/idle
	if ctx2.Err() != nil {
		t.Fatalf("readTimeoutReader falsely cancelled context while paused between Read() calls!")
	}
}

func makeStubDecoder(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stub-ffmpeg")
	// Reads stdin and writes it straight to stdout (acts as instant 1:1 PCM decoder)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func newTestMediaPlayer(t *testing.T) (*MediaPlayer, *AudioMixer, func() []string) {
	t.Helper()
	t.Setenv("CLOVA_MEDIA_DEC", makeStubDecoder(t))
	ap := &AudioPlayer{}
	ap.volume = 30
	mixer := &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
	}
	mixer.SetDuckTarget(1.0)
	// Drain mediaQ quickly in background (no ALSA hardware required in host unit tests)
	stopDrain := make(chan struct{})
	go func() {
		buf := make([]byte, 7680)
		for {
			select {
			case <-stopDrain:
				return
			default:
				if !mixer.mediaPause.Load() {
					mixer.mediaQ.ReadUpTo(buf)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	t.Cleanup(func() { close(stopDrain) })

	var evMu sync.Mutex
	var events []string
	mp := NewMediaPlayer(mixer, func(state, url, title, kind, errMsg string) {
		evMu.Lock()
		events = append(events, state)
		evMu.Unlock()
	})
	mp.readTimeout = 2 * time.Second
	getEvents := func() []string {
		evMu.Lock()
		defer evMu.Unlock()
		out := make([]string, len(events))
		copy(out, events)
		return out
	}
	return mp, mixer, getEvents
}

func waitYTTestCond(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", desc)
}

func TestMediaPlayerEOFExpired403AndNetworkDropRecovery(t *testing.T) {
	payload := make([]byte, 32768)
	var dropOnce atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "audio/mp4")
			_, _ = w.Write(payload)
		case "/expired", "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/drop":
			if dropOnce.Add(1) == 1 {
				w.Header().Set("Content-Type", "audio/mp4")
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)*4))
				_, _ = w.Write(payload[:4096])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				// Hijack and drop TCP mid-stream
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			w.Header().Set("Content-Type", "audio/mp4")
			_, _ = w.Write(payload)
		}
	}))
	defer srv.Close()

	// 1. Clean EOF on finite YouTube music track (no reconnect loop)
	mp, _, getEvents := newTestMediaPlayer(t)
	if err := mp.PlayWithOpts(MediaPlayOpts{
		URL: srv.URL + "/ok", Title: "Song 1", Kind: "music", VideoID: "vid1",
		ExpireTS: time.Now().Unix() + 3600,
	}); err != nil {
		t.Fatal(err)
	}
	waitYTTestCond(t, 4*time.Second, func() bool {
		st := mp.Status()
		return !mp.IsActive() && st.CompletedCount == 1
	}, "clean EOF completion")
	st := mp.Status()
	if st.LastEndReason != "completed" || st.Reconnects != 0 || st.NetBytes != int64(len(payload)) {
		t.Fatalf("unexpected EOF status: %+v events=%v", st, getEvents())
	}

	// 2. Expired URL triggers pre-connect RefreshFn BEFORE dialing stale URL
	mp2, _, _ := newTestMediaPlayer(t)
	var refreshed atomic.Int32
	if err := mp2.PlayWithOpts(MediaPlayOpts{
		URL: srv.URL + "/expired", Title: "Expired Song", Kind: "music", VideoID: "vid2",
		ExpireTS: time.Now().Unix() - 120,
		RefreshFn: func(ctx context.Context) (string, int64, error) {
			refreshed.Add(1)
			return srv.URL + "/ok", time.Now().Unix() + 3600, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitYTTestCond(t, 4*time.Second, func() bool {
		return !mp2.IsActive() && mp2.Status().CompletedCount == 1
	}, "expired URL pre-connect refresh + EOF")
	if refreshed.Load() != 1 || mp2.Status().URLRefreshes != 1 {
		t.Fatalf("expected 1 pre-connect URL refresh, got refreshed=%d status=%+v", refreshed.Load(), mp2.Status())
	}

	// 3. HTTP 403 triggers automatic RefreshFn and recovers to clean EOF
	mp3, _, _ := newTestMediaPlayer(t)
	var ref403 atomic.Int32
	if err := mp3.PlayWithOpts(MediaPlayOpts{
		URL: srv.URL + "/forbidden", Title: "403 Song", Kind: "music", VideoID: "vid3",
		ExpireTS: time.Now().Unix() + 3600,
		RefreshFn: func(ctx context.Context) (string, int64, error) {
			ref403.Add(1)
			return srv.URL + "/ok", time.Now().Unix() + 3600, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitYTTestCond(t, 6*time.Second, func() bool {
		return !mp3.IsActive() && mp3.Status().CompletedCount == 1
	}, "HTTP 403 refresh + EOF")
	if ref403.Load() != 1 || mp3.Status().URLRefreshes != 1 {
		t.Fatalf("expected 1 HTTP 403 refresh, got ref403=%d status=%+v", ref403.Load(), mp3.Status())
	}

	// 4. Mid-stream network drop triggers retry + RefreshFn and recovers cleanly
	mp4, _, _ := newTestMediaPlayer(t)
	if err := mp4.PlayWithOpts(MediaPlayOpts{
		URL: srv.URL + "/drop", Title: "Drop Song", Kind: "music", VideoID: "vid4",
		ExpireTS: time.Now().Unix() + 3600,
		RefreshFn: func(ctx context.Context) (string, int64, error) {
			return srv.URL + "/ok", time.Now().Unix() + 3600, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitYTTestCond(t, 6*time.Second, func() bool {
		return !mp4.IsActive() && mp4.Status().CompletedCount == 1
	}, "network drop recovery + EOF")
	if mp4.Status().Reconnects < 1 || mp4.Status().URLRefreshes < 1 {
		t.Fatalf("expected reconnect + refresh on drop, got %+v", mp4.Status())
	}
}

func TestDeviceMCPListsYouTubeAndRadioTools(t *testing.T) {
	app := &ClovaApp{}
	tools := app.deviceMCPTools()
	found := map[string]bool{}
	for _, tl := range tools {
		if n, ok := tl["name"].(string); ok {
			found[n] = true
		}
	}
	for _, want := range []string{
		"self.media.play_youtube",
		"self.media.play_radio",
		"self.media.pause",
		"self.media.resume",
		"self.media.stop",
		"self.audio_speaker.set_volume",
		"self.bluetooth.set_mode",
		"self.get_device_status",
	} {
		if !found[want] {
			t.Errorf("missing expected MCP tool: %s", want)
		}
	}
}

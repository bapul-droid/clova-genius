package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestLabApp(t *testing.T) *ClovaApp {
	t.Helper()
	p := &AudioPlayer{}
	p.volume = 60
	p.mixer = NewAudioMixer(p)
	p.mixer.SetSuspended(true) // avoid spawning real aplay during unit tests
	app := &ClovaApp{
		player: p,
		wakeCh: make(chan string, 4),
		btnOCh: make(chan struct{}, 4),
	}
	app.media = NewMediaPlayer(p.mixer, nil)
	return app
}

func TestLabEventDrivenDuckingAndUserPausePreservation(t *testing.T) {
	app := newTestLabApp(t)
	defer app.media.Stop(false)

	// Simulate active live radio stream without touching network.
	app.media.mu.Lock()
	app.media.playing = true
	app.media.userPaused = false
	app.media.interruptPaused = false
	app.media.speakingDuck = false
	app.media.preHold = false
	app.media.syncMixerPauseLocked()
	app.media.mu.Unlock()
	app.player.mixer.mediaLive.Store(true)

	// 1. Standby / MediaPlaying -> 100%
	app.setState(StateMediaPlaying)
	if app.player.mixer.DuckTarget() != 1.0 || app.player.mixer.mediaPause.Load() {
		t.Fatalf("MediaPlaying expected duck=1.0 pause=false, got duck=%.2f pause=%v", app.player.mixer.DuckTarget(), app.player.mixer.mediaPause.Load())
	}

	// 2. Wake word interrupt pause -> Greeting -> Listening -> Processing => 0% & paused
	app.media.InterruptPause()
	for _, st := range []State{StateGreeting, StateListening, StateProcessing} {
		app.setState(st)
		if app.player.mixer.DuckTarget() != 0.0 || !app.player.mixer.mediaPause.Load() {
			t.Fatalf("%s expected duck=0.0 pause=true, got duck=%.2f pause=%v", st, app.player.mixer.DuckTarget(), app.player.mixer.mediaPause.Load())
		}
	}

	// 3. AI Speaking -> 12% & unmuted for ducking!
	app.setState(StateSpeaking)
	if app.player.mixer.DuckTarget() != 0.12 || app.player.mixer.mediaPause.Load() {
		t.Fatalf("StateSpeaking expected duck=0.12 pause=false, got duck=%.2f pause=%v", app.player.mixer.DuckTarget(), app.player.mixer.mediaPause.Load())
	}

	// 4. FOLLOWUP -> 0% & paused again!
	app.setState(StateFollowUp)
	if app.player.mixer.DuckTarget() != 0.0 || !app.player.mixer.mediaPause.Load() {
		t.Fatalf("StateFollowUp expected duck=0.0 pause=true, got duck=%.2f pause=%v", app.player.mixer.DuckTarget(), app.player.mixer.mediaPause.Load())
	}

	// 5. Return to idle -> InterruptResume -> MediaPlaying @ 100%
	app.returnToIdleState()
	if app.State() != StateMediaPlaying || app.player.mixer.DuckTarget() != 1.0 || app.player.mixer.mediaPause.Load() {
		t.Fatalf("returnToIdleState expected MEDIA_PLAYING duck=1.0 pause=false, got st=%s duck=%.2f pause=%v",
			app.State(), app.player.mixer.DuckTarget(), app.player.mixer.mediaPause.Load())
	}

	// 6. Explicit user pause must NEVER unmute during AI Speaking or returnToIdleState!
	if !app.pauseGeniusMedia() {
		t.Fatal("pauseGeniusMedia returned false")
	}
	app.setState(StateSpeaking)
	if !app.player.mixer.mediaPause.Load() {
		t.Fatal("explicit userPause MUST stay muted during StateSpeaking")
	}
	app.returnToIdleState()
	if app.State() != StateStandby || !app.player.mixer.mediaPause.Load() {
		t.Fatalf("explicit userPause must stay paused in STANDBY, got st=%s pause=%v", app.State(), app.player.mixer.mediaPause.Load())
	}

	// 7. Stop clears active state cleanly and restores Standby duck target to 1.0
	app.stopGeniusMedia(false)
	if app.media.IsActive() || app.State() != StateStandby {
		t.Fatalf("expected stopped media in STANDBY, active=%v st=%s", app.media.IsActive(), app.State())
	}
}

func TestLabRAMOnlyVolumePath(t *testing.T) {
	prev := labRAMOnly
	labRAMOnly = true
	t.Cleanup(func() { labRAMOnly = prev })
	if !strings.HasPrefix(volumeFilePath(), "/tmp/") {
		t.Fatalf("RAM-only mode must stay on /tmp, got path=%q", volumeFilePath())
	}
}

func TestLabControlAPIAndNativeICYHLS(t *testing.T) {
	ff := os.Getenv("LAB_FFMPEG_HOST")
	corpus := os.Getenv("LAB_CORPUS_DIR")
	if ff != "" {
		t.Setenv("CLOVA_MEDIA_DEC", ff)
	}
	app := newTestLabApp(t)
	defer app.media.Stop(false)
	ctl := httptest.NewServer(app.newLabControlMux())
	defer ctl.Close()

	// 1. /health
	resp, err := http.Get(ctl.URL + "/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("/health failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// 2. Reject invalid scheme on /play
	badResp, err := http.Post(ctl.URL+"/play", "application/json", strings.NewReader(`{"url":"file:///etc/passwd"}`))
	if err != nil || badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on file:// URL, got %v %v", badResp, err)
	}
	badResp.Body.Close()

	// 3. /volume updates RAM-only volume
	vResp, err := http.Post(ctl.URL+"/volume", "application/json", strings.NewReader(`{"volume":45}`))
	if err != nil || vResp.StatusCode != 200 {
		t.Fatalf("/volume failed: %v %v", vResp, err)
	}
	vResp.Body.Close()
	if app.player.Volume() != 45 {
		t.Fatalf("expected vol=45, got %d", app.player.Volume())
	}

	if ff == "" || corpus == "" {
		t.Skip("set LAB_FFMPEG_HOST and LAB_CORPUS_DIR for end-to-end ICY/HLS tests")
	}

	mp3Data, err := os.ReadFile(filepath.Join(corpus, "melody_x4.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	const metaInt = 1024
	var icyBuf bytes.Buffer
	metaStr := "StreamTitle='Native Lab Radio';"
	blocks := (len(metaStr) + 15) / 16
	metaPad := make([]byte, blocks*16)
	copy(metaPad, metaStr)
	for off := 0; off < len(mp3Data); off += metaInt {
		end := off + metaInt
		if end > len(mp3Data) {
			end = len(mp3Data)
		}
		icyBuf.Write(mp3Data[off:end])
		if end-off == metaInt {
			if off == 0 {
				icyBuf.WriteByte(byte(blocks))
				icyBuf.Write(metaPad)
			} else {
				icyBuf.WriteByte(0)
			}
		}
	}

	radioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/radio.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Icy-Name", "Mock ICY")
			w.Header().Set("Icy-MetaInt", "1024")
			_, _ = w.Write(icyBuf.Bytes())
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:30\n#EXTINF:30.0,\n/seg.aac\n#EXT-X-ENDLIST\n"))
		case "/seg.aac":
			aac, _ := os.ReadFile(filepath.Join(corpus, "test30s.aac"))
			w.Header().Set("Content-Type", "audio/aac")
			_, _ = w.Write(aac)
		default:
			http.NotFound(w, r)
		}
	}))
	defer radioSrv.Close()

	// Drain mediaQ so non-live suspended mixer tests finish fast.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		buf := make([]byte, 32768)
		for {
			select {
			case <-ctx.Done():
				return
			default:
				if app.player.mixer.mediaQ.ReadUpTo(buf) == 0 {
					time.Sleep(5 * time.Millisecond)
				}
			}
		}
	}()

	// 4. Play ICY MP3 via /play -> ffmpeg-pipe -> check /status
	pBody, _ := json.Marshal(map[string]any{"url": radioSrv.URL + "/radio.mp3", "title": "Mock ICY", "kind": "music"})
	pResp, err := http.Post(ctl.URL+"/play", "application/json", bytes.NewReader(pBody))
	if err != nil || pResp.StatusCode != 200 {
		t.Fatalf("/play ICY failed: %v %v", pResp, err)
	}
	pResp.Body.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if app.media.Status().ICYTitle == "Native Lab Radio" && app.media.Status().PCMBytes > 1000000 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	ms := app.media.Status()
	if ms.Engine != "ffmpeg" || ms.ICYTitle != "Native Lab Radio" || ms.PCMBytes < 1000000 {
		t.Fatalf("unexpected ICY status: %+v", ms)
	}

	// 5. Play HLS AAC via MediaPlayer.playStreamOnce directly
	if err := app.media.playStreamOnce(context.Background(), radioSrv.URL+"/live.m3u8", "ffmpeg", false, nil); err != nil {
		t.Fatalf("HLS AAC failed: %v", err)
	}
	ms = app.media.Status()
	if ms.Engine != "ffmpeg" || ms.PCMBytes < 5000000 {
		t.Fatalf("unexpected HLS status: %+v", ms)
	}
	t.Logf("PASS Stage 2 native integration: ICY+HLS ffmpeg-pipe pcm=%dB", ms.PCMBytes)
}

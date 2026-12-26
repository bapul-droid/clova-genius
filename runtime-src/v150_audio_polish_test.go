package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAlarmChimeLoudnessNoClipping(t *testing.T) {
	for _, kind := range []ScheduleKind{KindAlarm, KindTimer, KindReminder, KindAzan} {
		pcm := synthesizeAlarmChime48k(kind)
		if len(pcm) < 48000*2 {
			t.Fatalf("kind=%s pcm too short: %d", kind, len(pcm))
		}
		var maxAbs int32
		var sumSq float64
		var activeSamples int
		var clipped int
		for i := 0; i+1 < len(pcm); i += 2 {
			s := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
			a := int32(s)
			if a < 0 {
				a = -a
			}
			if a > maxAbs {
				maxAbs = a
			}
			if a >= 32767 {
				clipped++
			}
			if a > 200 {
				sumSq += float64(s) * float64(s)
				activeSamples++
			}
		}
		if clipped > 0 {
			t.Errorf("kind=%s clipped=%d samples (expected 0)", kind, clipped)
		}
		if maxAbs < 20000 || maxAbs > 31500 {
			t.Errorf("kind=%s maxAbs=%d out of target loudness window [20000..31500]", kind, maxAbs)
		}
		rms := math.Sqrt(sumSq / float64(activeSamples))
		rmsDbfs := 20 * math.Log10(rms/32767.0)
		if rmsDbfs < -14.0 || rmsDbfs > -3.0 {
			t.Errorf("kind=%s active RMS=%.2f dBFS out of target [-14..-3 dBFS]", kind, rmsDbfs)
		}
		t.Logf("kind=%-8s peak=%d (%.2f dBFS) activeRMS=%.2f dBFS clipped=%d",
			kind, maxAbs, 20*math.Log10(float64(maxAbs)/32767.0), rmsDbfs, clipped)
	}
}

func TestSetTransientVolumeRestoresWithoutPersisting(t *testing.T) {
	p := &AudioPlayer{}
	p.volume = 45
	restore := p.SetTransientVolume(85)
	if got := p.Volume(); got != 85 {
		t.Fatalf("expected transient volume 85, got %d", got)
	}
	restore()
	if got := p.Volume(); got != 45 {
		t.Fatalf("expected restored volume 45, got %d", got)
	}
	// Idempotent second call must not corrupt newer volume
	p.volume = 60
	restore()
	if got := p.Volume(); got != 60 {
		t.Fatalf("expected idempotent restore to keep 60, got %d", got)
	}
}

func TestResolveLocalAzanAudioRegularForAllPrayers(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "azan_regular.ogg")
	payload := bytes.Repeat([]byte("OggS"), 600) // >1024 bytes
	if err := os.WriteFile(reg, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CLOVA_AZAN_REGULAR_PATH", reg)

	if got := resolveLocalAzanAudioPath(""); got != reg {
		t.Fatalf("regular azan path: got %q want %q", got, reg)
	}
	if got := resolveLocalAzanAudioPath(reg); got != reg {
		t.Fatalf("custom azan path: got %q want %q", got, reg)
	}
}

func TestV150AudioPolishAPIContract(t *testing.T) {
	tmpDir := t.TempDir()
	app := &ClovaApp{
		prayer:    NewPrayerService(filepath.Join(tmpDir, "prayer.json"), defaultIndonesianLocation()),
		scheduler: NewLocalScheduler(filepath.Join(tmpDir, "sched.json")),
		quran:     NewQuranService(filepath.Join(tmpDir, "quran.json")),
	}
	firedCh := make(chan RingingEvent, 4)
	app.scheduler.SetOnFire(func(ctx context.Context, ev RingingEvent) {
		firedCh <- ev
		<-ctx.Done()
	})

	mux := http.NewServeMux()
	app.registerV150Routes(mux)
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	client := srv.Client()

	// 1. Set independent alarm volume
	resp, err := client.Post(srv.URL+"/api/v1/alarms/volume", "application/json", bytes.NewBufferString(`{"volume":88}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/alarms/volume failed: err=%v resp=%v", err, resp)
	}
	var av map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&av)
	resp.Body.Close()
	if int(av["alarm_volume"].(float64)) != 88 {
		t.Fatalf("expected alarm_volume=88, got %v", av)
	}

	// 2. GET /api/v1/alarms includes alarm_volume=88
	resp, err = client.Get(srv.URL + "/api/v1/alarms")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/alarms failed: %v", err)
	}
	var listRes map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if int(listRes["alarm_volume"].(float64)) != 88 {
		t.Fatalf("GET /api/v1/alarms missing alarm_volume=88: %v", listRes["alarm_volume"])
	}

	// 3. Set independent azan volume via /api/v1/prayer/config
	resp, err = client.Post(srv.URL+"/api/v1/prayer/config", "application/json", bytes.NewBufferString(`{"azan_volume":68}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/prayer/config failed: %v", err)
	}
	resp.Body.Close()
	if got := app.prayer.GetConfig().AzanVolume; got != 68 {
		t.Fatalf("expected azan_volume=68, got %d", got)
	}

	// 4. GET /api/v1/prayer/times exposes azan_volume=68
	resp, err = client.Get(srv.URL + "/api/v1/prayer/times")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/prayer/times failed: %v", err)
	}
	var ptRes struct {
		OK     bool             `json:"ok"`
		Prayer DailyPrayerTimes `json:"prayer"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ptRes)
	resp.Body.Close()
	if ptRes.Prayer.AzanVolume != 68 {
		t.Fatalf("expected prayer.azan_volume=68, got %d", ptRes.Prayer.AzanVolume)
	}

	// 5. Preview alarm + dismiss
	resp, err = client.Post(srv.URL+"/api/v1/alarms/test", "application/json", bytes.NewBufferString(`{"kind":"alarm"}`))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/v1/alarms/test failed: %v", err)
	}
	resp.Body.Close()
	select {
	case ev := <-firedCh:
		if ev.Kind != KindAlarm {
			t.Fatalf("expected KindAlarm preview, got %s", ev.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("alarm preview did not fire")
	}

	// 6. Preview azan + dismiss
	resp, err = client.Post(srv.URL+"/api/v1/prayer/test_azan", "application/json", bytes.NewBufferString(`{}`))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/v1/prayer/test_azan failed: %v", err)
	}
	resp.Body.Close()
	select {
	case ev := <-firedCh:
		if ev.Kind != KindAzan || ev.ID != "azan_preview" {
			t.Fatalf("expected azan_preview, got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("azan preview did not fire")
	}
	resp, err = client.Post(srv.URL+"/api/v1/alarms/dismiss", "application/json", bytes.NewBufferString(`{}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/alarms/dismiss failed: %v", err)
	}
	resp.Body.Close()
}

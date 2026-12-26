package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func synthPCM16Frame(samples int, fn func(i int) float64) []byte {
	buf := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := math.Round(fn(i))
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(int16(v)))
	}
	return buf
}

// synthVoicedSpeechFrame synthesizes a 60ms 16kHz frame with human vocal formants (450/900/1400 Hz).
func synthVoicedSpeechFrame(amp float64, frameIdx int) []byte {
	const sr = 16000.0
	base := frameIdx * frameSamples
	return synthPCM16Frame(frameSamples, func(i int) float64 {
		t := float64(base+i) / sr
		return amp * (0.55*math.Sin(2*math.Pi*450*t) +
			0.30*math.Sin(2*math.Pi*900*t) +
			0.15*math.Sin(2*math.Pi*1400*t))
	})
}

// synthRainHissFrame synthesizes deterministic broadband high-frequency hiss (rain/spray).
func synthRainHissFrame(amp float64, seed uint32) []byte {
	s := seed
	var prev float64
	return synthPCM16Frame(frameSamples, func(i int) float64 {
		// xorshift32 white noise -> first-order high-pass to emulate rain/hiss
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		w := (float64(s)/float64(math.MaxUint32))*2.0 - 1.0
		hp := w - 0.85*prev
		prev = w
		return amp * hp
	})
}

// synthFanHumFrame synthesizes low-frequency fan/AC motor rumble (<150 Hz) + faint hiss.
func synthFanHumFrame(amp float64, frameIdx int) []byte {
	const sr = 16000.0
	base := frameIdx * frameSamples
	return synthPCM16Frame(frameSamples, func(i int) float64 {
		t := float64(base+i) / sr
		return amp * (0.80*math.Sin(2*math.Pi*80*t) + 0.20*math.Sin(2*math.Pi*120*t))
	})
}

func TestFollowUpVADTunedThresholdsAndPreservedDefaults(t *testing.T) {
	if defaultMicGain != 2.5 {
		t.Fatalf("defaultMicGain = %v, want 2.5", defaultMicGain)
	}
	if defaultIdleStandbySec != 30 {
		t.Fatalf("defaultIdleStandbySec = %d, want 30", defaultIdleStandbySec)
	}
	if followUpVADMinRMS != 80.0 || followUpVADNoiseMult != 1.7 || followUpVADMinVoiceRatio != 0.38 || followUpVADRequiredFrames != 3 {
		t.Fatalf("unexpected FOLLOWUP constants: minRMS=%v mult=%v ratio=%v frames=%d",
			followUpVADMinRMS, followUpVADNoiseMult, followUpVADMinVoiceRatio, followUpVADRequiredFrames)
	}
	if followUpVADRequiredFrames*vadFrameMs != 180 {
		t.Fatalf("FOLLOWUP window = %dms, want 180ms", followUpVADRequiredFrames*vadFrameMs)
	}
	// Global / wake / listening VAD and echo guards must remain identical to v1.1.
	if globalVADMinRMS != 130.0 || globalVADNoiseMult != 2.35 || globalVADMinVoiceRatio != 0.42 {
		t.Fatalf("global VAD changed: minRMS=%v mult=%v ratio=%v",
			globalVADMinRMS, globalVADNoiseMult, globalVADMinVoiceRatio)
	}
	if vadMaxHighRatio != 0.85 || vadMinZCR != 0.015 || vadMaxZCR != 0.28 || vadFollowUpGuardMs != 300 || vadTTSStopEchoGuardMs != 450 {
		t.Fatalf("rain/fan/echo guards changed unexpectedly")
	}
}

func TestFollowUpVADSyntheticReplaySoftVoiceTriggersIn180ms(t *testing.T) {
	blocker := &DCBlocker{gain: defaultMicGain}
	clean := make([]byte, frameBytes)

	// Settle DCBlocker with 10 frames of quiet room silence
	silence := make([]byte, frameBytes)
	for i := 0; i < 10; i++ {
		blocker.Process(silence, clean)
	}

	// Calibrate soft human speech amplitude so VoiceRMS lands in (110..130) after gain 2.5:
	// above FOLLOWUP 80 / 1.7x, below global 130 / 2.35x!
	noiseFloor := 70.0
	voiceFloor := 55.0
	voiceFrames := 0

	var lastFM FrameMetrics
	triggeredAt := -1
	for i := 0; i < 6; i++ {
		raw := synthVoicedSpeechFrame(132.0, i)
		fm := blocker.Process(raw, clean)
		lastFM = fm

		// Confirm synthetic frame sits strictly in the FOLLOWUP-only soft band (110 < VoiceRMS < 130)
		if i >= 1 && (fm.VoiceRMS <= 110.0 || fm.VoiceRMS >= 130.0) {
			t.Fatalf("frame %d VoiceRMS=%.2f outside soft FOLLOWUP band (110, 130)", i, fm.VoiceRMS)
		}

		trig, vd := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, fm, 500)
		if vd.isVoicedSpeech {
			t.Fatalf("frame %d triggered global isVoicedSpeech unexpectedly (VoiceRMS=%.2f)", i, fm.VoiceRMS)
		}
		if trig {
			triggeredAt = i + 1
			break
		}
	}
	if triggeredAt != 3 {
		t.Fatalf("soft FOLLOWUP voice triggered at frame %d, want exactly frame 3 (180ms); lastFM=%+v", triggeredAt, lastFM)
	}
	if voiceFrames != 0 {
		t.Fatalf("voiceFrames after trigger = %d, want 0", voiceFrames)
	}
}

func TestFollowUpVADVoiceRatioBoundaryAndFloorStability(t *testing.T) {
	// Soft follow-up speech with VoiceRatio=0.39 (>=0.38 FOLLOWUP, <0.42 global, <0.40 broadband)
	// must NOT raise voiceFloor upward and break its own 3-frame trigger.
	noiseFloor := 70.0
	voiceFloor := 55.0
	voiceFrames := 0

	softBorderline := FrameMetrics{
		TotalRMS:   295.0,
		VoiceRMS:   115.0,
		HighRMS:    90.0,
		VoiceRatio: 0.39,
		HighRatio:  0.30,
		ZCR:        0.09,
	}

	for frame := 1; frame <= 3; frame++ {
		trig, vd := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, softBorderline, 400)
		if vd.isVoicedSpeech {
			t.Fatalf("borderline 0.39 ratio must NOT trigger global VAD")
		}
		if !vd.isFollowUpSpeech {
			t.Fatalf("frame %d rejected valid FOLLOWUP frame (voiceFloor=%.2f)", frame, voiceFloor)
		}
		if frame < 3 && trig {
			t.Fatalf("triggered early at frame %d (<3)", frame)
		}
		if frame == 3 && !trig {
			t.Fatalf("failed to trigger on frame 3 (voiceFloor=%.2f)", voiceFloor)
		}
	}
	if voiceFloor != 55.0 {
		t.Fatalf("voiceFloor drifted to %.2f during soft FOLLOWUP onset, want 55.0", voiceFloor)
	}

	// Below 0.38 voice ratio must be rejected even in FOLLOWUP
	belowRatio := softBorderline
	belowRatio.VoiceRatio = 0.37
	if vd := classifyVADFrame(belowRatio, 55.0); vd.isFollowUpSpeech {
		t.Fatalf("VoiceRatio=0.37 should be rejected by FOLLOWUP (>=0.38)")
	}
}

func TestFollowUpVADRejectsRainFanAndShortTransient(t *testing.T) {
	blocker := &DCBlocker{gain: defaultMicGain}
	clean := make([]byte, frameBytes)

	// 1. Rain / broadband high-frequency hiss: must never trigger AND must adapt noise/voice floors upward.
	noiseFloor := 70.0
	voiceFloor := 55.0
	voiceFrames := 0
	for i := 0; i < 20; i++ {
		raw := synthRainHissFrame(600.0, uint32(1000+i))
		fm := blocker.Process(raw, clean)
		trig, _ := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, fm, 1000)
		if trig {
			t.Fatalf("rain hiss falsely triggered FOLLOWUP on frame %d: %+v", i, fm)
		}
	}
	if noiseFloor <= 70.0 || voiceFloor <= 55.0 {
		t.Fatalf("rain hiss failed to adapt floors upward: noiseFloor=%.1f voiceFloor=%.1f", noiseFloor, voiceFloor)
	}

	// 2. Fan / AC low-frequency hum: must never trigger FOLLOWUP.
	blocker = &DCBlocker{gain: defaultMicGain}
	noiseFloor, voiceFloor, voiceFrames = 70.0, 55.0, 0
	for i := 0; i < 20; i++ {
		raw := synthFanHumFrame(800.0, i)
		fm := blocker.Process(raw, clean)
		trig, _ := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, fm, 1000)
		if trig {
			t.Fatalf("fan hum falsely triggered FOLLOWUP on frame %d: %+v", i, fm)
		}
	}

	// 3. Short 2-frame (120ms) transient followed by silence: must NOT trigger and must reset counter.
	noiseFloor, voiceFloor, voiceFrames = 70.0, 55.0, 0
	voiced := FrameMetrics{TotalRMS: 260, VoiceRMS: 160, VoiceRatio: 0.62, HighRatio: 0.15, ZCR: 0.08}
	quiet := FrameMetrics{TotalRMS: 30, VoiceRMS: 20, VoiceRatio: 0.50, HighRatio: 0.10, ZCR: 0.05}
	for i := 0; i < 2; i++ {
		if trig, _ := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, voiced, 500); trig {
			t.Fatalf("2-frame burst triggered early at frame %d", i+1)
		}
	}
	if trig, _ := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, quiet, 560); trig || voiceFrames != 0 {
		t.Fatalf("silence after 2-frame burst did not reset voiceFrames (trig=%v voiceFrames=%d)", trig, voiceFrames)
	}
}

func TestFollowUpVADEchoGuardAndNoiseMultiplier(t *testing.T) {
	noiseFloor := 70.0
	voiceFloor := 55.0
	voiceFrames := 0
	loudSpeech := FrameMetrics{TotalRMS: 600, VoiceRMS: 450, VoiceRatio: 0.75, HighRatio: 0.12, ZCR: 0.09}

	// 300ms post-FOLLOWUP-entry echo guard must block even loud clean speech.
	for _, ms := range []int64{0, 60, 120, 180, 240, 299} {
		trig, _ := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, loudSpeech, ms)
		if trig || voiceFrames != 0 {
			t.Fatalf("echo guard failed at %dms (trig=%v voiceFrames=%d)", ms, trig, voiceFrames)
		}
	}

	// Noise multiplier check: voiceFloor=100 -> FOLLOWUP onset=170 (1.7x), global onset=235 (2.35x).
	below := FrameMetrics{TotalRMS: 350, VoiceRMS: 165, VoiceRatio: 0.56, HighRatio: 0.20, ZCR: 0.09}
	between := FrameMetrics{TotalRMS: 380, VoiceRMS: 215, VoiceRatio: 0.57, HighRatio: 0.20, ZCR: 0.09}
	if vd := classifyVADFrame(below, 100.0); vd.isFollowUpSpeech || vd.isVoicedSpeech {
		t.Fatalf("165 RMS should be below 1.7x*100=170")
	}
	if vd := classifyVADFrame(between, 100.0); !vd.isFollowUpSpeech || vd.isVoicedSpeech {
		t.Fatalf("215 RMS should pass FOLLOWUP (1.7x=170) and stay below global (2.35x=235)")
	}
}

func TestFollowUpTimeout30sAndWSClosePreserved(t *testing.T) {
	gotGoodbye := make(chan string, 1)
	gotClose := make(chan int, 1)

	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// Read hello, reply hello ack with session_id
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{"type": "hello", "session_id": "sess-v12"})
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				if ce, ok := err.(*websocket.CloseError); ok {
					gotClose <- ce.Code
				} else {
					gotClose <- -1
				}
				return
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m["type"] == "goodbye" {
				sid, _ := m["session_id"].(string)
				gotGoodbye <- sid
			}
		}
	}))
	defer srv.Close()

	mixer := &AudioMixer{aiQ: newPCMQueue(1024), mediaQ: newPCMQueue(1024)}
	app := &ClovaApp{
		deviceID:       "00:11:22:33:44:55",
		clientID:       "test-client",
		wsURL:          "ws" + strings.TrimPrefix(srv.URL, "http"),
		wsToken:        "dummy-ws-token",
		player:         &AudioPlayer{volume: 60, mixer: mixer},
		media:          NewMediaPlayer(mixer, nil),
		idleStandbySec: defaultIdleStandbySec,
	}
	app.touchValidActivity()
	if got := app.currentIdleLimitSec(); got != 30 {
		t.Fatalf("currentIdleLimitSec() = %d, want 30", got)
	}

	if err := app.ensureWSConnected(); err != nil {
		t.Fatalf("ensureWSConnected: %v", err)
	}
	app.closeWS()

	select {
	case sid := <-gotGoodbye:
		if sid != "sess-v12" {
			t.Fatalf("goodbye session_id = %q, want sess-v12", sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for goodbye message on closeWS")
	}

	select {
	case code := <-gotClose:
		if code != websocket.CloseNormalClosure {
			t.Fatalf("WS close code = %d, want %d (CloseNormalClosure)", code, websocket.CloseNormalClosure)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for clean WS close frame")
	}
}

func TestRC2Handoff(t *testing.T) {
	var streak int
	noise, floor := 70., 40.
	fm := FrameMetrics{TotalRMS: 210, VoiceRMS: 90, VoiceRatio: 0.43, HighRatio: 0.2, ZCR: 0.09}
	for i := 1; i <= 3; i++ {
		hit, v := stepFollowUpVAD(&streak, &noise, &floor, fm, int64(300+i*60))
		if hit != (i == 3) || v.isActiveSpeech || !listeningSpeech(v, true, i) || listeningSpeech(v, false, i) {
			t.Fatalf("soft handoff frame %d", i)
		}
	}
	if listeningSpeech(vadDecision{}, true, 1) || listeningSpeech(vadDecision{isActiveSpeech: true}, false, 3) || !listeningSpeech(vadDecision{isActiveSpeech: true}, false, 4) {
		t.Fatal("silence or wake guard changed")
	}
}

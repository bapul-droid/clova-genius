package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func genStereoSine(freqHz, amp float64, frames int) []byte {
	buf := make([]byte, frames*4)
	for i := 0; i < frames; i++ {
		s := math.Sin(2.0 * math.Pi * freqHz * float64(i) / eqSampleRate)
		v := int16(math.Round(s * amp * 32767.0))
		binary.LittleEndian.PutUint16(buf[i*4:i*4+2], uint16(v))
		binary.LittleEndian.PutUint16(buf[i*4+2:i*4+4], uint16(v))
	}
	return buf
}

func rmsStereoS16LE(buf []byte, skipFrames int) (rms float64, peak int) {
	start := skipFrames * 4
	if start >= len(buf) {
		return 0, 0
	}
	var sumSq float64
	var n int
	for i := start; i+3 < len(buf); i += 4 {
		s := int(int16(binary.LittleEndian.Uint16(buf[i : i+2])))
		a := s
		if a < 0 {
			a = -a
		}
		if a > peak {
			peak = a
		}
		f := float64(s) / 32768.0
		sumSq += f * f
		n++
	}
	if n == 0 {
		return 0, peak
	}
	return math.Sqrt(sumSq / float64(n)), peak
}

func TestSharedAudioEQPresetsAndSharedFile(t *testing.T) {
	shared := filepath.Join("/tmp", "clova-test-eq-"+t.Name()+".conf")
	t.Cleanup(func() { _ = os.Remove(shared) })

	eq := NewSharedAudioEQ(shared)
	for _, want := range []string{"flat", "bass_boost", "vocal", "pop", "rock", "jazz"} {
		cfg, err := eq.SetPreset(want)
		if err != nil {
			t.Fatalf("SetPreset(%q) failed: %v", want, err)
		}
		if cfg.Preset != want || !cfg.Enabled {
			t.Fatalf("unexpected preset cfg: %+v", cfg)
		}
	}

	// Verify clamping to [-12, +12]
	hi, lo := 25.0, -30.0
	cfg := eq.Update(&hi, nil, &lo, nil, "")
	if cfg.BassDB != 12.0 || cfg.TrebleDB != -12.0 || cfg.Preset != "custom" {
		t.Fatalf("clamping failed: %+v", cfg)
	}

	// Verify shared BT EQ file format written atomically in /tmp
	raw, err := os.ReadFile(shared)
	if err != nil {
		t.Fatalf("shared eq.conf missing: %v", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 6 || fields[1] != "1" || fields[2] != "12.00" || fields[4] != "-12.00" {
		t.Fatalf("unexpected shared eq.conf content: %q", string(raw))
	}
}

func TestSharedAudioEQFrequencyResponseAndAntiClipping(t *testing.T) {
	eq := NewSharedAudioEQ("")

	// 1. Subsonic 20 Hz protection HPF attenuates heavily even on Flat
	sub := genStereoSine(20.0, 0.25, 4800)
	inRMS, _ := rmsStereoS16LE(sub, 1200)
	eq.ProcessMediaStereoS16LE(sub)
	outRMS, _ := rmsStereoS16LE(sub, 1200)
	if outRMS >= inRMS*0.5 {
		t.Fatalf("expected 45Hz HPF to attenuate 20Hz subsonic (>6dB), in=%.4f out=%.4f", inRMS, outRMS)
	}

	// 2. Bass Boost raises 80 Hz shelf energy significantly relative to Flat
	eqFlat := NewSharedAudioEQ("")
	bass1 := genStereoSine(80.0, 0.15, 4800)
	eqFlat.ProcessMediaStereoS16LE(bass1)
	flat80, _ := rmsStereoS16LE(bass1, 1200)

	eqBass := NewSharedAudioEQ("")
	_, _ = eqBass.SetPreset("bass_boost")
	bass2 := genStereoSine(80.0, 0.15, 4800)
	eqBass.ProcessMediaStereoS16LE(bass2)
	boost80, _ := rmsStereoS16LE(bass2, 1200)
	if boost80 <= flat80*1.35 {
		t.Fatalf("expected Bass Boost to increase 80Hz energy, flat=%.4f boost=%.4f", flat80, boost80)
	}

	// 3. Anti-clipping under extreme +12 dB all-band boost on full-scale 0 dBFS signal
	eqMax := NewSharedAudioEQ("")
	p12 := 12.0
	eqMax.Update(&p12, &p12, &p12, boolPtr(true), "custom")
	hot := genStereoSine(1000.0, 0.99, 4800)
	eqMax.ProcessMediaStereoS16LE(hot)
	_, peak := rmsStereoS16LE(hot, 480)
	if peak >= 32700 {
		t.Fatalf("expected soft-limiter ceiling below hard clipping (32700), got peak=%d", peak)
	}
	if eqMax.limitedSamples.Load() == 0 {
		t.Fatalf("expected soft-limiter to engage on +12dB 0dBFS signal")
	}
}

func TestRadioIntentNeverMisroutesToYouTube(t *testing.T) {
	radioCases := []struct {
		text    string
		wantSub string
	}{
		{"Alexa putar iRadio", "iRadio"},
		{"putar i radio jakarta", "iRadio"},
		{"putarkan i-radio", "iRadio"},
		{"putar Prambors", "Prambors"},
		{"nyalakan Prambors FM", "Prambors"},
		{"putar Gen FM Surabaya", "Gen FM Surabaya"},
		{"ganti ke Gen FM Jakarta", "Gen FM Jakarta"},
		{"putar Hard Rock FM", "Hard Rock"},
		{"dengar Elshinta", "Elshinta"},
		{"putar Elshinta Surabaya", "Elshinta Surabaya"},
		{"putar Suara Surabaya", "Suara Surabaya"},
		{"putar Delta FM", "Delta"},
		{"putar FeMale Radio", "FeMale"},
		{"putar Bahana FM", "Bahana"},
		{"putar Mustang FM", "Mustang"},
		{"putar Most Radio", "Most Radio"},
		{"putar Hot FM", "Hot"},
		{"putar Trax FM", "Trax"},
		{"putar Sonora FM", "Sonora"},
		{"putar RRI Pro 3", "RRI Pro 3"},
		{"putar Bens Radio", "Bens Radio"},
		{"putar radio fiktif xyz", ""}, // Must STILL be IntentPlayRadio, NEVER YouTube!
	}
	for _, tc := range radioCases {
		in := parseIndonesianVoiceIntent(tc.text)
		if in.Kind != IntentPlayRadio {
			t.Errorf("radio phrase %q misrouted to %q (query=%q), want IntentPlayRadio", tc.text, in.Kind, in.Query)
			continue
		}
		if tc.wantSub != "" {
			name, u, ok := matchStandaloneRadio(in.Query)
			if !ok || !strings.Contains(name, tc.wantSub) || u == "" {
				t.Errorf("matchStandaloneRadio(%q) = (%q, %q, %v), want substring %q", in.Query, name, u, ok, tc.wantSub)
			}
		}
	}

	// Ensure real songs still route to YouTube cleanly (including trailing period stripped)
	for _, song := range []string{"Putar lagu Naikilah.", "Tolong putarkan lagu Armada Pemilik Hati dong", "cari lagu Tulus Hati-Hati di Jalan"} {
		in := parseIndonesianVoiceIntent(song)
		if in.Kind != IntentPlayYouTube || strings.HasSuffix(in.Query, ".") {
			t.Errorf("song phrase %q -> {Kind:%q Query:%q}, want clean IntentPlayYouTube", song, in.Kind, in.Query)
		}
	}
}

func TestEQVoiceIntentsAndLocalAndroidV1API(t *testing.T) {
	eqCases := []struct {
		text string
		kind VoiceIntentKind
		q    string
		band string
		val  int
	}{
		{"equalizer bass boost", IntentSetEQPreset, "bass_boost", "", 0},
		{"mode vocal", IntentSetEQPreset, "vocal", "", 0},
		{"preset rock", IntentSetEQPreset, "rock", "", 0},
		{"eq jazz", IntentSetEQPreset, "jazz", "", 0},
		{"equalizer pop", IntentSetEQPreset, "pop", "", 0},
		{"reset equalizer", IntentSetEQPreset, "flat", "", 0},
		{"matikan equalizer", IntentToggleEQ, "", "", 0},
		{"tambah bass", IntentAdjustEQ, "", "bass", 3},
		{"kurangi treble", IntentAdjustEQ, "", "treble", -3},
	}
	for _, tc := range eqCases {
		got := parseIndonesianVoiceIntent(tc.text)
		if got.Kind != tc.kind || got.Query != tc.q || got.Band != tc.band || got.Value != tc.val {
			t.Errorf("parseIndonesianVoiceIntent(%q) = %+v, want kind=%q q=%q band=%q val=%d", tc.text, got, tc.kind, tc.q, tc.band, tc.val)
		}
	}

	// Test /api/v1/eq, /api/v1/eq/presets, /api/v1/radio/stations, /api/v1/status
	ap := &AudioPlayer{volume: 40}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	app := &ClovaApp{
		player: ap,
		media:  NewMediaPlayer(ap.mixer, nil),
		yt:     NewYouTubeRunner(),
	}
	mux := app.newLabControlMux()

	// GET /api/v1/radio/stations (must include iRadio + >= 20 verified Indonesian stations)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/radio/stations", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/radio/stations -> %d", rr.Code)
	}
	var stResp struct {
		OK       bool           `json:"ok"`
		Count    int            `json:"count"`
		Stations []radioStation `json:"stations"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &stResp); err != nil || !stResp.OK || stResp.Count < 20 {
		t.Fatalf("unexpected radio stations response: %+v err=%v", stResp, err)
	}
	hasIRadio := false
	for _, s := range stResp.Stations {
		if s.ID == "iradio_jakarta" {
			hasIRadio = true
		}
	}
	if !hasIRadio {
		t.Fatalf("iRadio missing from /api/v1/radio/stations")
	}

	// POST /api/v1/eq preset=rock -> GET /api/v1/eq
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, httptest.NewRequest(http.MethodPost, "/api/v1/eq", bytes.NewBufferString(`{"preset":"rock"}`)))
	if rr2.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/eq -> %d %s", rr2.Code, rr2.Body.String())
	}
	if got := ap.mixer.eq.Config(); got.Preset != "rock" || got.BassDB != 4.5 || got.TrebleDB != 4.0 {
		t.Fatalf("EQ preset rock not applied: %+v", got)
	}

	// POST /api/v1/eq custom bass/mid/treble
	rr3 := httptest.NewRecorder()
	mux.ServeHTTP(rr3, httptest.NewRequest(http.MethodPost, "/api/v1/eq", bytes.NewBufferString(`{"bass_db":5,"mid_db":1.5,"treble_db":-1}`)))
	if rr3.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/eq custom -> %d", rr3.Code)
	}
	if got := ap.mixer.eq.Config(); got.Preset != "custom" || got.BassDB != 5.0 || got.MidDB != 1.5 || got.TrebleDB != -1.0 {
		t.Fatalf("EQ custom not applied: %+v", got)
	}

	// Verify MCP lists self.audio_eq.set & self.audio_eq.get
	foundEQ := 0
	for _, tl := range app.deviceMCPTools() {
		if tl["name"] == "self.audio_eq.set" || tl["name"] == "self.audio_eq.get" {
			foundEQ++
		}
	}
	if foundEQ != 2 {
		t.Fatalf("expected both self.audio_eq.set and self.audio_eq.get in MCP tools, got %d", foundEQ)
	}
}

func BenchmarkSharedAudioEQChunk20ms(b *testing.B) {
	eq := NewSharedAudioEQ("")
	_, _ = eq.SetPreset("bass_boost")
	chunk := genStereoSine(250.0, 0.5, mixerChunkFrames) // 960 stereo frames = 20ms @ 48kHz
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eq.ProcessMediaStereoS16LE(chunk)
	}
}

func TestPlaybackStatesDuckedPausedPlayingStoppedAndICY(t *testing.T) {
	ap := &AudioPlayer{volume: 60}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	ap.mixer.SetDuckTarget(1.0)
	mp := NewMediaPlayer(ap.mixer, nil)
	app := &ClovaApp{
		player: ap,
		media:  mp,
		yt:     NewYouTubeRunner(),
	}

	// 1. Stopped state
	st0 := mp.Status()
	if st0.State != "stopped" || st0.PlaybackMode != "stopped" || st0.UserPaused || st0.WillAutoResume {
		t.Fatalf("expected stopped state, got %+v", st0)
	}

	// Simulate active iRadio stream with live ICY StreamTitle metadata
	mp.mu.Lock()
	mp.playing = true
	mp.title = "iRadio 101.4 FM Jakarta"
	mp.kind = "radio"
	mp.url = "https://stream.radiojar.com/4ywdgup3bnzuv"
	mp.mu.Unlock()
	mp.setICYTitle("SISCA SARAS - CINTA SETARA")
	app.setState(StateMediaPlaying)

	// 2. Playing state (100%)
	stPlay := mp.Status()
	if stPlay.State != "playing" || stPlay.DuckPercent != 100 || stPlay.ICYTitle != "SISCA SARAS - CINTA SETARA" || stPlay.NowPlaying != "SISCA SARAS - CINTA SETARA" {
		t.Fatalf("expected playing with ICY metadata, got %+v", stPlay)
	}

	// 3. Repeated voice barge-in cycles (3x): LISTENING(0%) -> SPEAKING(12% ducked!) -> FOLLOWUP(0% ducked!) -> returnToIdleState(100% playing!)
	for cycle := 1; cycle <= 3; cycle++ {
		if !mp.InterruptPause() {
			t.Fatalf("cycle %d: InterruptPause returned false", cycle)
		}
		app.setState(StateListening)
		stL := mp.Status()
		if stL.State != "ducked" || stL.PlaybackMode != "ducked_voice_turn" || stL.DuckPercent != 0 || stL.UserPaused || !stL.WillAutoResume {
			t.Fatalf("cycle %d LISTENING: expected ducked(0%%), got %+v", cycle, stL)
		}

		// Xiaozhi speaks (12% ducked) -> MCP get_device_status MUST report state="ducked" (NEVER "paused"!) and keep ICY title!
		app.setState(StateSpeaking)
		stS := mp.Status()
		if stS.State != "ducked" || stS.PlaybackMode != "ducked_speaking" || stS.DuckPercent != 12 || stS.UserPaused || !stS.WillAutoResume {
			t.Fatalf("cycle %d SPEAKING: expected ducked(12%%), got %+v", cycle, stS)
		}
		devStatus := app.getDeviceStatus()
		summary, _ := devStatus["playback_summary"].(string)
		if !strings.Contains(summary, "ducked 12%") || !strings.Contains(summary, "BUKAN dijeda/paused") || !strings.Contains(summary, "SISCA SARAS - CINTA SETARA") {
			t.Fatalf("cycle %d getDeviceStatus playback_summary misleading: %q", cycle, summary)
		}

		// FOLLOWUP (0% mute so VAD hears user cleanly, still ducked/will_auto_resume=true)
		app.setState(StateFollowUp)
		stF := mp.Status()
		if stF.State != "ducked" || stF.DuckPercent != 0 || !stF.WillAutoResume || ap.mixer.DuckTarget() != 0.0 {
			t.Fatalf("cycle %d FOLLOWUP: expected ducked(0%%), got %+v duckTarget=%.2f", cycle, stF, ap.mixer.DuckTarget())
		}

		// End of interaction -> returnToIdleState MUST restore 100% volume & state="playing"
		app.returnToIdleState()
		stR := mp.Status()
		if app.State() != StateMediaPlaying || stR.State != "playing" || stR.DuckPercent != 100 || ap.mixer.DuckTarget() != 1.0 {
			t.Fatalf("cycle %d RECOVERY: expected MEDIA_PLAYING/playing/100%%, got app=%s media=%+v duckTarget=%.2f",
				cycle, app.State(), stR, ap.mixer.DuckTarget())
		}
	}

	// 4. Explicit user pause -> state="paused", user_paused=true, will_auto_resume=false (NEVER auto-resumes!)
	if !app.pauseGeniusMedia() {
		t.Fatalf("pauseGeniusMedia returned false")
	}
	stP := mp.Status()
	if stP.State != "paused" || !stP.UserPaused || stP.WillAutoResume {
		t.Fatalf("expected explicit user paused state, got %+v", stP)
	}
	app.setState(StateSpeaking)
	app.setState(StateFollowUp)
	app.returnToIdleState()
	if app.State() != StateStandby || mp.Status().State != "paused" {
		t.Fatalf("explicit user pause must stay paused after voice turn, got app=%s media=%+v", app.State(), mp.Status())
	}
}

func TestMCPEQAndVolumeClearPendingSTT(t *testing.T) {
	ap := &AudioPlayer{volume: 50}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	app := &ClovaApp{
		player: ap,
		media:  NewMediaPlayer(ap.mixer, nil),
		yt:     NewYouTubeRunner(),
	}

	for _, tc := range []struct {
		stt  string
		tool string
		args map[string]any
	}{
		{"equalizer nya berubah menjadi rock", "self.audio_eq.set", map[string]any{"preset": "rock"}},
		{"atur volume 60 persen", "self.audio_speaker.set_volume", map[string]any{"volume": float64(60)}},
		{"besarkan volume", "self.audio_speaker.adjust_volume", map[string]any{"delta": float64(10)}},
	} {
		app.mcpMediaHandledInTurn.Store(false)
		app.pendingVoiceSTT.Store(tc.stt)
		res := app.executeDeviceMCPTool(tc.tool, tc.args)
		if ok, _ := res["ok"].(bool); !ok {
			t.Fatalf("tool %s failed: %+v", tc.tool, res)
		}
		if !app.mcpMediaHandledInTurn.Load() {
			t.Fatalf("tool %s did not set mcpMediaHandledInTurn=true", tc.tool)
		}
		if rem, _ := app.pendingVoiceSTT.Load().(string); rem != "" {
			t.Fatalf("tool %s did not clear pendingVoiceSTT, still %q", tc.tool, rem)
		}
	}
}

func TestAudioVolumeBalancingLoudnessNormAndAntiClipping(t *testing.T) {
	// Measure EQ Flat baseline convergence across quiet YouTube (-20 dBFS) and loud Radio (-11 dBFS)
	runSteady := func(eq *SharedAudioEQ, amp float64, chunks int) (outDBFS float64, maxPeak int, normGainDB float64) {
		for c := 0; c < chunks; c++ {
			buf := genStereoSine(1000.0, amp, mixerChunkFrames)
			eq.ProcessMediaStereoS16LE(buf)
			if c == chunks-1 {
				r, pk := rmsStereoS16LE(buf, 0)
				outDBFS = rmsToDBFS(r)
				maxPeak = pk
			}
		}
		st := eq.BalanceStatusMap(50, 0.35, 1.0, 1.0)
		normGainDB, _ = st["live_norm_gain_db"].(float64)
		return outDBFS, maxPeak, normGainDB
	}

	// 1. Quiet YouTube-like stream (~ -20 dBFS RMS -> sine amp 0.1414)
	eqQuiet := NewSharedAudioEQ("")
	quietOut, quietPk, quietNorm := runSteady(eqQuiet, 0.1414, 180) // 3.6s
	if quietNorm < 6.0 || quietNorm > 8.5 {
		t.Fatalf("expected quiet stream AGC boost in [6.0, 8.5] dB, got %.2f dB (out=%.2f dBFS)", quietNorm, quietOut)
	}
	// Target -12.0 + default media_gain +1.5 = -10.5 dBFS expected
	if math.Abs(quietOut-(-10.5)) > 1.5 {
		t.Fatalf("quiet stream did not converge near -10.5 dBFS on EQ Flat: got %.2f dBFS", quietOut)
	}
	if quietPk >= 32700 {
		t.Fatalf("quiet stream clipped: peak=%d", quietPk)
	}

	// 2. Loud Radio-like stream (~ -11 dBFS RMS -> sine amp 0.398)
	eqLoud := NewSharedAudioEQ("")
	loudOut, loudPk, loudNorm := runSteady(eqLoud, 0.398, 180)
	if loudNorm > 0.0 || loudNorm < -2.5 {
		t.Fatalf("expected loud stream AGC trim in [-2.5, 0.0] dB, got %.2f dB (out=%.2f dBFS)", loudNorm, loudOut)
	}
	if math.Abs(loudOut-(-10.5)) > 1.5 {
		t.Fatalf("loud stream did not converge near -10.5 dBFS on EQ Flat: got %.2f dBFS", loudOut)
	}
	if math.Abs(quietOut-loudOut) > 1.5 {
		t.Fatalf("quiet vs loud spread too wide: quiet=%.2f dBFS loud=%.2f dBFS", quietOut, loudOut)
	}
	if loudPk >= 32700 {
		t.Fatalf("loud stream clipped: peak=%d", loudPk)
	}

	// 3. Silence gate: -55 dBFS noise floor must NEVER pump AGC gain
	eqSil := NewSharedAudioEQ("")
	_, _, silNorm := runSteady(eqSil, 0.0025, 100)
	if math.Abs(silNorm) > 0.05 {
		t.Fatalf("silence gate failed: -55 dBFS pumped normGainDB to %.2f dB", silNorm)
	}

	// 4. Track switch ResetLoudness prevents initial blast when jumping quiet -> loud
	eqQuiet.ResetLoudness()
	hotChunk := genStereoSine(1000.0, 0.95, mixerChunkFrames)
	eqQuiet.ProcessMediaStereoS16LE(hotChunk)
	_, pkAfterReset := rmsStereoS16LE(hotChunk, 0)
	if pkAfterReset >= 32700 {
		t.Fatalf("hot chunk after ResetLoudness clipped: peak=%d", pkAfterReset)
	}

	// 5. Extreme stress: hot 0 dBFS + +6 dB media_gain + Bass Boost must NEVER hard-clip
	eqStress := NewSharedAudioEQ("")
	_, _ = eqStress.SetPreset("bass_boost")
	p6 := 6.0
	eqStress.UpdateBalance(&p6, nil, nil, nil, false)
	for c := 0; c < 40; c++ {
		hot := genStereoSine(120.0, 0.99, mixerChunkFrames)
		eqStress.ProcessMediaStereoS16LE(hot)
		_, pk := rmsStereoS16LE(hot, 0)
		if pk >= 32700 {
			t.Fatalf("stress chunk %d hard-clipped: peak=%d", c, pk)
		}
	}
}

func TestAudioGainLocalAPIAndIndependentPaths(t *testing.T) {
	ap := &AudioPlayer{volume: 50}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	ap.mixer.SetDuckTarget(1.0)
	app := &ClovaApp{
		player: ap,
		media:  NewMediaPlayer(ap.mixer, nil),
		yt:     NewYouTubeRunner(),
	}
	mux := app.newLabControlMux()

	// Verify independent defaults (media +1.5 dB, assistant -2.0 dB, loudness_norm true)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/audio/gain", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/audio/gain -> %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK           bool           `json:"ok"`
		AudioBalance map[string]any `json:"audio_balance"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("unexpected GET /api/v1/audio/gain body: %s", rr.Body.String())
	}
	if resp.AudioBalance["media_gain_db"] != 1.5 || resp.AudioBalance["assistant_gain_db"] != -2.0 || resp.AudioBalance["loudness_norm"] != true {
		t.Fatalf("unexpected default audio_balance: %+v", resp.AudioBalance)
	}

	// Independent update via POST /api/v1/audio/gain (with clamping check)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, httptest.NewRequest(http.MethodPost, "/api/v1/audio/gain",
		bytes.NewBufferString(`{"media_gain_db":3.5,"assistant_gain_db":-3.0,"loudness_norm":false}`)))
	if rr2.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/audio/gain -> %d %s", rr2.Code, rr2.Body.String())
	}
	bal := ap.mixer.eq.BalanceConfig()
	if bal.MediaGainDB != 3.5 || bal.AssistantGainDB != -3.0 || bal.LoudnessNorm {
		t.Fatalf("POST /api/v1/audio/gain not applied: %+v", bal)
	}
	wantAssistLin := math.Pow(10.0, -3.0/20.0)
	if math.Abs(ap.mixer.eq.AssistantGainLinear()-wantAssistLin) > 1e-4 {
		t.Fatalf("AssistantGainLinear mismatch: got %.5f want %.5f", ap.mixer.eq.AssistantGainLinear(), wantAssistLin)
	}
	// EQ config must remain independent (still flat)
	if ap.mixer.eq.Config().Preset != "flat" {
		t.Fatalf("EQ preset unexpectedly changed: %+v", ap.mixer.eq.Config())
	}

	// Reset restores calibrated defaults
	rr3 := httptest.NewRecorder()
	mux.ServeHTTP(rr3, httptest.NewRequest(http.MethodPost, "/api/v1/audio/gain", bytes.NewBufferString(`{"reset":true}`)))
	if rr3.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/audio/gain reset -> %d", rr3.Code)
	}
	balR := ap.mixer.eq.BalanceConfig()
	if balR.MediaGainDB != defaultMediaGainDB || balR.AssistantGainDB != defaultAssistGainDB || !balR.LoudnessNorm {
		t.Fatalf("reset did not restore defaults: %+v", balR)
	}
}

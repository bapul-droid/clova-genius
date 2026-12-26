package main

import (
	"bufio"
	"bytes"
	"clova-xiaozhi-v2/internal/mutegesture"
	"clova-xiaozhi-v2/internal/webintel"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const (
	otaURL           = "https://api.tenclass.net/xiaozhi/ota/"
	defaultWSURL     = "wss://api.tenclass.net/xiaozhi/v1/"
	userAgent        = "clova-on-a113x/1.6.0"
	frameSamples     = 960  // 60ms @ 16kHz
	frameBytes       = 1920 // 960 * 2 bytes (S16_LE mono)
	preRollMaxFrames = 10   // 600ms pre-roll so first syllable is never clipped
	dcAlpha          = 0.995
	keyTalk          = 114
	keyVolUp         = 109
	keyVolDown       = 107
	keyMute          = mutegesture.Key
	keyBluetooth     = 111
)

type State int32

const (
	StateStandby State = iota
	StateGreeting
	StateListening
	StateProcessing
	StateSpeaking
	StateFollowUp
	StateGoodbye
	StateMediaPlaying
	StateBluetooth
)

func (s State) String() string {
	switch s {
	case StateStandby:
		return "STANDBY"
	case StateGreeting:
		return "GREETING"
	case StateListening:
		return "LISTENING"
	case StateProcessing:
		return "PROCESSING"
	case StateSpeaking:
		return "SPEAKING"
	case StateFollowUp:
		return "FOLLOWUP"
	case StateGoodbye:
		return "GOODBYE"
	case StateMediaPlaying:
		return "MEDIA_PLAYING"
	case StateBluetooth:
		return "BLUETOOTH"
	default:
		return "UNKNOWN"
	}
}

type OTAResponse struct {
	WebSocket struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"websocket"`
	MQTT struct {
		Endpoint string `json:"endpoint"`
		ClientID string `json:"client_id"`
	} `json:"mqtt"`
	Activation struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"activation"`
	ServerTime struct {
		Timestamp int64 `json:"timestamp"`
	} `json:"server_time"`
}

func tokenDigest(tok string) string {
	if tok == "" {
		return "empty"
	}
	sum := sha256.Sum256([]byte(tok))
	return fmt.Sprintf("len=%d sha256=%x", len(tok), sum[:6])
}

// ---------- LED Helper ----------

func setLED(color string) {
	_ = exec.Command("/usr/local/bin/clova-led", color).Run()
}

// ---------- Audio Playback (aplay + opus2pcm + volume scaling) ----------

type AudioPlayer struct {
	mu         sync.Mutex
	volume     int32 // 10..100
	mixer      *AudioMixer
	opusCmd    *exec.Cmd
	opusStdin  io.WriteCloser
	streamDone chan struct{}
	playing    atomic.Bool
	lastEndNs  atomic.Int64
}

func NewAudioPlayer() *AudioPlayer {
	p := &AudioPlayer{volume: 60}
	for _, vp := range []string{volumeFilePath(), "/etc/xiaozhi/volume"} {
		if b, err := os.ReadFile(vp); err == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && v >= 10 && v <= 100 {
				p.volume = int32(v)
				break
			}
		}
	}
	p.mixer = NewAudioMixer(p)
	return p
}

func (p *AudioPlayer) Volume() int {
	return int(atomic.LoadInt32(&p.volume))
}

func (p *AudioPlayer) SetVolume(v int) int {
	if v < 10 {
		v = 10
	}
	if v > 100 {
		v = 100
	}
	atomic.StoreInt32(&p.volume, int32(v))
	_ = os.MkdirAll(filepath.Dir(volumeFilePath()), 0755)
	_ = os.WriteFile(volumeFilePath(), []byte(fmt.Sprintf("%d\n", v)), 0644)
	return v
}

// SetTransientVolume temporarily overrides master output volume in RAM only
// (never persists to NAND/volume file) and returns an idempotent restore callback.
func (p *AudioPlayer) SetTransientVolume(v int) func() {
	if p == nil {
		return func() {}
	}
	if v < 10 {
		v = 10
	}
	if v > 100 {
		v = 100
	}
	prev := atomic.SwapInt32(&p.volume, int32(v))
	var once sync.Once
	return func() {
		once.Do(func() {
			atomic.StoreInt32(&p.volume, prev)
		})
	}
}

func (p *AudioPlayer) AdjustVolume(delta int) int {
	for {
		old := atomic.LoadInt32(&p.volume)
		nv := old + int32(delta)
		if nv < 10 {
			nv = 10
		}
		if nv > 100 {
			nv = 100
		}
		if atomic.CompareAndSwapInt32(&p.volume, old, nv) {
			_ = os.MkdirAll(filepath.Dir(volumeFilePath()), 0755)
			_ = os.WriteFile(volumeFilePath(), []byte(fmt.Sprintf("%d\n", nv)), 0644)
			return int(nv)
		}
	}
}

func (p *AudioPlayer) gainFactor() float64 {
	v := float64(p.Volume()) / 100.0
	return math.Pow(v, 1.5)
}

func scalePCM16InPlace(buf []byte, gain float64) {
	if gain >= 0.995 {
		return
	}
	n := len(buf) &^ 1
	for i := 0; i < n; i += 2 {
		s := int16(binary.LittleEndian.Uint16(buf[i : i+2]))
		v := math.Round(float64(s) * gain)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(buf[i:i+2], uint16(int16(v)))
	}
}

func (p *AudioPlayer) StartStream() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opusStdin != nil {
		return nil
	}
	opusCmd := exec.Command("/usr/bin/opus2pcm")
	opusIn, err := opusCmd.StdinPipe()
	if err != nil {
		return err
	}
	opusOut, err := opusCmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := opusCmd.Start(); err != nil {
		return err
	}

	done := make(chan struct{})
	p.opusCmd = opusCmd
	p.opusStdin = opusIn
	p.streamDone = done
	p.playing.Store(true)
	p.mixer.SetAIStreamOpen(true)

	go func() {
		defer close(done)
		buf := make([]byte, 7680)
		for {
			n, rerr := opusOut.Read(buf)
			if n > 0 {
				if werr := p.mixer.aiQ.Write(nil, buf[:n]); werr != nil {
					break
				}
			}
			if rerr != nil {
				break
			}
		}
		_ = opusCmd.Wait()
		p.mixer.SetAIStreamOpen(false)
		p.mixer.DrainAIGraceful(8 * time.Second)
		p.lastEndNs.Store(time.Now().UnixNano())
		p.playing.Store(false)
	}()
	return nil
}

func (p *AudioPlayer) WriteOpus(frame []byte) error {
	p.mu.Lock()
	in := p.opusStdin
	p.mu.Unlock()
	if in == nil {
		if err := p.StartStream(); err != nil {
			return err
		}
		p.mu.Lock()
		in = p.opusStdin
		p.mu.Unlock()
		if in == nil {
			return errors.New("opus stdin nil")
		}
	}
	var hdr [2]byte
	binary.LittleEndian.PutUint16(hdr[:], uint16(len(frame)))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opusStdin == nil {
		return nil
	}
	if _, err := p.opusStdin.Write(hdr[:]); err != nil {
		return err
	}
	_, err := p.opusStdin.Write(frame)
	return err
}

// StopStream gracefully drains remaining audio and waits for playback to finish.
func (p *AudioPlayer) StopStream() {
	p.mu.Lock()
	in := p.opusStdin
	done := p.streamDone
	p.opusStdin = nil
	p.opusCmd = nil
	p.streamDone = nil
	p.mu.Unlock()

	if in != nil {
		_ = in.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(15 * time.Second):
		}
	}
	p.lastEndNs.Store(time.Now().UnixNano())
	p.playing.Store(false)
}

// AbortStream immediately kills AI playback (for barge-in on button O or mute).
func (p *AudioPlayer) AbortStream() {
	p.mu.Lock()
	in := p.opusStdin
	oc := p.opusCmd
	done := p.streamDone
	p.opusStdin = nil
	p.opusCmd = nil
	p.streamDone = nil
	p.mu.Unlock()

	if in != nil {
		_ = in.Close()
	}
	if oc != nil && oc.Process != nil {
		_ = oc.Process.Kill()
	}
	p.mixer.SetAIStreamOpen(false)
	p.mixer.aiQ.Clear()
	p.mixer.FlushHardware()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	p.lastEndNs.Store(time.Now().UnixNano())
	p.playing.Store(false)
}

func (p *AudioPlayer) PlayRaw48kStereo(raw []byte) error {
	return p.playRaw48kStereo(nil, raw)
}

func (p *AudioPlayer) playRaw48kStereo(ctx context.Context, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	p.AbortStream()
	p.playing.Store(true)
	defer func() {
		p.lastEndNs.Store(time.Now().UnixNano())
		p.playing.Store(false)
	}()
	if err := p.mixer.aiQ.Write(ctx, raw); err != nil {
		p.mixer.aiQ.Clear()
		p.mixer.FlushHardware()
		return err
	}
	if ctx != nil {
		done := make(chan struct{})
		go func() {
			p.mixer.DrainAIGraceful(10 * time.Second)
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
			p.mixer.aiQ.Clear()
			p.mixer.FlushHardware()
			return ctx.Err()
		}
	} else {
		p.mixer.DrainAIGraceful(10 * time.Second)
	}
	return nil
}

// playLocalCompressedAudio48k decodes a local compressed audio file (e.g. OGG Opus)
// 100% offline via the existing clova-media-dec binary (0 extra daemons) and streams
// 48 kHz stereo S16_LE PCM through the existing AudioMixer with instant cancel support.
func (p *AudioPlayer) playLocalCompressedAudio48k(ctx context.Context, path string) error {
	if p == nil || p.mixer == nil {
		return errors.New("audio player unavailable")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("audio path empty")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return fmt.Errorf("audio file missing: %s", path)
	}
	decBin := resolveNativeDecoderBin()
	if decBin == "" {
		return errors.New("clova-media-dec not found")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	p.AbortStream()
	p.playing.Store(true)
	p.mixer.SetAIStreamOpen(true)
	defer func() {
		p.mixer.SetAIStreamOpen(false)
		p.lastEndNs.Store(time.Now().UnixNano())
		p.playing.Store(false)
	}()

	cmd := exec.CommandContext(ctx, decBin,
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", path,
		"-vn",
		"-acodec", "pcm_s16le",
		"-ar", "48000",
		"-ac", "2",
		"-f", "s16le",
		"pipe:1",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	buf := make([]byte, 3840) // 20ms stereo 48kHz PCM16
	var readErr error
	var totalBytes int64
	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			totalBytes += int64(n)
			if werr := p.mixer.aiQ.Write(ctx, buf[:n]); werr != nil {
				readErr = werr
				break
			}
		}
		if err != nil {
			if err != io.EOF {
				readErr = err
			}
			break
		}
	}

	if ctx.Err() != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		p.mixer.aiQ.Clear()
		p.mixer.FlushHardware()
		return ctx.Err()
	}

	waitErr := cmd.Wait()
	if totalBytes == 0 {
		if readErr != nil {
			return readErr
		}
		if waitErr != nil {
			return waitErr
		}
		return errors.New("decoder produced 0 audio bytes")
	}
	p.mixer.SetAIStreamOpen(false)
	p.mixer.DrainAIGraceful(5 * time.Second)
	return nil
}

func genTone48kStereo(freqs []float64, durMs int, amp float64) []byte {
	const sr = 48000
	perTone := (sr * durMs) / 1000
	out := make([]byte, len(freqs)*perTone*4)
	off := 0
	for _, f := range freqs {
		for i := 0; i < perTone; i++ {
			env := 1.0
			fade := sr / 100 // 10ms fade
			if i < fade {
				env = float64(i) / float64(fade)
			} else if i > perTone-fade {
				env = float64(perTone-i) / float64(fade)
			}
			v := int16(amp * env * math.Sin(2*math.Pi*f*float64(i)/float64(sr)))
			binary.LittleEndian.PutUint16(out[off:off+2], uint16(v))
			binary.LittleEndian.PutUint16(out[off+2:off+4], uint16(v))
			off += 4
		}
	}
	return out
}

func (p *AudioPlayer) PlayPip(f1, f2 float64, ms int) {
	if f2 > 0 {
		_ = p.PlayRaw48kStereo(genTone48kStereo([]float64{f1, f2}, ms, 6000))
	} else {
		_ = p.PlayRaw48kStereo(genTone48kStereo([]float64{f1}, ms, 5000))
	}
}

func (p *AudioPlayer) RecentlyPlayed(d time.Duration) bool {
	if p.playing.Load() || p.mixer.AIRecentlyPlayed(d) {
		return true
	}
	last := p.lastEndNs.Load()
	if last == 0 {
		return false
	}
	return time.Since(time.Unix(0, last)) < d
}

// ---------- DC Blocker + Gain + Speech/Noise DSP Analyzer ----------

type FrameMetrics struct {
	TotalRMS   float64
	VoiceRMS   float64 // 300-3000 Hz vocal formant band RMS
	HighRMS    float64 // >3000 Hz hiss/rain band RMS
	VoiceRatio float64 // VoiceRMS / (TotalRMS + 1)
	HighRatio  float64 // HighRMS / (VoiceRMS + 1)
	ZCR        float64 // Zero-crossing rate (0.0..1.0)
}

type DCBlocker struct {
	prevIn   float64
	prevOut  float64
	gain     float64
	hpPrevIn float64
	hpPrevY  float64
	lpPrevY  float64
}

func (d *DCBlocker) Process(in []byte, out []byte) FrameMetrics {
	const (
		hpAlpha = 0.8946 // 300 Hz high-pass @ 16 kHz
		lpAlpha = 0.5409 // 3000 Hz low-pass @ 16 kHz
	)
	n := len(in) / 2
	var sumSq, voiceSq, highSq float64
	var prevSign bool
	var crossings int
	for i := 0; i < n; i++ {
		x := float64(int16(binary.LittleEndian.Uint16(in[i*2 : i*2+2])))
		y := x - d.prevIn + dcAlpha*d.prevOut
		d.prevIn = x
		d.prevOut = y
		scaled := y * d.gain
		if scaled > 32767 {
			scaled = 32767
		} else if scaled < -32768 {
			scaled = -32768
		}
		s := int16(math.Round(scaled))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(s))
		sf := float64(s)
		sumSq += sf * sf

		// 300-3000 Hz voice formant bandpass & >3000 Hz hiss/rain residual
		hp := hpAlpha * (d.hpPrevY + sf - d.hpPrevIn)
		d.hpPrevIn = sf
		d.hpPrevY = hp
		bp := d.lpPrevY + lpAlpha*(hp-d.lpPrevY)
		d.lpPrevY = bp
		hi := hp - bp
		voiceSq += bp * bp
		highSq += hi * hi

		sign := s >= 0
		if i > 0 && sign != prevSign {
			crossings++
		}
		prevSign = sign
	}
	tot := math.Sqrt(sumSq / float64(n))
	vrms := math.Sqrt(voiceSq / float64(n))
	hrms := math.Sqrt(highSq / float64(n))
	zcr := 0.0
	if n > 1 {
		zcr = float64(crossings) / float64(n-1)
	}
	return FrameMetrics{
		TotalRMS:   tot,
		VoiceRMS:   vrms,
		HighRMS:    hrms,
		VoiceRatio: vrms / (tot + 1.0),
		HighRatio:  hrms / (vrms + 1.0),
		ZCR:        zcr,
	}
}

// ---------- Config, Identity & OTA ----------

type ClovaConfig struct {
	OTAURL           string  `json:"ota_url,omitempty"`
	WSURL            string  `json:"ws_url,omitempty"`
	DevicePlaneWSURL string  `json:"device_plane_ws_url,omitempty"`
	DevicePlaneToken string  `json:"device_plane_token,omitempty"`
	GeniusWSURL      string  `json:"genius_device_ws_url,omitempty"`
	DeviceName       string  `json:"device_name,omitempty"`
	MCPEndpoint      string  `json:"mcp_endpoint,omitempty"`
	WakeWord         string  `json:"wake_word,omitempty"`
	WakeCutoff           float64 `json:"wake_cutoff,omitempty"`
	WakeWindow           int     `json:"wake_window,omitempty"`
	ThinkingChime        *bool   `json:"thinking_chime,omitempty"`
	ThinkingChimeDelayMs int     `json:"thinking_chime_delay_ms,omitempty"`
	WebIntelEnabled      *bool   `json:"web_intel_enabled,omitempty"`
	WebIntelBin          string  `json:"web_intel_bin,omitempty"`
	WebIntelCAFile       string  `json:"web_intel_ca_file,omitempty"`
	WebIntelTimeoutMs    int     `json:"web_intel_timeout_ms,omitempty"`
}

// clovaReleasePath is written by the rootfs builder with the version of the
// image being cut. Reading it makes the running image the authority on its own
// version, so the banner cannot claim v1.0 on a device running v1.1.
var clovaReleasePath = "/etc/clova-release"

var labRAMOnly = detectRAMOnlyMode()

func volumeFilePath() string {
	if labRAMOnly {
		return labVolumePath
	}
	return "/etc/xiaozhi/volume"
}

// compiledInClovaVersion is only a fallback for a device whose release file is
// missing or unreadable; it should track internal/edition.Version.
const compiledInClovaVersion = "1.5.1-public"

func clovaVersion() string {
	if labRAMOnly {
		return compiledInClovaVersion
	}
	b, err := os.ReadFile(clovaReleasePath)
	if err != nil {
		return compiledInClovaVersion
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "CLOVA_VERSION=") {
			continue
		}
		value := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "CLOVA_VERSION=")), `"'`)
		if value != "" {
			return value
		}
	}
	return compiledInClovaVersion
}

func loadClovaConfig() *ClovaConfig {
	cfg := &ClovaConfig{
		OTAURL:     otaURL,
		DeviceName: "clova-on-plus",
		WakeWord:   "alexa",
	}
	if b, err := os.ReadFile("/etc/xiaozhi/config.json"); err == nil {
		var parsed ClovaConfig
		if json.Unmarshal(b, &parsed) == nil {
			if strings.TrimSpace(parsed.OTAURL) != "" {
				cfg.OTAURL = strings.TrimSpace(parsed.OTAURL)
			}
			cfg.WSURL = strings.TrimSpace(parsed.WSURL)
			cfg.DevicePlaneWSURL = strings.TrimSpace(parsed.DevicePlaneWSURL)
			cfg.DevicePlaneToken = strings.TrimSpace(parsed.DevicePlaneToken)
			cfg.GeniusWSURL = strings.TrimSpace(parsed.GeniusWSURL)
			if strings.TrimSpace(parsed.DeviceName) != "" {
				cfg.DeviceName = strings.TrimSpace(parsed.DeviceName)
			}
			cfg.MCPEndpoint = strings.TrimSpace(parsed.MCPEndpoint)
			if strings.TrimSpace(parsed.WakeWord) != "" {
				cfg.WakeWord = strings.ToLower(strings.TrimSpace(parsed.WakeWord))
			}
			if parsed.WakeCutoff > 0 && parsed.WakeCutoff < 1.0 {
				cfg.WakeCutoff = parsed.WakeCutoff
			}
			if parsed.WakeWindow >= 1 && parsed.WakeWindow <= 20 {
				cfg.WakeWindow = parsed.WakeWindow
			}
			if parsed.ThinkingChime != nil {
				v := *parsed.ThinkingChime
				cfg.ThinkingChime = &v
			}
			if parsed.ThinkingChimeDelayMs > 0 {
				cfg.ThinkingChimeDelayMs = parsed.ThinkingChimeDelayMs
			}
			if parsed.WebIntelEnabled != nil {
				v := *parsed.WebIntelEnabled
				cfg.WebIntelEnabled = &v
			}
			cfg.WebIntelBin = strings.TrimSpace(parsed.WebIntelBin)
			cfg.WebIntelCAFile = strings.TrimSpace(parsed.WebIntelCAFile)
			if parsed.WebIntelTimeoutMs > 0 {
				cfg.WebIntelTimeoutMs = parsed.WebIntelTimeoutMs
			}
		}
	}
	// The provisioning portal stores the chosen OTA server separately so that
	// config.json — Genius MCP and Device Plane included — is never rewritten.
	if b, err := os.ReadFile("/etc/xiaozhi/server.json"); err == nil {
		var parsed struct {
			OTAURL string `json:"ota_url"`
		}
		if json.Unmarshal(b, &parsed) == nil {
			if chosen := strings.TrimSpace(parsed.OTAURL); validServerURL(chosen) {
				cfg.OTAURL = chosen
				// A self-hosted server hands out its own websocket URL, so a
				// pinned ws_url from config.json must not override it.
				cfg.WSURL = ""
			}
		}
	}
	// Same for the wake word: the portal and the Windows installer write it to
	// its own file, so config.json stays untouched.
	if b, err := os.ReadFile("/etc/xiaozhi/wakeword.json"); err == nil {
		var parsed struct {
			WakeWord string `json:"wake_word"`
		}
		if json.Unmarshal(b, &parsed) == nil {
			if chosen := normalizeWakeWordName(parsed.WakeWord); chosen != "" {
				cfg.WakeWord = chosen
			}
		}
	}
	if ew := strings.ToLower(strings.TrimSpace(os.Getenv("CLOVA_WAKE_WORD"))); ew != "" {
		cfg.WakeWord = ew
	}
	return cfg
}

// mwwModelDir is where the microWakeWord models live. It is a variable so the
// resolution rules can be tested without a device.
var mwwModelDir = "/opt/mww/model"

// wakeWordModels are the models the device ships in /opt/mww/model and that
// the existing kws_stdin engine can load. Only one is ever active.
var wakeWordModels = []string{"alexa", "jarvis"}

// normalizeWakeWordName returns a supported model name, or "" when the value is
// empty or unknown so the caller keeps the default.
func normalizeWakeWordName(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	for _, name := range wakeWordModels {
		if value == name {
			return name
		}
	}
	return ""
}

// validServerURL accepts only a plain http(s) endpoint. https is always used
// with full certificate verification; plain http is refused for anything that
// is not on the local network.
func validServerURL(raw string) bool {
	if raw == "" || len(raw) > 200 || strings.IndexFunc(raw, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	if parsed.Scheme != "http" {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

type kwsLaunchSpec struct {
	Name      string
	ModelPath string
	Cutoff    float64
	Window    int
	FellBack  bool
}

func resolveWakeWordSpec(cfg *ClovaConfig) kwsLaunchSpec {
	requested := ""
	if cfg != nil {
		requested = strings.ToLower(strings.TrimSpace(cfg.WakeWord))
	}
	name := "alexa"
	// A name that is not shipped must never be loaded, and must not pass
	// silently either: FellBack makes the client say so at start-up.
	missing := false
	if requested != "" && requested != "alexa" {
		if known := normalizeWakeWordName(requested); known != "" {
			name = known
		} else {
			missing = true
		}
	}
	spec := kwsLaunchSpec{
		Name:      name,
		ModelPath: filepath.Join(mwwModelDir, name+".tflite"),
		Cutoff:    0.90,
		Window:    5,
	}
	if st, err := os.Stat(spec.ModelPath); err != nil || st.Size() < 1024 {
		if name != "alexa" {
			missing = true
			spec.Name = "alexa"
			spec.ModelPath = filepath.Join(mwwModelDir, "alexa.tflite")
		}
	}
	spec.FellBack = missing
	// Read model-specific defaults from /opt/mww/model/<name>.json if available
	metaPath := filepath.Join(mwwModelDir, spec.Name+".json")
	if b, err := os.ReadFile(metaPath); err == nil {
		var meta struct {
			Micro struct {
				ProbabilityCutoff float64 `json:"probability_cutoff"`
				SlidingWindowSize int     `json:"sliding_window_size"`
			} `json:"micro"`
		}
		if json.Unmarshal(b, &meta) == nil {
			if meta.Micro.ProbabilityCutoff > 0 && meta.Micro.ProbabilityCutoff < 1.0 {
				spec.Cutoff = meta.Micro.ProbabilityCutoff
			}
			if meta.Micro.SlidingWindowSize >= 1 && meta.Micro.SlidingWindowSize <= 20 {
				spec.Window = meta.Micro.SlidingWindowSize
			}
		}
	}
	if cfg != nil && !missing {
		if cfg.WakeCutoff > 0 && cfg.WakeCutoff < 1.0 {
			spec.Cutoff = cfg.WakeCutoff
		}
		if cfg.WakeWindow >= 1 && cfg.WakeWindow <= 20 {
			spec.Window = cfg.WakeWindow
		}
	}
	return spec
}

func generateUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func readDeviceID(iface string) string {
	if b, err := os.ReadFile("/etc/xiaozhi/device_id"); err == nil {
		if s := strings.ToLower(strings.TrimSpace(string(b))); len(s) == 17 {
			return s
		}
	}
	if b, err := os.ReadFile(filepath.Join("/sys/class/net", iface, "address")); err == nil {
		if s := strings.ToLower(strings.TrimSpace(string(b))); len(s) == 17 {
			if !labRAMOnly {
				_ = os.MkdirAll("/etc/xiaozhi", 0755)
				_ = os.WriteFile("/etc/xiaozhi/device_id", []byte(s+"\n"), 0644)
			}
			return s
		}
	}
	return "00:00:00:00:00:00"
}

func readClientID() string {
	for _, p := range []string{"/etc/xiaozhi/client-id", "/etc/xiaozhi-client-id"} {
		if b, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return s
			}
		}
	}
	u := generateUUIDv4()
	if !labRAMOnly {
		_ = os.MkdirAll("/etc/xiaozhi", 0755)
		_ = os.WriteFile("/etc/xiaozhi/client-id", []byte(u+"\n"), 0644)
	}
	return u
}

func checkOTA(endpoint, deviceID, clientID string) (*OTAResponse, error) {
	if endpoint == "" {
		endpoint = otaURL
	}
	serial := "CLOVA-" + strings.ToUpper(strings.ReplaceAll(deviceID, ":", ""))
	payload := map[string]any{
		"version":         2,
		"mac_address":     deviceID,
		"uuid":            clientID,
		"serial_number":   serial,
		"chip_model_name": "a113x",
		"application": map[string]any{
			"name":    "clova-on",
			"version": "1.6.0",
		},
		"board": map[string]any{
			"type": "clova-on",
			"name": "clova-on",
			"mac":  deviceID,
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Device-Id", deviceID)
	req.Header.Set("Client-Id", clientID)
	req.Header.Set("Serial-Number", serial)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Activation-Version", "1")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("OTA HTTP %d", resp.StatusCode)
	}
	var out OTAResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.WebSocket.URL == "" {
		out.WebSocket.URL = defaultWSURL
	}
	return &out, nil
}

// ---------- Main Clova Client Controller ----------

type ClovaApp struct {
	iface    string
	otaURL   string
	deviceID string
	clientID string
	wsURL    string
	wsToken  string
	kwsSpec  kwsLaunchSpec
	player   *AudioPlayer
	thinkingChime   *thinkingChimeController
	media    *MediaPlayer
	yt        *YouTubeRunner
	webIntel  *webintel.Adapter
	weather   *WeatherService
	scheduler *LocalScheduler
	quran     *QuranService
	prayer    *PrayerService
	library   *MediaLibrary
	apiAuth  *LocalAPIAuth
	apiTLS   *LocalAPITLS
	genius   *GeniusPlaneClient
	greetRaw []byte
	byeRaw   []byte

	// pendingActivationCode is the code from the latest OTA response; non-empty
	// only while the device is still unactivated.
	pendingActivationCode string

	stateInt           atomic.Int32
	micMuted           atomic.Bool
	btBusy             atomic.Bool
	btMuted            atomic.Bool
	btActive           atomic.Bool
	pendingBTAction     atomic.Int32 // 1 = enable BT after TTS stop, -1 = disable BT
	pendingWiFiReconfig atomic.Bool  // true = enter Wi-Fi AP setup right after TTS stop
	mediaStartedInSess    atomic.Int32 // 1 = media.play_url / resume triggered during active voice turn
	mcpMediaHandledInTurn atomic.Bool
	pendingVoiceSTT       atomic.Value // string: Indonesian STT matched locally if MCP skips tool call
	goodbyeLock           atomic.Bool
	btNotifyMu         sync.Mutex    // serialises BT voice notifications with BT mode transitions
	btWatchGen         atomic.Uint64 // BT session generation for the connection watcher

	wsMu      sync.Mutex
	wsConn    *websocket.Conn
	sessionID string
	wsWriteMu sync.Mutex
	wsCancel    context.CancelFunc
	wsConnected atomic.Bool

	// Session timing & counters
	stateSinceNs          atomic.Int64
	lastValidActivityNs   atomic.Int64
	lastServerProgressNs  atomic.Int64
	consecutiveEmptyTurns atomic.Int32
	turnsInSess           atomic.Int32
	noSpeechGrace         atomic.Bool
	sttInTurn             atomic.Bool
	wakeAckPending        atomic.Bool
	wakeAckTimeout        time.Duration

	// Settings
	idleStandbySec        int
	processingWatchdogSec int
	wakeWaitMs            int
	silenceMs             int
	maxUtteranceMs        int
	micGain               float64

	// Channels
	wakeCh    chan string
	wakeAckCh chan struct{}
	btnOCh    chan struct{}
	btVolCh  chan int
	opusTxCh chan []byte
	pcmEncIn io.WriteCloser
	pcmEncMu sync.Mutex
}

func (a *ClovaApp) startBTVolumeWorker() {
	go func() {
		var pending int
		var hasPending bool
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		for {
			select {
			case v := <-a.btVolCh:
				pending = v
				hasPending = true
				timer.Reset(100 * time.Millisecond)
			case <-timer.C:
				if hasPending {
					hasPending = false
					_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "volume", strconv.Itoa(pending)).Run()
				}
			}
		}
	}()
}

func (a *ClovaApp) queueBTVolume(v int) {
	select {
	case a.btVolCh <- v:
	default:
		select {
		case <-a.btVolCh:
		default:
		}
		a.btVolCh <- v
	}
}

func (a *ClovaApp) State() State {
	return State(a.stateInt.Load())
}

func (a *ClovaApp) setMasterVolume(v int) int {
	nv := a.player.SetVolume(v)
	fmt.Printf("[VOL] Master volume -> %d%%\n", nv)
	if a.btActive.Load() {
		a.btMuted.Store(false)
		a.queueBTVolume(nv)
	}
	return nv
}

func (a *ClovaApp) adjustMasterVolume(delta int) int {
	nv := a.player.AdjustVolume(delta)
	fmt.Printf("[VOL] Master volume (%+d) -> %d%%\n", delta, nv)
	if a.btActive.Load() {
		a.btMuted.Store(false)
		a.queueBTVolume(nv)
	}
	return nv
}

func formatPlaybackSummary(ms MediaStatus) string {
	source := "Media"
	if ms.Kind == "radio" {
		source = "Radio"
	} else if ms.Kind == "music" {
		source = "Musik"
	}
	label := ms.Title
	if label == "" {
		label = source
	}
	songNote := ""
	if ms.ICYTitle != "" && ms.ICYTitle != ms.Title {
		songNote = fmt.Sprintf(" Lagu yang sedang diputar: %s.", ms.ICYTitle)
	}
	switch ms.State {
	case "playing":
		return fmt.Sprintf("%s %s sedang diputar normal (volume 100%%).%s", source, label, songNote)
	case "ducked":
		return fmt.Sprintf("%s %s sedang berjalan dengan suara dikecilkan sementara (ducked %d%%) selama percakapan, BUKAN dijeda/paused; volume akan otomatis kembali 100%% setelah percakapan selesai.%s", source, label, ms.DuckPercent, songNote)
	case "paused":
		return fmt.Sprintf("%s %s sedang dijeda secara eksplisit oleh pengguna (paused).%s", source, label, songNote)
	default:
		return "Tidak ada musik atau radio yang sedang diputar (stopped)."
	}
}

func (a *ClovaApp) getDeviceStatus() map[string]any {
	var ms MediaStatus
	if a.media != nil {
		ms = a.media.Status()
	}
	var duckTarget, duckCur float64
	var eqMap map[string]any
	var balMap map[string]any
	vol := 0
	if a.player != nil {
		vol = a.player.Volume()
		if a.player.mixer != nil {
			duckTarget = a.player.mixer.DuckTarget()
			duckCur = a.player.mixer.DuckCurrent()
			if a.player.mixer.eq != nil {
				eqMap = a.player.mixer.eq.StatusMap()
				balMap = a.player.mixer.eq.BalanceStatusMap(vol, a.player.gainFactor(), duckTarget, duckCur)
			}
		}
	}
	var libMap map[string]any
	if a.library != nil {
		libMap = a.library.SummaryMap()
	}
	return map[string]any{
		"ok":               true,
		"device_id":        a.deviceID,
		"name":             "clova-on-plus",
		"state":            a.State().String(),
		"volume":           vol,
		"mic_muted":        a.micMuted.Load(),
		"bluetooth":        a.btActive.Load(),
		"duck_target":      duckTarget,
		"duck_current":     duckCur,
		"media":            ms,
		"now_playing":      a.nowPlayingMetadata(),
		"library":          libMap,
		"eq":               eqMap,
		"audio_balance":    balMap,
		"playback_summary": formatPlaybackSummary(ms),
	}
}

func (a *ClovaApp) returnToIdleState() {
	if a.btActive.Load() {
		a.player.mixer.SetSuspended(true)
		_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "resume-audio").Run()
		a.setState(StateBluetooth)
		return
	}
	// Auto-resume ONLY if media was temporarily paused due to a voice interrupt
	// (explicit stop or explicit user pause NEVER auto-resumes!)
	if a.media.IsActive() {
		if a.media.IsInterruptPaused() {
			a.media.InterruptResume()
			a.setState(StateMediaPlaying)
			return
		}
		if a.media.IsUserPaused() {
			a.setState(StateStandby)
			return
		}
		a.media.ReleasePreHold()
		a.setState(StateMediaPlaying)
		return
	}
	a.setState(StateStandby)
}

func (a *ClovaApp) enterMediaPlayingFromSession(reason string) {
	fmt.Printf("[ARBIT] %s -> tutup sesi AI & masuk MEDIA_PLAYING\n", reason)
	a.mediaStartedInSess.Store(0)
	a.closeWS()
	if a.media != nil {
		a.media.ReleasePreHold()
		if a.media.IsInterruptPaused() {
			a.media.InterruptResume()
		}
	}
	a.setState(StateMediaPlaying)
}

func (a *ClovaApp) startGeniusMedia(url, title, kind string) error {
	return a.startGeniusMediaWithEngine(url, title, kind, "auto")
}

func (a *ClovaApp) startGeniusMediaWithEngine(url, title, kind, engine string) error {
	return a.startGeniusMediaWithOpts(MediaPlayOpts{
		URL:    url,
		Title:  title,
		Kind:   kind,
		Engine: engine,
	})
}

func (a *ClovaApp) startGeniusMediaWithOpts(opts MediaPlayOpts) error {
	a.ensureExitBluetoothForGenius()

	st := a.State()
	if st == StateProcessing || st == StateSpeaking || st == StateGreeting {
		opts.PreHold = true
		a.mediaStartedInSess.Store(1)
		if err := a.media.PlayWithOpts(opts); err != nil {
			a.mediaStartedInSess.Store(0)
			return err
		}
		go func() {
			time.Sleep(5 * time.Second)
			if a.mediaStartedInSess.Load() == 1 && a.media.IsActive() {
				cur := a.State()
				if cur != StateSpeaking {
					a.enterMediaPlayingFromSession("watchdog media.play_url")
				}
			}
		}()
		return nil
	}

	opts.PreHold = false
	a.mediaStartedInSess.Store(0)
	a.player.AbortStream()
	a.closeWS()
	if err := a.media.PlayWithOpts(opts); err != nil {
		return err
	}
	a.setState(StateMediaPlaying)
	return nil
}

func (a *ClovaApp) stopGeniusMedia(emitEvent bool) {
	if a.library != nil {
		a.library.playGen.Add(1)
	}
	a.mediaStartedInSess.Store(0)
	a.media.Stop(emitEvent)
	if a.State() == StateMediaPlaying {
		a.setState(StateStandby)
	}
}

func (a *ClovaApp) pauseGeniusMedia() bool {
	a.mediaStartedInSess.Store(0)
	ok := a.media.Pause()
	if ok && a.State() == StateMediaPlaying {
		a.setState(StateStandby)
	}
	return ok
}

func (a *ClovaApp) resumeGeniusMedia() bool {
	st := a.State()
	if st == StateProcessing || st == StateSpeaking || st == StateGreeting {
		if a.media.Resume(true) {
			a.mediaStartedInSess.Store(1)
			return true
		}
		return false
	}
	if a.media.Resume(false) {
		a.closeWS()
		a.setState(StateMediaPlaying)
		return true
	}
	return false
}

func (a *ClovaApp) scheduleThinkingChimeIfValid() {
	if a.thinkingChime == nil || a.player == nil || a.player.mixer == nil {
		return
	}
	if !a.sttInTurn.Load() || a.noSpeechGrace.Load() {
		return
	}
	a.thinkingChime.Schedule(func() bool {
		return a.State() == StateProcessing &&
			a.sttInTurn.Load() &&
			!a.noSpeechGrace.Load() &&
			!a.player.playing.Load() &&
			!a.player.mixer.suspended.Load()
	}, func(pcm []byte) {
		if a.State() != StateProcessing || a.player.playing.Load() {
			return
		}
		_ = a.player.mixer.aiQ.Write(nil, pcm)
	})
}

func (a *ClovaApp) setState(st State) {
	if st != StateProcessing && a.thinkingChime != nil {
		a.thinkingChime.Cancel()
	}
	prev := State(a.stateInt.Swap(int32(st)))
	a.stateSinceNs.Store(time.Now().UnixNano())
	if prev != st {
		fmt.Printf("[STATE] %s -> %s\n", prev, st)
	}
	switch st {
	case StateStandby:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(1.0)
		if a.micMuted.Load() {
			setLED("red")
		} else {
			setLED("green")
		}
	case StateMediaPlaying:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(1.0)
		setLED("cyan")
	case StateSpeaking:
		// Event-driven ducking: AI speaking drops background radio to 12%
		// (user-paused or preHold media stays completely silent).
		a.player.mixer.SetDuckTarget(0.12)
		if a.media != nil && a.media.IsInterruptPaused() {
			a.media.SetDuckSpeaking(true)
		}
		setLED("cyan")
	case StateGreeting, StateGoodbye:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(0.0)
		setLED("cyan")
	case StateListening:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(0.0)
		setLED("blue")
	case StateProcessing:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.scheduleThinkingChimeIfValid()
		a.player.mixer.SetDuckTarget(0.0)
		setLED("yellow")
	case StateFollowUp:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(0.0)
		setLED("magenta")
	case StateBluetooth:
		if a.media != nil {
			a.media.SetDuckSpeaking(false)
		}
		a.player.mixer.SetDuckTarget(0.0)
		setLED("cyan")
	}
}

func (a *ClovaApp) touchValidActivity() {
	now := time.Now().UnixNano()
	a.lastValidActivityNs.Store(now)
	a.lastServerProgressNs.Store(now)
	a.consecutiveEmptyTurns.Store(0)
}

func (a *ClovaApp) touchServerProgress() {
	a.lastServerProgressNs.Store(time.Now().UnixNano())
}

func (a *ClovaApp) elapsedSinceServerProgress() time.Duration {
	st := a.stateSinceNs.Load()
	sp := a.lastServerProgressNs.Load()
	if sp > st {
		return time.Since(time.Unix(0, sp))
	}
	return time.Since(time.Unix(0, st))
}

func (a *ClovaApp) currentIdleLimitSec() int {
	idleLimit := a.idleStandbySec
	if a.media.IsInterruptPaused() && idleLimit > 10 {
		idleLimit = 10
	}
	return idleLimit
}

func (a *ClovaApp) idleSinceValidActivity() time.Duration {
	ts := a.lastValidActivityNs.Load()
	if ts == 0 {
		return time.Since(time.Unix(0, a.stateSinceNs.Load()))
	}
	return time.Since(time.Unix(0, ts))
}

func (a *ClovaApp) sendWSJSON(msg map[string]any) error {
	a.wsMu.Lock()
	conn := a.wsConn
	sid := a.sessionID
	a.wsMu.Unlock()
	if conn == nil {
		return errors.New("ws not connected")
	}
	if _, ok := msg["session_id"]; !ok && sid != "" {
		msg["session_id"] = sid
	}
	a.wsWriteMu.Lock()
	defer a.wsWriteMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteJSON(msg)
}

func (a *ClovaApp) sendWSBinary(frame []byte) error {
	a.wsMu.Lock()
	conn := a.wsConn
	a.wsMu.Unlock()
	if conn == nil {
		return nil
	}
	a.wsWriteMu.Lock()
	defer a.wsWriteMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(websocket.BinaryMessage, frame)
}

func (a *ClovaApp) closeWS() {
	a.wakeAckPending.Store(false)
	a.wsConnected.Store(false)
	a.wsMu.Lock()
	conn := a.wsConn
	cancel := a.wsCancel
	sid := a.sessionID
	a.wsConn = nil
	a.sessionID = ""
	a.wsCancel = nil
	a.wsMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		a.wsWriteMu.Lock()
		if sid != "" {
			_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
			_ = conn.WriteJSON(map[string]any{
				"type":       "goodbye",
				"session_id": sid,
			})
			time.Sleep(150 * time.Millisecond)
		}
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "standby"))
		_ = conn.Close()
		a.wsWriteMu.Unlock()
		fmt.Printf("[WS] Koneksi ditutup bersih (standby, session_id=%s)\n", sid)
	}
}

func (a *ClovaApp) ensureWSConnected() error {
	a.wsMu.Lock()
	if a.wsConn != nil {
		a.wsMu.Unlock()
		return nil
	}
	a.wsMu.Unlock()

	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	hdr := http.Header{}
	if a.wsToken != "" {
		hdr.Set("Authorization", "Bearer "+a.wsToken)
	}
	hdr.Set("Protocol-Version", "1")
	hdr.Set("Device-Id", a.deviceID)
	hdr.Set("Client-Id", a.clientID)

	t0 := time.Now()
	conn, resp, err := dialer.Dial(a.wsURL, hdr)
	if err != nil {
		// Refresh OTA token once on auth failure
		if resp != nil && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			if ota, oerr := checkOTA(a.otaURL, a.deviceID, a.clientID); oerr == nil && ota.WebSocket.URL != "" {
				a.wsURL = ota.WebSocket.URL
				a.wsToken = ota.WebSocket.Token
				if a.wsToken != "" {
					hdr.Set("Authorization", "Bearer "+a.wsToken)
				}
				conn, _, err = dialer.Dial(a.wsURL, hdr)
			}
		}
		if err != nil {
			return err
		}
	}

	hello := map[string]any{
		"type":      "hello",
		"version":   1,
		"transport": "websocket",
		"features": map[string]any{
			"mcp": true,
		},
		"audio_params": map[string]any{
			"format":         "opus",
			"sample_rate":    16000,
			"channels":       1,
			"frame_duration": 60,
		},
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteJSON(hello); err != nil {
		_ = conn.Close()
		return err
	}

	// Wait for hello ack from Tenclass
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var sid string
	for {
		mt, raw, err := conn.ReadMessage()
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("hello ack: %w", err)
		}
		if mt == websocket.TextMessage {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m["type"] == "hello" {
				if s, ok := m["session_id"].(string); ok {
					sid = s
				}
				break
			}
		}
	}
	_ = conn.SetReadDeadline(time.Time{})

	ctx, cancel := context.WithCancel(context.Background())
	a.wsMu.Lock()
	a.wsConn = conn
	a.sessionID = sid
	a.wsCancel = cancel
	a.wsConnected.Store(true)
	a.wsMu.Unlock()

	fmt.Printf("[WS] Handshake OK on-demand (%dms) device=%s client=%s session_id=%s token=(%s)\n",
		time.Since(t0).Milliseconds(), a.deviceID, a.clientID, sid, tokenDigest(a.wsToken))

	// Keepalive Ping loop (every 20s while active session is open)
	go func(c *websocket.Conn, cx context.Context) {
		tk := time.NewTicker(20 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-cx.Done():
				return
			case <-tk.C:
				a.wsWriteMu.Lock()
				_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
				err := c.WriteMessage(websocket.PingMessage, nil)
				a.wsWriteMu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}(conn, ctx)

	// WS Receiver loop
	go a.wsReadLoop(conn)
	return nil
}

func (a *ClovaApp) wsReadLoop(conn *websocket.Conn) {
	var opusFrames int
	for {
		mt, raw, err := conn.ReadMessage()
		if err != nil {
			a.wsMu.Lock()
			isCurrent := (a.wsConn == conn)
			closedSID := a.sessionID
			if isCurrent {
				a.wsConn = nil
				a.sessionID = ""
				if a.wsCancel != nil {
					a.wsCancel()
					a.wsCancel = nil
				}
				if isCurrent {
					a.wsConnected.Store(false)
				}
			}
			a.wsMu.Unlock()
			if isCurrent {
				st := a.State()
				if st != StateStandby && st != StateGoodbye && st != StateBluetooth && st != StateMediaPlaying {
					fmt.Printf("[WS] Koneksi selesai/terputus saat %s (session_id=%s, err=%s) -> kembali idle\n",
						st, closedSID, scrubSecrets(err.Error(), a.wsURL, redactURL(a.wsURL), a.wsToken))
					a.player.StopStream()
					a.returnToIdleState()
				}
			}
			return
		}

		if mt == websocket.BinaryMessage {
			opusFrames++
			if a.State() == StateSpeaking || a.State() == StateProcessing || a.State() == StateListening || a.State() == StateGreeting {
				if a.State() != StateSpeaking {
					a.setState(StateSpeaking)
				}
				_ = a.player.WriteOpus(raw)
			}
			continue
		}

		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		typ, _ := m["type"].(string)
		switch typ {
		case "stt":
			text, _ := m["text"].(string)
			fmt.Printf("[ANDA (STT)] %s\n", text)
			if strings.TrimSpace(text) != "" {
				a.sttInTurn.Store(true)
				a.noSpeechGrace.Store(false)
				a.mcpMediaHandledInTurn.Store(false)
				if intent := parseIndonesianVoiceIntent(text); intent.Kind != IntentNone {
					a.pendingVoiceSTT.Store(text)
					fmt.Printf("[VOICE-INTENT] STT kandidat lokal: %s (%q)\n", intent.Kind, intent.Query)
				} else {
					a.pendingVoiceSTT.Store("")
				}
				a.touchValidActivity()
			}
			if a.State() == StateListening {
				a.setState(StateProcessing)
			} else if a.State() == StateProcessing {
				a.scheduleThinkingChimeIfValid()
			}
		case "llm":
			emo, _ := m["emotion"].(string)
			txt, _ := m["text"].(string)
			a.touchServerProgress()
			fmt.Printf("[XIAOZHI (LLM)] %s %s\n", emo, txt)
		case "mcp":
			a.touchServerProgress()
			go a.handleDeviceMCP(m["payload"])
		case "tts":
			state, _ := m["state"].(string)
			switch state {
			case "start":
				if a.thinkingChime != nil {
					a.thinkingChime.Cancel()
				}
				if a.player != nil && a.player.mixer != nil && !a.player.playing.Load() {
					a.player.mixer.aiQ.Clear()
				}
				opusFrames = 0
				a.noSpeechGrace.Store(false)
				a.sttInTurn.Store(true)
				if a.wakeAckPending.Load() {
					if a.wakeAckCh != nil {
						select {
						case a.wakeAckCh <- struct{}{}:
						default:
						}
					}
				} else {
					a.turnsInSess.Add(1)
				}
				a.setState(StateSpeaking)
				_ = a.player.StartStream()
				fmt.Println("[XIAOZHI (TTS:start)]")
			case "sentence_start":
				txt, _ := m["text"].(string)
				fmt.Printf("[XIAOZHI (TTS:sentence_start)] %s\n", txt)
			case "stop":
				a.player.StopStream()
				fmt.Printf("[XIAOZHI (TTS:stop)] (frames=%d)\n", opusFrames)
				// 1. Voice Bluetooth ON/OFF: keep single feedback (Xiaozhi TTS when audible, chime fallback only if 0 TTS frames).
				switch a.pendingBTAction.Swap(0) {
				case 1:
					a.closeWS()
					go a.setBluetoothModeWithFeedback(true, opusFrames == 0)
					continue
				case -1:
					if opusFrames == 0 {
						a.btNotifyMu.Lock()
						a.playBTClip(btVoiceExitPCM)
						a.btNotifyMu.Unlock()
					}
				}
				// 1b. Voice Wi-Fi reconfigure (self.system.reconfigure_wifi): disconnect station ONLY after
				// Xiaozhi finishes confirmation TTS; suppress clova-wifi start chime when TTS was audible.
				if a.pendingWiFiReconfig.Swap(false) {
					silent := opusFrames > 0
					go func() {
						time.Sleep(150 * time.Millisecond)
						a.closeWS()
						a.triggerWiFiReconfig(!silent)
					}()
					continue
				}
				// 2. If radio/music/playlist was started or resumed during this turn,
				// immediately close AI conversation and enter MEDIA_PLAYING (no FOLLOWUP mic open!).
				if a.mediaStartedInSess.Swap(0) != 0 && a.media.IsActive() {
					a.pendingVoiceSTT.Store("")
					a.enterMediaPlayingFromSession("perintah putar/lanjutkan media selesai")
					continue
				}
				// 2b. Local Indonesian STT fallback if cloud LLM did not invoke MCP tool.
				// CRITICAL: never strand StateSpeaking! Non-playback intents execute inline and
				// proceed to normal SPEAKING -> FOLLOWUP -> volume-recovery flow; async playback
				// intents either enter MEDIA_PLAYING (100%) on success or fall back to FOLLOWUP.
				if !a.mcpMediaHandledInTurn.Swap(false) {
					if pendingText, _ := a.pendingVoiceSTT.Load().(string); pendingText != "" {
						a.pendingVoiceSTT.Store("")
						intent := parseIndonesianVoiceIntent(pendingText)
						switch intent.Kind {
						case IntentPlayYouTube, IntentPlayRadio, IntentNext, IntentPrevious, IntentFavoritePlay, IntentPlaylistPlay:
							go func(txt string) {
								res := a.executeIndonesianVoiceIntent(context.Background(), txt)
								fmt.Printf("[VOICE-INTENT][FALLBACK] %v\n", res)
								if ok, _ := res["ok"].(bool); ok && a.media.IsActive() {
									a.enterMediaPlayingFromSession("fallback intent lokal selesai")
									return
								}
								if a.State() == StateSpeaking {
									a.touchValidActivity()
									a.setState(StateFollowUp)
								}
							}(pendingText)
							continue
						case IntentResume:
							res := a.executeIndonesianVoiceIntent(context.Background(), pendingText)
							fmt.Printf("[VOICE-INTENT][FALLBACK] %v\n", res)
							if ok, _ := res["ok"].(bool); ok && a.media.IsActive() {
								a.enterMediaPlayingFromSession("fallback resume lokal selesai")
								continue
							}
						case IntentNone:
						default:
							// Fast local control (EQ, volume, pause, stop): execute inline and continue into FOLLOWUP!
							res := a.executeIndonesianVoiceIntent(context.Background(), pendingText)
							fmt.Printf("[VOICE-INTENT][FALLBACK] %v\n", res)
						}
					}
				}
				// Drop ducked radio back to 0% immediately before echo guard opens FOLLOWUP mic
				if a.media != nil && a.media.IsInterruptPaused() {
					a.player.mixer.SetDuckTarget(0.0)
					a.media.SetDuckSpeaking(false)
				}
				// Wait 450ms echo guard after speaker finishes draining before opening follow-up/listening
				time.Sleep(vadTTSStopEchoGuardMs * time.Millisecond)
				if a.wakeAckPending.Swap(false) {
					if a.State() == StateSpeaking {
						a.touchValidActivity()
						a.beginListening("wake_after_ack", nil)
					}
					continue
				}
				if a.State() == StateSpeaking {
					a.touchValidActivity()
					a.setState(StateFollowUp)
				}
			}
		case "goodbye":
			gsid, _ := m["session_id"].(string)
			fmt.Printf("[WS] Server mengirim goodbye (session_id=%s)\n", gsid)
			a.player.StopStream()
			a.closeWS()
			if a.pendingWiFiReconfig.Swap(false) {
				go a.triggerWiFiReconfig(opusFrames == 0)
			}
			a.returnToIdleState()
		default:
			if typ != "" {
				fmt.Printf("[WS] Pesan server lain: type=%s\n", typ)
			}
		}
	}
}

func (a *ClovaApp) beginListening(reason string, preRoll [][]byte) {
	a.noSpeechGrace.Store(false)
	a.sttInTurn.Store(false)
	if err := a.sendWSJSON(map[string]any{
		"type":  "listen",
		"state": "start",
		"mode":  "auto",
	}); err != nil {
		fmt.Printf("[MIC] Gagal kirim listen/start: %v\n", err)
		a.closeWS()
		a.setState(StateStandby)
		return
	}
	fmt.Printf("[MIC] Mulai mendengar (%s)\n", reason)
	a.setState(StateListening)
	// Flush pre-roll frames so first syllable is preserved
	for _, fr := range preRoll {
		a.writePCMToOpus(fr)
	}
}

func wakeDetectText() string {
	return "Halo Xiaozhi"
}

func wifiReconfigRequestPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_WIFI_RECONFIG_PATH")); p != "" {
		return p
	}
	return "/tmp/clova-wifi/reconfig-request"
}

func (a *ClovaApp) triggerWiFiReconfig(playLocalChime bool) {
	reqPath := wifiReconfigRequestPath()
	_ = os.MkdirAll(filepath.Dir(reqPath), 0o700)
	mode := "silent\n"
	if playLocalChime {
		mode = "announce\n"
	}
	tmp := reqPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(mode), 0o600); err == nil {
		if err := os.Rename(tmp, reqPath); err != nil {
			_ = os.Remove(tmp)
		}
	}
	fmt.Printf("[WIFI] Permintaan mode pengaturan Wi-Fi dikirim ke clova-wifi (local_chime=%v)\n", playLocalChime)
}

func shouldPreservePairPINOnStop(provisioningEnv, stationReadyPath string) bool {
	if provisioningEnv != "1" {
		return false
	}
	_, err := os.Stat(stationReadyPath)
	return os.IsNotExist(err)
}

func (a *ClovaApp) startSession(withGreeting bool, reason string) {
	if a.micMuted.Load() {
		return
	}
	a.wakeAckPending.Store(false)
	if a.wakeAckCh != nil {
		select {
		case <-a.wakeAckCh:
		default:
		}
	}
	a.mediaStartedInSess.Store(0)
	a.mcpMediaHandledInTurn.Store(false)
	a.pendingVoiceSTT.Store("")
	// 1. Pause Genius media cleanly BEFORE opening mic (temporary interrupt pause -> auto-resumes if not stopped)
	if a.media.IsActive() && !a.media.IsUserPaused() {
		a.media.InterruptPause()
	}
	// 2. If currently in Bluetooth mode, temporarily pause BT audio output so AI voice can speak cleanly
	if a.btActive.Load() {
		fmt.Println("[BT] Jeda sementara audio Bluetooth untuk perintah suara ...")
		_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "pause-audio").Run()
		a.player.mixer.SetSuspended(false)
	}
	a.turnsInSess.Store(0)
	a.touchValidActivity()
	a.setState(StateGreeting)

	// Connect WebSocket on-demand IN PARALLEL with manual tactile pip when push-to-talk!
	wsErrCh := make(chan error, 1)
	go func() {
		wsErrCh <- a.ensureWSConnected()
	}()

	if !withGreeting {
		a.player.PlayPip(740, 980, 55)
		time.Sleep(250 * time.Millisecond)
	}

	if err := <-wsErrCh; err != nil {
		fmt.Printf("[WS] Gagal koneksi on-demand: %s\n", scrubSecrets(err.Error(), a.wsURL, redactURL(a.wsURL), a.wsToken))
		setLED("yellow")
		time.Sleep(800 * time.Millisecond)
		a.returnToIdleState()
		return
	}

	if a.State() != StateGreeting {
		return
	}
	// The WebSocket connected, so this device is activated: clear the pending
	// code so the O button opens a session again instead of replaying it.
	a.markActivated()

	if withGreeting {
		// Trigger live runtime-authorized Xiaozhi spoken wake acknowledgement via protocol listen/detect.
		// Zero redistributed TTS/vendor audio; speaks in the user's configured Xiaozhi voice.
		a.wakeAckPending.Store(true)
		fmt.Printf("[GREET] Mengirim wake detect ke Xiaozhi (%q) untuk respons sapaan suara live\n", wakeDetectText())
		if err := a.sendWSJSON(map[string]any{
			"type":  "listen",
			"state": "detect",
			"text":  wakeDetectText(),
		}); err != nil {
			a.wakeAckPending.Store(false)
			fmt.Printf("[GREET] Gagal kirim listen/detect: %v -> langsung mulai mendengar\n", err)
			a.beginListening(reason, nil)
			return
		}
		timeout := a.wakeAckTimeout
		if timeout <= 0 {
			timeout = 2500 * time.Millisecond
		}
		if a.wakeAckCh != nil {
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case <-a.wakeAckCh:
				// Server started live spoken wake TTS; wsReadLoop transitions to beginListening on tts:stop.
				return
			case <-timer.C:
			}
		}
		// Fallback if custom/silent Xiaozhi server sends no TTS for detect: never strand StateGreeting!
		if a.wakeAckPending.Swap(false) && a.State() == StateGreeting {
			fmt.Printf("[GREET] Server tidak mengirim TTS wake dalam %v -> lanjut mendengar\n", timeout)
			a.player.PlayPip(740, 980, 55)
			time.Sleep(200 * time.Millisecond)
			a.beginListening(reason, nil)
		}
		return
	}

	a.beginListening(reason, nil)
}

func (a *ClovaApp) endSessionWithGoodbye(reason string) {
	st := a.State()
	if st == StateStandby || st == StateGoodbye || st == StateBluetooth || st == StateMediaPlaying || st == StateSpeaking {
		return
	}
	if !a.goodbyeLock.CompareAndSwap(false, true) {
		return
	}
	defer a.goodbyeLock.Store(false)

	// If media was interrupted solely for a quick voice question, skip long goodbye so music resumes crisply!
	if a.media.IsInterruptPaused() {
		fmt.Printf("[CONV] %s -> tutup sesi & lanjutkan media\n", reason)
		a.closeWS()
		a.returnToIdleState()
		return
	}
	fmt.Printf("[CONV] %s -> memutar sapaan penutup & kembali idle\n", reason)
	a.setState(StateGoodbye)
	if len(a.byeRaw) > 0 {
		_ = a.player.PlayRaw48kStereo(a.byeRaw)
	} else {
		a.player.PlayPip(660, 440, 80)
	}
	// CRITICAL GUARD: if server responded (TTS:start -> StateSpeaking) while goodbye played,
	// NEVER kill the active WebSocket mid-TTS!
	if cur := a.State(); cur != StateGoodbye {
		fmt.Printf("[CONV] Batalkan closeWS goodbye karena state aktif berubah ke %s\n", cur)
		return
	}
	a.closeWS()
	time.Sleep(250 * time.Millisecond)
	if a.State() == StateGoodbye {
		a.returnToIdleState()
	}
}

func (a *ClovaApp) ensureExitBluetoothForGenius() {
	if !a.btActive.Load() {
		return
	}
	fmt.Println("[BT] Media Genius diminta -> otomatis keluar mode Bluetooth ...")
	a.btActive.Store(false)
	a.btMuted.Store(false)
	_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "stop").Run()
	a.player.mixer.SetSuspended(false)
	if a.State() == StateBluetooth {
		a.setState(StateStandby)
	}
}

func (a *ClovaApp) setBluetoothMode(enable bool) {
	a.setBluetoothModeWithFeedback(enable, true)
}

func (a *ClovaApp) setBluetoothModeWithFeedback(enable bool, announce bool) {
	if !a.btBusy.CompareAndSwap(false, true) {
		fmt.Println("[BT] Transisi Bluetooth sedang berjalan, abaikan tekan ganda")
		return
	}
	defer a.btBusy.Store(false)

	if enable {
		if a.btActive.Load() {
			return
		}
		fmt.Println("[BT] Masuk mode Bluetooth Speaker (Clova ON+) ...")
		a.btMuted.Store(false)
		if a.media != nil {
			a.media.Stop(true) // stop Genius music cleanly before BT takes speaker
		}
		a.setState(StateBluetooth)
		a.player.AbortStream()
		a.closeWS()
		if announce {
			// Dewi: "Mode Bluetooth aktif. Ponsel dapat terhubung." (sebelum mixer dilepas ke BlueALSA)
			a.playBTClip(btVoiceActivePCM)
		}
		a.player.mixer.SetSuspended(true)
		out, err := exec.Command(btCtlPath(), "start").CombinedOutput()
		if err != nil {
			fmt.Printf("[BT] Gagal aktifkan Bluetooth: %v (%s)\n", err, strings.TrimSpace(string(out)))
			_ = exec.Command(btCtlPath(), "stop").Run()
			a.player.mixer.SetSuspended(false)
			a.player.PlayPip(440, 330, 90)
			a.setState(StateStandby)
			return
		}
		a.btActive.Store(true)
		go a.watchBTConnection(a.btWatchGen.Add(1))
		fmt.Println("[BT] Bluetooth Speaker aktif! Pair ke 'Clova ON+' (tahan tombol BT atau ucapkan 'Alexa, matikan bluetooth' untuk keluar)")
	} else {
		if !a.btActive.Load() && a.State() != StateBluetooth {
			return
		}
		fmt.Println("[BT] Keluar mode Bluetooth Speaker -> kembali ke Xiaozhi ...")
		a.btActive.Store(false)
		a.btWatchGen.Add(1) // invalidate any running connection watcher
		a.btMuted.Store(false)
		a.btNotifyMu.Lock()
		_ = exec.Command(btCtlPath(), "stop").Run()
		a.player.mixer.SetSuspended(false)
		if a.State() == StateBluetooth {
			if announce {
				// Dewi: "Kembali ke mode Xiaozhi."
				a.playBTClip(btVoiceExitPCM)
			}
			a.setState(StateStandby)
		}
		a.btNotifyMu.Unlock()
		fmt.Println("[BT] Kembali ke mode Xiaozhi STANDBY")
	}
}

func (a *ClovaApp) activatePhysicalPairing(reason string, announce bool) (string, time.Time) {
	if a.apiAuth == nil {
		return "", time.Time{}
	}
	pin, until := a.apiAuth.OpenPairingWindow(3 * time.Minute)
	fmt.Printf("[API-AUTH] Mode pairing fisik AKTIF (%s) selama 3 menit (expires=%d)\n", reason, until.Unix())
	setLED("blue")
	if announce {
		go func(code string) {
			if a.media != nil && a.media.IsActive() && !a.media.IsUserPaused() {
				a.media.InterruptPause()
				defer a.media.InterruptResume()
			}
			a.announcePairingPIN(code)
		}(pin)
	}
	return pin, until
}

func (a *ClovaApp) toggleBluetoothMode() {
	a.setBluetoothMode(!a.btActive.Load())
}

// ---------- Persistent pcm2opus Encoder ----------

func (a *ClovaApp) startPCM2Opus() error {
	cmd := exec.Command("/usr/bin/pcm2opus")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	a.pcmEncMu.Lock()
	a.pcmEncIn = in
	a.pcmEncMu.Unlock()

	go func() {
		var hdr [2]byte
		for {
			if _, err := io.ReadFull(out, hdr[:]); err != nil {
				return
			}
			ln := binary.LittleEndian.Uint16(hdr[:])
			if ln == 0 || ln > 4096 {
				continue
			}
			frame := make([]byte, ln)
			if _, err := io.ReadFull(out, frame); err != nil {
				return
			}
			if a.State() == StateListening {
				_ = a.sendWSBinary(frame)
			}
		}
	}()
	return nil
}

func (a *ClovaApp) writePCMToOpus(pcm []byte) {
	a.pcmEncMu.Lock()
	in := a.pcmEncIn
	a.pcmEncMu.Unlock()
	if in != nil {
		_, _ = in.Write(pcm)
	}
}

// ---------- Button Listener (/dev/input/event0) ----------

func (a *ClovaApp) startButtonListener() {
	go func() {
		f, err := os.Open("/dev/input/event0")
		if err != nil {
			fmt.Printf("[BTN] Gagal buka /dev/input/event0: %v\n", err)
			return
		}
		defer f.Close()
		fmt.Println("[BTN] Listener tombol fisik aktif (/dev/input/event0)")
		// aarch64 struct input_event = 24 bytes (tv_sec 8, tv_usec 8, type 2, code 2, value 4)
		ev := make([]byte, 24)
		var btHoldMu sync.Mutex
		var btPressed bool
		var btHoldGen uint64
		var lastOtherKeyTime time.Time
		var mutePress mutegesture.Press
		muteTap := newMuteTapDetector(muteDoubleTapWindow)
		muteOnRelease := os.Getenv("CLOVA_WIFI_PROVISIONING") == "1"
		inputLost := false

		var talkClickMu sync.Mutex
		var talkClicks int
		var talkClickGen uint64
		var talkPressed bool
		var talkHoldGen uint64
		var talkHoldFired bool

		handleTalkSingle := func() {
			st := a.State()
			if st == StateBluetooth || st == StateStandby || st == StateMediaPlaying {
				fmt.Printf("[BTN] Tombol 'o' (single-click saat %s) -> Mulai sesi percakapan\n", st)
				go a.startSession(false, "button_o_single")
			} else if st == StateSpeaking {
				fmt.Println("[BTN] Tombol 'o' (single-click) -> Interupsi TTS & mulai mendengar")
				_ = a.sendWSJSON(map[string]any{"type": "abort", "reason": "wake_word_detected"})
				a.player.AbortStream()
				time.Sleep(150 * time.Millisecond)
				a.beginListening("button_interrupt", nil)
			} else if st == StateFollowUp {
				fmt.Println("[BTN] Tombol 'o' (single-click) -> Lanjut mendengar")
				a.touchValidActivity()
				a.beginListening("button_followup", nil)
			} else if st == StateListening {
				// Guard against accidental quick tap right after entering listening
				if time.Since(time.Unix(0, a.stateSinceNs.Load())) >= 800*time.Millisecond {
					fmt.Println("[BTN] Tombol 'o' (single-click) -> Stop mendengar")
					_ = a.sendWSJSON(map[string]any{"type": "listen", "state": "stop"})
					a.setState(StateProcessing)
				}
			}
		}

		// K10-style Double-Click 'O': permanently stop media, abort active TTS, and enter LISTENING!
		handleTalkDouble := func() {
			fmt.Println("[BTN] Tombol 'o' (DOUBLE-CLICK) -> Hentikan media permanen, batalkan TTS, masuk LISTENING!")
			a.stopGeniusMedia(true) // permanent stop (NEVER auto-resumes!)
			if a.btActive.Load() {
				_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "pause-audio").Run()
				a.player.mixer.SetSuspended(false)
			}
			a.player.AbortStream()
			st := a.State()
			if st == StateSpeaking || st == StateProcessing || st == StateFollowUp || st == StateListening {
				_ = a.sendWSJSON(map[string]any{"type": "abort", "reason": "wake_word_detected"})
				time.Sleep(150 * time.Millisecond)
				a.beginListening("double_click_o", nil)
				return
			}
			go a.startSession(false, "double_click_o")
		}

		for {
			if _, err := io.ReadFull(f, ev); err != nil {
				mutePress.Reset()
				muteTap.Reset()
				time.Sleep(200 * time.Millisecond)
				continue
			}
			evType := binary.LittleEndian.Uint16(ev[16:18])
			code := binary.LittleEndian.Uint16(ev[18:20])
			val := int32(binary.LittleEndian.Uint32(ev[20:24]))
			if evType == 0 && code == 3 { // SYN_DROPPED
				mutePress.Reset()
				muteTap.Reset()
				inputLost = true
			}
			if inputLost {
				if evType == 0 && code == 0 { // SYN_REPORT
					inputLost = false
				}
				continue
			}
			if evType != 1 { // EV_KEY only
				continue
			}
			if muteOnRelease && code == keyMute {
				switch val {
				case 1:
					mutePress.Down(time.Now())
					btHoldMu.Lock()
					lastOtherKeyTime = time.Now()
					btPressed = false
					btHoldGen++
					btHoldMu.Unlock()
					continue
				case 0:
					if !mutePress.Up(time.Now()) {
						continue
					}
					val = 1 // Handle a short press through the existing mute branch.
				default:
					continue
				}
			} else if val == 1 {
				mutePress.Reset()
				muteTap.Reset()
			}
			// Handle Bluetooth button (keycode=111) with 500ms hold debounce so resistor-ladder
			// ADC voltage transitions from +/-/mute NEVER falsely disconnect Bluetooth!
			if code == keyBluetooth {
				btHoldMu.Lock()
				if val == 1 {
					if time.Since(lastOtherKeyTime) < 600*time.Millisecond {
						fmt.Println("[BTN] Abaikan bounce ADC keycode=111 sesaat setelah tombol lain")
						btHoldMu.Unlock()
						continue
					}
					btPressed = true
					btHoldGen++
					myGen := btHoldGen
					btHoldMu.Unlock()
					go func(gen uint64) {
						time.Sleep(500 * time.Millisecond)
						btHoldMu.Lock()
						stillHeld := btPressed && btHoldGen == gen
						if stillHeld {
							btPressed = false
							btHoldGen++
						}
						btHoldMu.Unlock()
						if stillHeld {
							fmt.Println("[BTN] Tombol Bluetooth ditahan (>=500ms) -> toggle mode Bluetooth")
							a.toggleBluetoothMode()
						}
					}(myGen)
				} else if val == 0 {
					btPressed = false
					btHoldGen++
					btHoldMu.Unlock()
				} else {
					btHoldMu.Unlock()
				}
				continue
			}
			// Handle Talk ('O') 2-second hold for Stage 7 physical Android pairing activation (+ Genius Chime)
			if code == keyTalk {
				if val == 1 {
					talkClickMu.Lock()
					talkPressed = true
					talkHoldFired = false
					talkHoldGen++
					myHoldGen := talkHoldGen
					talkClickMu.Unlock()
					go func(hgen uint64) {
						time.Sleep(2 * time.Second)
						talkClickMu.Lock()
						fireHold := talkPressed && talkHoldGen == hgen
						if fireHold {
							talkHoldFired = true
							talkClicks = 0
							talkClickGen++
						}
						talkClickMu.Unlock()
						if fireHold {
							fmt.Println("[BTN] Tombol 'o' ditahan >=2s -> Aktivasi pairing fisik + Genius Voice Fola PIN")
							a.activatePhysicalPairing("button_o_hold_2s", true)
						}
					}(myHoldGen)
					continue
				} else if val == 0 {
					talkClickMu.Lock()
					wasHold := talkHoldFired
					talkPressed = false
					talkHoldGen++
					talkHoldFired = false
					talkClickMu.Unlock()
					if wasHold {
						continue
					}
					val = 1
				} else {
					continue
				}
			}
			if val != 1 { // Press only for other buttons
				continue
			}
			// Any other physical key press cancels pending BT hold & sets 600ms bounce guard
			btHoldMu.Lock()
			lastOtherKeyTime = time.Now()
			btPressed = false
			btHoldGen++
			btHoldMu.Unlock()

			switch code {
			case keyTalk:
				talkClickMu.Lock()
				talkClicks++
				talkClickGen++
				clicks := talkClicks
				gen := talkClickGen
				if clicks >= 2 {
					talkClicks = 0
					talkClickMu.Unlock()
					go handleTalkDouble()
				} else {
					talkClickMu.Unlock()
					go func(myGen uint64) {
						time.Sleep(350 * time.Millisecond)
						talkClickMu.Lock()
						fire := (talkClickGen == myGen && talkClicks == 1)
						if fire {
							talkClicks = 0
						}
						talkClickMu.Unlock()
						if fire {
							handleTalkSingle()
						}
					}(gen)
				}
			case keyVolUp:
				v := a.adjustMasterVolume(10)
				fmt.Printf("[BTN] Volume+ -> %d%%\n", v)
				if !a.btActive.Load() && !a.media.IsActive() && (a.State() == StateStandby || a.State() == StateFollowUp) {
					go a.player.PlayPip(880, 0, 45)
				}
			case keyVolDown:
				v := a.adjustMasterVolume(-10)
				fmt.Printf("[BTN] Volume- -> %d%%\n", v)
				if !a.btActive.Load() && !a.media.IsActive() && (a.State() == StateStandby || a.State() == StateFollowUp) {
					go a.player.PlayPip(580, 0, 45)
				}
			case keyMute:
				muteTap.Tap(
					a.hasActiveMediaForMuteDoubleTap(),
					func() { a.handleMuteSingle(muteOnRelease) },
					func() { a.handleMuteDouble() },
				)
			default:
				fmt.Printf("[BTN] Keycode=%d\n", code)
			}
		}
	}()
}

// ---------- Mic + DC Blocker + Wake Word + VAD Loop ----------

func (a *ClovaApp) runMicLoop() error {
	if err := a.startPCM2Opus(); err != nil {
		return fmt.Errorf("pcm2opus: %w", err)
	}

	// Start microWakeWord subprocess (selected model: alexa / jarvis, automatic fallback to alexa.tflite)
	// Override KWS_GAIN=1.5 because our DCBlocker already applies clean 2.5x gain
	startKWS := func(spec kwsLaunchSpec) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
		var cmd *exec.Cmd
		if _, err := os.Stat("/opt/mww/lib/ld-linux-aarch64.so.1"); err == nil {
			cmd = exec.Command(
				"/opt/mww/lib/ld-linux-aarch64.so.1",
				"--library-path", "/opt/mww/lib",
				"/opt/mww/bin/kws_stdin",
				spec.ModelPath,
				"/opt/mww/lib/libtensorflowlite_c.so",
			)
		} else {
			cmd = exec.Command("/usr/bin/kws_stdin")
		}
		cmd.Env = append(os.Environ(),
			"KWS_NAME="+strings.ToUpper(spec.Name),
			fmt.Sprintf("KWS_CUTOFF=%.3f", spec.Cutoff),
			fmt.Sprintf("KWS_WINDOW=%d", spec.Window),
			"KWS_GAIN=1.5",
			"KWS_THREADS=1",
			"KWS_COOLDOWN_MS=1500",
			"KWS_PAUSE_RESET_MS=400",
			"KWS_DEBUG=1",
		)
		if spec.Name != "alexa" {
			// With no PCM input, kws_stdin exits after initializing the model.
			probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			probe := exec.CommandContext(probeCtx, cmd.Path, cmd.Args[1:]...)
			probe.Env = cmd.Env
			err := probe.Run()
			cancel()
			if err != nil {
				return nil, nil, nil, fmt.Errorf("inisialisasi model: %w", err)
			}
		}
		if lf, lerr := os.OpenFile("/tmp/kws-mww.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); lerr == nil {
			cmd.Stderr = lf
		}
		inP, err := cmd.StdinPipe()
		if err != nil {
			return nil, nil, nil, err
		}
		outP, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, nil, nil, err
		}
		return cmd, inP, outP, nil
	}

	activeSpec := a.kwsSpec
	if activeSpec.FellBack {
		fmt.Printf("[KWS] Model kustom tidak ditemukan -> fallback otomatis ke Alexa (%s)\n", activeSpec.ModelPath)
	}
	kwsCmd, kwsIn, kwsOut, err := startKWS(activeSpec)
	if err != nil && activeSpec.Name != "alexa" {
		fmt.Printf("[KWS] Gagal start model '%s' (%v) -> fallback otomatis ke Alexa\n", activeSpec.Name, err)
		activeSpec = kwsLaunchSpec{Name: "alexa", ModelPath: filepath.Join(mwwModelDir, "alexa.tflite"), Cutoff: 0.90, Window: 5, FellBack: true}
		kwsCmd, kwsIn, kwsOut, err = startKWS(activeSpec)
	}
	if err != nil {
		fmt.Printf("[KWS] Gagal start kws_stdin (%v), fallback ke tombol 'o'\n", err)
		kwsIn = nil
	} else {
		fmt.Printf("[KWS] Wake word lokal aktif (%s / microWakeWord, model=%s, cutoff=%.2f, win=%d)\n",
			strings.ToUpper(activeSpec.Name), activeSpec.ModelPath, activeSpec.Cutoff, activeSpec.Window)
		go func() {
			sc := bufio.NewScanner(kwsOut)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(line, "WAKE:") {
					w := strings.TrimPrefix(line, "WAKE:")
					select {
					case a.wakeCh <- w:
					default:
					}
				}
			}
		}()
	}

	arecCmd := exec.Command("/usr/bin/arecord", "-q", "-D", "plughw:0,2", "-t", "raw", "-f", "S16_LE", "-r", "16000", "-c", "1", "-")
	arecOut, err := arecCmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("arecord pipe: %w", err)
	}
	if err := arecCmd.Start(); err != nil {
		return fmt.Errorf("arecord start: %w", err)
	}
	defer func() {
		if arecCmd.Process != nil {
			_ = arecCmd.Process.Kill()
			_ = arecCmd.Wait()
		}
		if kwsCmd != nil && kwsCmd.Process != nil {
			_ = kwsCmd.Process.Kill()
			_ = kwsCmd.Wait()
		}
	}()
	fmt.Printf("[MIC] Mikrofon aktif (plughw:0,2 -> DC-blocker 2.5x -> pcm2opus + %s)\n",
		strings.ToUpper(activeSpec.Name))

	blocker := &DCBlocker{gain: a.micGain}
	rawFrame := make([]byte, frameBytes)
	cleanFrame := make([]byte, frameBytes)
	preRoll := make([][]byte, 0, preRollMaxFrames)
	fromFollowUp := false

	var frameCount int64
	noiseFloor := 70.0
	voiceFloor := 55.0
	voiceFrames := 0
	listenFrames := 0
	listenSpeechFrames := 0
	listenSilentFrames := 0
	hasSpokenInTurn := false

	wakeWaitFrames := a.wakeWaitMs / 60
	silenceStopFrames := a.silenceMs / 60
	maxUttFrames := a.maxUtteranceMs / 60

	for {
		if _, err := io.ReadFull(arecOut, rawFrame); err != nil {
			return fmt.Errorf("arecord ReadFull: %w", err)
		}
		fm := blocker.Process(rawFrame, cleanFrame)
		frameCount++

		// Ignore first 1.5s (25 frames) after startup so PDM hardware DC transient settles completely
		if frameCount <= 25 {
			continue
		}

		// Handle wake word trigger in Standby, MediaPlaying (wake-word ONLY, zero STT!), and Bluetooth mode
		st := a.State()
		if st != StateListening {
			fromFollowUp = false
		}
		if st != StateFollowUp {
			preRoll = preRoll[:0]
		}
		mediaEntryReady := (st != StateMediaPlaying) || time.Since(time.Unix(0, a.stateSinceNs.Load())) >= 1500*time.Millisecond
		if (st == StateStandby || st == StateMediaPlaying || st == StateBluetooth) && mediaEntryReady && !a.micMuted.Load() && !a.player.RecentlyPlayed(400*time.Millisecond) {
			select {
			case <-a.btnOCh:
				// While the device is still unactivated, O re-speaks the code
				// instead of opening a session, so a missed boot announcement
				// is recoverable without rebooting.
				if a.shouldReplayActivationCode() {
					go a.announceActivationCode(a.pendingActivationCode)
					continue
				}
				go a.startSession(false, "manual_button")
				continue
			case w := <-a.wakeCh:
				fmt.Printf("[KWS] Wake word terdeteksi saat %s: %s\n", st, w)
				go a.startSession(true, "wake="+w)
				continue
			default:
			}
		} else {
			// Drain stale triggers while not in wake-word-listening states
			select {
			case <-a.wakeCh:
			default:
			}
			select {
			case <-a.btnOCh:
			default:
			}
		}

		if a.micMuted.Load() || a.player.RecentlyPlayed(vadRecentlyPlayedMs*time.Millisecond) {
			voiceFrames = 0
			preRoll = preRoll[:0]
			continue
		}

		// Speech vs environmental-noise (rain/fan/AC) DSP classification (see vad.go).
		vd := classifyVADFrame(fm, voiceFloor)
		isVoicedSpeech := vd.isVoicedSpeech

		allowGlobalUpward := !vd.isVoicedSpeech || vd.isBroadbandNoise

		switch st {
		case StateStandby, StateMediaPlaying, StateBluetooth:
			// Update adaptive noise floors when truly idle (NEVER during media/BT playback!)
			if st == StateStandby && !a.media.IsActive() {
				updateAmbientFloors(&noiseFloor, &voiceFloor, fm, allowGlobalUpward)
			}
			// Feed microWakeWord ONLY (NO STT/VAD active in Standby, MediaPlaying, or Bluetooth!)
			if kwsIn != nil {
				if st == StateMediaPlaying && a.media.IsAudible() {
					// Gently attenuate (0.60x) during loud media playback to prevent KWS feature clipping & false wakes
					kwsFrame := make([]byte, frameBytes)
					copy(kwsFrame, cleanFrame)
					scalePCM16InPlace(kwsFrame, 0.60)
					_, _ = kwsIn.Write(kwsFrame)
				} else {
					_, _ = kwsIn.Write(cleanFrame)
				}
			}
			voiceFrames = 0
			listenFrames = 0
			hasSpokenInTurn = false

		case StateFollowUp:
			// Maintain 600ms pre-roll ring buffer
			cp := make([]byte, frameBytes)
			copy(cp, cleanFrame)
			if len(preRoll) >= preRollMaxFrames {
				preRoll = append(preRoll[1:], cp)
			} else {
				preRoll = append(preRoll, cp)
			}

			// Independent idle timer based on LAST VALID ACTIVITY (never reset by empty/noise turns!)
			idleLimit := a.currentIdleLimitSec()
			idleElapsed := a.idleSinceValidActivity()
			if idleElapsed >= time.Duration(idleLimit)*time.Second {
				preRoll = preRoll[:0]
				voiceFrames = 0
				go a.endSessionWithGoodbye(fmt.Sprintf("Idle %ds tercapai tanpa ucapan valid", idleLimit))
				continue
			}

			// FOLLOWUP-only tuned VAD (minRMS=80, 1.7x noise floor, VoiceRatio>=0.38, 3 frames=180ms)
			// with 300ms post-entry echo guard and rain/fan adaptive floor tracking.
			sinceEnterMs := time.Since(time.Unix(0, a.stateSinceNs.Load())).Milliseconds()
			if triggered, fvd := stepFollowUpVAD(&voiceFrames, &noiseFloor, &voiceFloor, fm, sinceEnterMs); triggered {
				fmt.Printf("[VAD] FollowUp suara manusia (vRMS=%.0f vFloor=%.0f snr=%.1fx ratio=%.2f hi=%.2f zcr=%.2f)\n",
					fm.VoiceRMS, voiceFloor, fvd.voiceSNR, fm.VoiceRatio, fm.HighRatio, fm.ZCR)
				listenFrames = 0
				listenSpeechFrames = followUpVADRequiredFrames
				listenSilentFrames = 0
				hasSpokenInTurn = true
				pr := make([][]byte, len(preRoll))
				copy(pr, preRoll)
				preRoll = preRoll[:0]
				a.beginListening("followUp", pr)
				fromFollowUp = a.State() == StateListening
			}

		case StateListening:
			a.writePCMToOpus(cleanFrame)
			listenFrames++

			// For wake/button only, ignore first 180ms (3 frames) of LISTENING for VAD speech trigger so residual
			// button release clicks or room echo never falsely end the utterance!
			if listeningSpeech(vd, fromFollowUp, listenFrames) {
				if isVoicedSpeech || hasSpokenInTurn {
					listenSpeechFrames++
					listenSilentFrames = 0
					if listenSpeechFrames >= 3 {
						hasSpokenInTurn = true
					}
				}
			} else {
				if hasSpokenInTurn {
					listenSilentFrames++
				} else {
					// Track ambient rain floor even while waiting for user to start speaking
					updateAmbientFloors(&noiseFloor, &voiceFloor, fm, allowGlobalUpward)
				}
			}

			if hasSpokenInTurn {
				if listenSilentFrames >= silenceStopFrames || listenFrames >= maxUttFrames {
					fmt.Printf("[MIC] Selesai mendengar (silence after %.1fs, vRMS=%.0f, vFloor=%.0f, zcr=%.2f)\n",
						float64(listenFrames)*0.06, fm.VoiceRMS, voiceFloor, fm.ZCR)
					_ = a.sendWSJSON(map[string]any{"type": "listen", "state": "stop"})
					a.setState(StateProcessing)
					listenFrames = 0
					listenSpeechFrames = 0
					listenSilentFrames = 0
					hasSpokenInTurn = false
				}
			} else if listenFrames >= wakeWaitFrames {
				// User did not trigger local VAD within 8s after wake/"Iya?"
				// Send listen/stop and enter StateProcessing for a 3.5s grace window so soft speech
				// that Tenclass ASR still heard is NEVER cut off mid-TTS by endSessionWithGoodbye()!
				fmt.Printf("[MIC] Tidak ada ucapan lokal dalam %.1fs (vRMS=%.0f, vFloor=%.0f, zcr=%.2f) -> tunggu konfirmasi server 3.5s\n",
					float64(listenFrames)*0.06, fm.VoiceRMS, voiceFloor, fm.ZCR)
				_ = a.sendWSJSON(map[string]any{"type": "listen", "state": "stop"})
				listenFrames = 0
				listenSpeechFrames = 0
				listenSilentFrames = 0
				a.noSpeechGrace.Store(true)
				a.setState(StateProcessing)
			}

		case StateProcessing:
			elapsedProc := time.Since(time.Unix(0, a.stateSinceNs.Load()))
			idleLimit := a.currentIdleLimitSec()
			// Case 1: Entered from 8s no-speech timeout and server sent no STT/TTS within 3.5s -> close cleanly
			if a.noSpeechGrace.Load() && !a.sttInTurn.Load() && elapsedProc >= 3500*time.Millisecond {
				a.noSpeechGrace.Store(false)
				emp := a.consecutiveEmptyTurns.Add(1)
				if a.turnsInSess.Load() == 0 || a.idleSinceValidActivity() >= time.Duration(idleLimit)*time.Second || emp >= 2 {
					go a.endSessionWithGoodbye("Tidak ada ucapan setelah sapaan (grace 3.5s selesai)")
				} else {
					a.setState(StateFollowUp)
				}
				continue
			}
			// Case 2: Noise/rain triggered listen/stop, server returned ZERO STT within 5.5s -> DO NOT reset idle timer!
			if !a.sttInTurn.Load() && elapsedProc >= 5500*time.Millisecond {
				a.noSpeechGrace.Store(false)
				emp := a.consecutiveEmptyTurns.Add(1)
				idleSoFar := a.idleSinceValidActivity()
				fmt.Printf("[PROC] Tidak ada STT valid dalam 5.5s (empty=%d, idle=%.0fs/%ds)\n",
					emp, idleSoFar.Seconds(), idleLimit)
				if a.mediaStartedInSess.Swap(0) != 0 && a.media.IsActive() {
					a.enterMediaPlayingFromSession("timeout TTS setelah perintah media")
				} else if idleSoFar >= time.Duration(idleLimit)*time.Second || (emp >= 2 && idleSoFar >= 15*time.Second) {
					go a.endSessionWithGoodbye(fmt.Sprintf("Noise tanpa ucapan valid (empty=%d, idle=%.0fs)", emp, idleSoFar.Seconds()))
				} else {
					a.setState(StateFollowUp)
				}
				continue
			}
			// Case 3: Real STT received (e.g. long Genius/external MCP tool call) -> 40s progress-based watchdog
			// Resets automatically whenever any server progress event (stt/mcp/llm) arrives so slow MCP tools are NEVER cut off!
			procWatchdog := time.Duration(a.processingWatchdogSec) * time.Second
			if procWatchdog < 30*time.Second {
				procWatchdog = 40 * time.Second
			}
			if a.elapsedSinceServerProgress() > procWatchdog {
				a.noSpeechGrace.Store(false)
				if a.mediaStartedInSess.Swap(0) != 0 && a.media.IsActive() {
					a.enterMediaPlayingFromSession("timeout TTS setelah perintah media")
				} else {
					fmt.Printf("[PROC] Timeout tunggu respons server/MCP (%ds tanpa progres) -> kembali FOLLOWUP\n", int(procWatchdog.Seconds()))
					a.setState(StateFollowUp)
				}
			}

		default:
			// Greeting / Speaking / Goodbye: ignore mic
			voiceFrames = 0
			listenFrames = 0
			hasSpokenInTurn = false
		}
	}
}

func envIntDef(name string, def int) int {
	if s := os.Getenv(name); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			return v
		}
	}
	return def
}

func envFloatDef(name string, def float64) float64 {
	if s := os.Getenv(name); s != "" {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
			return v
		}
	}
	return def
}

func main() {
	iface := flag.String("iface", "wlan0", "Wi-Fi interface")
	flag.Parse()

	fmt.Println("========================================")
	fmt.Printf("  Clova Xiaozhi Edition v%s (Tenclass)\n", clovaVersion())
	fmt.Println("  On-Demand WS | Instant Greet | 30s | Goodbye")
	fmt.Println("========================================")

	cfg := loadClovaConfig()
	setLED("yellow")
	syncClockHTTP(cfg.OTAURL)
	startClockSyncBackground(context.Background())

	devID := readDeviceID(*iface)
	cliID := readClientID()
	serial := "CLOVA-" + strings.ToUpper(strings.ReplaceAll(devID, ":", ""))
	fmt.Printf("[ID] Device-Id=%s Client-Id=%s Serial=%s\n", devID, cliID, serial)

	var ota *OTAResponse
	var err error
	for attempt := 1; attempt <= 5; attempt++ {
		fmt.Printf("[OTA] Menghubungi %s (percobaan %d) ...\n", redactURL(cfg.OTAURL), attempt)
		ota, err = checkOTA(cfg.OTAURL, devID, cliID)
		if err == nil {
			break
		}
		fmt.Printf("[OTA] Gagal: %s — coba lagi dalam 3s\n", scrubSecrets(err.Error(), cfg.OTAURL, redactURL(cfg.OTAURL), ""))
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		fmt.Printf("[OTA] Fatal: %s\n", scrubSecrets(err.Error(), cfg.OTAURL, redactURL(cfg.OTAURL), ""))
		os.Exit(1)
	}
	if cfg.WSURL != "" {
		ota.WebSocket.URL = cfg.WSURL
	}
	if ota.Activation.Code != "" {
		fmt.Printf("[OTA] Perangkat belum teraktivasi! Buka https://xiaozhi.me -> Add Device -> Kode: %s\n", ota.Activation.Code)
		actInfo, _ := json.MarshalIndent(map[string]string{
			"code":      ota.Activation.Code,
			"message":   ota.Activation.Message,
			"device_id": devID,
			"client_id": cliID,
		}, "", "  ")
		_ = os.WriteFile("/tmp/xiaozhi-activation.json", actInfo, 0644)
	} else {
		fmt.Println("[OTA] Perangkat sudah teraktivasi!")
		_ = os.Remove("/tmp/xiaozhi-activation.json")
	}
	fmt.Printf("[OTA] WebSocket URL: %s token=(%s) mqtt_ep=%s mqtt_client=%s (mode on-demand, nol idle drop)\n",
		redactURL(ota.WebSocket.URL), tokenDigest(ota.WebSocket.Token), ota.MQTT.Endpoint, ota.MQTT.ClientID)

	greetRaw, _ := os.ReadFile("/opt/xiaozhi/sounds/greet.raw")
	if len(greetRaw) == 0 {
		greetRaw = chimeWakeAckPCM()
	}
	byeRaw, _ := os.ReadFile("/opt/xiaozhi/sounds/goodbye.raw")
	if len(byeRaw) == 0 {
		byeRaw = chimeGoodbyePCM()
	}
	fmt.Printf("[AUDIO] Genius Chimes loaded: greet=%d bytes, goodbye=%d bytes\n", len(greetRaw), len(byeRaw))

	kwsSpec := resolveWakeWordSpec(cfg)
	app := &ClovaApp{
		iface:                 *iface,
		otaURL:                cfg.OTAURL,
		deviceID:              devID,
		clientID:              cliID,
		wsURL:                 ota.WebSocket.URL,
		wsToken:               ota.WebSocket.Token,
		kwsSpec:               kwsSpec,
		player:                NewAudioPlayer(),
		thinkingChime: func() *thinkingChimeController {
			en, d := resolveThinkingChimeSettings(cfg)
			return newThinkingChimeController(en, d)
		}(),
		greetRaw:              greetRaw,
		byeRaw:                byeRaw,
		pendingActivationCode: ota.Activation.Code,
		idleStandbySec:        envIntDef("IDLE_STANDBY_TIMEOUT", defaultIdleStandbySec),
		processingWatchdogSec: envIntDef("PROC_WATCHDOG_SEC", 40),
		wakeWaitMs:            envIntDef("WAKE_WAIT_MS", 8000),
		silenceMs:             envIntDef("SILENCE_STOP_MS", 1200),
		maxUtteranceMs:        envIntDef("MAX_UTTERANCE_MS", 25000),
		micGain:               envFloatDef("MIC_GAIN", defaultMicGain),
		wakeCh:                make(chan string, 4),
		wakeAckCh:             make(chan struct{}, 1),
		btnOCh:                make(chan struct{}, 4),
		btVolCh:               make(chan int, 2),
	}
	app.yt = NewYouTubeRunner()
	app.webIntel = newWebIntelAdapter(cfg)
	app.library = NewMediaLibrary(resolveLibraryPath())
	app.apiAuth = NewLocalAPIAuth(resolveAPIAuthPath(), devID)
	if tlsCfg, terr := LoadOrCreateLocalAPITLS(resolveTLSDir(), devID); terr == nil {
		app.apiTLS = tlsCfg
	} else {
		fmt.Printf("[API-TLS] Gagal inisialisasi TLS lokal: %v\n", terr)
	}
	app.genius = NewGeniusPlaneClient(app, cfg)
	if os.Getenv("CLOVA_WIFI_PROVISIONING") == "1" {
		_, err := os.Stat(mutegesture.MutedFile)
		app.micMuted.Store(!os.IsNotExist(err))
	}
	app.media = NewMediaPlayer(app.player.mixer, func(state, url, title, kind, errMsg string) {
		app.genius.SendPlaybackEvent(state, url, title, kind, errMsg)
		if state == "completed" {
			gen := uint64(0)
			if app.library != nil {
				gen = app.library.playGen.Load()
			}
			go func(g uint64) {
				if app.onMediaCompleted(g) {
					return
				}
				waitDur := 500 * time.Millisecond
				if app.genius != nil && app.genius.connected.Load() {
					waitDur = 3500 * time.Millisecond
				}
				time.Sleep(waitDur)
				if app.State() == StateMediaPlaying && !app.media.IsActive() {
					app.setState(StateStandby)
				}
			}(gen)
			return
		}
		if state == "error" {
			waitDur := 500 * time.Millisecond
			if app.genius != nil && app.genius.connected.Load() {
				waitDur = 3500 * time.Millisecond
			}
			go func(d time.Duration) {
				time.Sleep(d)
				if app.State() == StateMediaPlaying && !app.media.IsActive() {
					app.setState(StateStandby)
				}
			}(waitDur)
		}
	})

	geniusCtx, geniusCancel := context.WithCancel(context.Background())
	app.genius.Start(geniusCtx)
	app.initV150Services(cfg, geniusCtx)

	app.player.playOriginalStartupChime()
	if app.pendingActivationCode != "" {
		fmt.Printf("[OTA] Menunggu aktivasi Xiaozhi (%s) -> Genius Chime + tersedia di Portal/Installer/Android\n", app.pendingActivationCode)
		app.announceActivationCode(app.pendingActivationCode)
	}
	app.setState(StateStandby)
	app.startBTVolumeWorker()
	app.startButtonListener()
	app.startLabControlServer(lanCtlListenAddr)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		geniusCancel()
		if app.apiAuth != nil && !shouldPreservePairPINOnStop(os.Getenv("CLOVA_WIFI_PROVISIONING"), "/tmp/clova-wifi/station-ready") {
			app.apiAuth.ClosePairingWindow()
		}
		app.media.Stop(false)
		if app.player != nil && app.player.mixer != nil && app.player.mixer.eq != nil {
			_ = app.player.mixer.eq.Flush()
		}
		if app.library != nil {
			_ = app.library.Flush()
		}
		if app.btActive.Load() || app.State() == StateBluetooth {
			_ = exec.Command("/opt/bt/bin/clova-bt-ctl", "stop").Run()
		}
		app.player.AbortStream()
		app.closeWS()
		app.player.mixer.SetSuspended(true)
		setLED("off")
		os.Exit(0)
	}()

	if err := app.runMicLoop(); err != nil {
		fmt.Printf("[FATAL] micLoop exited: %v\n", err)
		os.Exit(1)
	}
}

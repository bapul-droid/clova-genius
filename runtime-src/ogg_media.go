package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ---------- 2-Channel Software Audio Mixer (AI Voice + Genius Media + Smooth Ducking) ----------

const (
	pcmFrameBytes        = 4                   // stereo S16_LE (2 ch * 2 bytes)
	pcmBytesPerSec       = 48000 * pcmFrameBytes // 192000 bytes/sec (192 bytes/ms)
	mixerChunkFrames     = 960                 // 20ms @ 48kHz
	mixerChunkBytes      = mixerChunkFrames * pcmFrameBytes // 3840 bytes
	aiMaxBufBytes        = pcmBytesPerSec * 2  // 2s AI voice buffer
	mediaMaxBufBytes     = pcmBytesPerSec * 3  // 3s Genius media buffer

	// Native ALSA anti-underrun parameters (adapted from community PR #2 by DZAKYALR):
	// -F 20000 (20ms period), -R 40000 (40ms = 2 periods start threshold), -B 200000 (200ms = 10 periods buffer).
	aplayPeriodUs        = 20000
	aplayStartUs         = 40000
	aplayBufferUs        = 200000
	mixerPrefillLead     = 40 * time.Millisecond
	mixerLowWaterBytes   = mixerChunkBytes     // 20ms low-water mark before gap-fill
	mixerMaxGapFillBytes = 192 * 400           // cap consecutive silence gap-fill at 400ms
)

// audioSink abstracts the hardware aplay process for native AudioMixer testing.
type audioSink interface {
	Write(p []byte) (int, error)
	Close() error // graceful drain (close stdin + wait)
	Kill() error  // immediate hardware flush (SIGKILL + wait)
}

type aplayProcessSink struct {
	cmd *exec.Cmd
	in  io.WriteCloser
}

func aplayArgs() []string {
	return []string{
		"-q",
		"-B", fmt.Sprintf("%d", aplayBufferUs),
		"-F", fmt.Sprintf("%d", aplayPeriodUs),
		"-R", fmt.Sprintf("%d", aplayStartUs),
		"-D", "plughw:0,0",
		"-t", "raw",
		"-f", "S16_LE",
		"-r", "48000",
		"-c", "2",
		"-",
	}
}

func openAplaySink() (audioSink, error) {
	cmd := exec.Command("/usr/bin/aplay", aplayArgs()...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &aplayProcessSink{cmd: cmd, in: in}, nil
}

func (s *aplayProcessSink) Write(p []byte) (int, error) {
	return s.in.Write(p)
}

func (s *aplayProcessSink) Close() error {
	var err error
	if s.in != nil {
		err = s.in.Close()
	}
	if s.cmd != nil {
		if werr := s.cmd.Wait(); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}

func (s *aplayProcessSink) Kill() error {
	if s.in != nil {
		_ = s.in.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		return s.cmd.Wait()
	}
	return nil
}

type pcmQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	buf     []byte
	maxSize int
	closed  bool
}

func newPCMQueue(maxSize int) *pcmQueue {
	q := &pcmQueue{
		buf:     make([]byte, 0, maxSize),
		maxSize: maxSize,
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *pcmQueue) Write(ctx context.Context, data []byte) error {
	for len(data) > 0 {
		q.mu.Lock()
		for len(q.buf) >= q.maxSize && !q.closed {
			if ctx != nil && ctx.Err() != nil {
				q.mu.Unlock()
				return ctx.Err()
			}
			t := time.AfterFunc(40*time.Millisecond, func() {
				q.mu.Lock()
				q.cond.Broadcast()
				q.mu.Unlock()
			})
			q.cond.Wait()
			t.Stop()
		}
		if q.closed {
			q.mu.Unlock()
			return io.ErrClosedPipe
		}
		space := q.maxSize - len(q.buf)
		n := len(data)
		if n > space {
			n = space
		}
		q.buf = append(q.buf, data[:n]...)
		data = data[n:]
		q.cond.Broadcast()
		q.mu.Unlock()
	}
	return nil
}

func (q *pcmQueue) ReadUpTo(dst []byte) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.buf) == 0 {
		return 0
	}
	n := len(q.buf)
	if n > len(dst) {
		n = len(dst)
	}
	n &^= 3 // keep stereo S16_LE frame alignment
	if n == 0 {
		return 0
	}
	copy(dst[:n], q.buf[:n])
	q.buf = append(q.buf[:0], q.buf[n:]...)
	q.cond.Broadcast()
	return n
}

func (q *pcmQueue) DropUpTo(n int) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.buf) == 0 {
		return 0
	}
	if n > len(q.buf) {
		n = len(q.buf)
	}
	n &^= 3
	if n == 0 {
		return 0
	}
	q.buf = append(q.buf[:0], q.buf[n:]...)
	q.cond.Broadcast()
	return n
}

func (q *pcmQueue) Clear() {
	q.mu.Lock()
	q.buf = q.buf[:0]
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (q *pcmQueue) Len() int {
	q.mu.Lock()
	n := len(q.buf)
	q.mu.Unlock()
	return n
}

func (q *pcmQueue) WaitEmpty(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if q.Len() == 0 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
}

type AudioMixer struct {
	player     *AudioPlayer
	aiQ        *pcmQueue
	mediaQ     *pcmQueue
	eq         *SharedAudioEQ
	duckTarget atomic.Uint64 // float64 bits: 1.0 normal, 0.0 paused/muted
	mediaPause atomic.Bool   // true when userPaused OR interruptPaused OR preHold
	mediaLive  atomic.Bool   // true for live radio (?live=1) -> drop muted frames while paused
	suspended  atomic.Bool   // true during Bluetooth mode -> release plughw:0,0 completely

	aplayMu          sync.Mutex
	sinkFactory      func() (audioSink, error)
	aplaySink        audioSink
	sinkResetGen     atomic.Uint64
	lastAIEnd        atomic.Int64
	aiActive         atomic.Bool
	aiStreamOpen     atomic.Bool
	outBytes         atomic.Int64
	droppedLiveBytes atomic.Int64
	gapFillCount     atomic.Int64
	gapFillBytes     atomic.Int64
	prefillCount     atomic.Int64
	lastDuckBits     atomic.Uint64
	aplayActive      atomic.Bool

	// Tunable native anti-underrun thresholds (defaults set in newAudioMixerWithSink).
	startThresholdBytes int64
	bufferBytes         int64
	lowWaterBytes       int64
	maxGapFillBytes     int64
	prefillLead         time.Duration
	stopCh              chan struct{}
	stopOnce            sync.Once
}

func NewAudioMixer(p *AudioPlayer) *AudioMixer {
	return newAudioMixerWithSink(p, openAplaySink)
}

func newAudioMixerWithSink(p *AudioPlayer, factory func() (audioSink, error)) *AudioMixer {
	m := &AudioMixer{
		player:              p,
		aiQ:                 newPCMQueue(aiMaxBufBytes),
		mediaQ:              newPCMQueue(mediaMaxBufBytes),
		eq:                  NewSharedAudioEQWithPersist(sharedEQStatePath, resolveAudioStatePath()),
		sinkFactory:         factory,
		startThresholdBytes: int64(aplayStartUs) * pcmBytesPerSec / 1_000_000 / pcmFrameBytes * pcmFrameBytes,
		bufferBytes:         int64(aplayBufferUs) * pcmBytesPerSec / 1_000_000 / pcmFrameBytes * pcmFrameBytes,
		lowWaterBytes:       mixerLowWaterBytes,
		maxGapFillBytes:     mixerMaxGapFillBytes,
		prefillLead:         mixerPrefillLead,
		stopCh:              make(chan struct{}),
	}
	m.SetDuckTarget(1.0)
	m.lastDuckBits.Store(math.Float64bits(1.0))
	go m.pumpLoop()
	return m
}

func (m *AudioMixer) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.FlushHardware()
}

func (m *AudioMixer) SetAIStreamOpen(open bool) {
	m.aiStreamOpen.Store(open)
}

func (m *AudioMixer) SetDuckTarget(f float64) {
	if f < 0 {
		f = 0
	}
	if f > 1 {
		f = 1
	}
	m.duckTarget.Store(math.Float64bits(f))
}

func (m *AudioMixer) DuckTarget() float64 {
	return math.Float64frombits(m.duckTarget.Load())
}

func (m *AudioMixer) DuckCurrent() float64 {
	return math.Float64frombits(m.lastDuckBits.Load())
}

func (m *AudioMixer) SetSuspended(s bool) {
	m.suspended.Store(s)
	if s {
		m.aiStreamOpen.Store(false)
		m.aiQ.Clear()
		m.closeAplay()
	}
}

func (m *AudioMixer) AIRecentlyPlayed(window time.Duration) bool {
	if m.aiActive.Load() || m.aiQ.Len() > 0 {
		return true
	}
	last := m.lastAIEnd.Load()
	if last == 0 {
		return false
	}
	return time.Since(time.Unix(0, last)) < window
}

func (m *AudioMixer) ensureAplay() (audioSink, error) {
	m.aplayMu.Lock()
	defer m.aplayMu.Unlock()
	if m.aplaySink != nil {
		return m.aplaySink, nil
	}
	factory := m.sinkFactory
	if factory == nil {
		factory = openAplaySink
	}
	sink, err := factory()
	if err != nil {
		return nil, err
	}
	m.aplaySink = sink
	m.aplayActive.Store(true)
	m.sinkResetGen.Add(1)
	return sink, nil
}

// DrainAIGraceful waits until aiQ empties AND physical ALSA playback of AI audio finishes completely.
func (m *AudioMixer) DrainAIGraceful(timeout time.Duration) {
	m.aiStreamOpen.Store(false)
	m.aiQ.WaitEmpty(timeout)
	// Let pumpLoop finish writing the final 20ms chunk into aplay before closing stdin for snd_pcm_drain
	time.Sleep(40 * time.Millisecond)
	if m.mediaPause.Load() || m.mediaQ.Len() == 0 {
		m.closeAplay()
	} else {
		// Media stays active on shared aplay: allow ALSA ring buffer tail of AI voice to clear
		time.Sleep(180 * time.Millisecond)
	}
}

// FlushHardware immediately kills aplay to drop any audio sitting in ALSA's kernel ring buffer.
func (m *AudioMixer) FlushHardware() {
	m.aiStreamOpen.Store(false)
	m.aplayMu.Lock()
	sink := m.aplaySink
	m.aplaySink = nil
	m.aplayActive.Store(false)
	m.sinkResetGen.Add(1)
	m.aplayMu.Unlock()
	if sink != nil {
		_ = sink.Kill()
	}
}

func (m *AudioMixer) closeAplay() {
	m.aplayMu.Lock()
	sink := m.aplaySink
	m.aplaySink = nil
	m.aplayActive.Store(false)
	m.sinkResetGen.Add(1)
	m.aplayMu.Unlock()
	if sink != nil {
		_ = sink.Close()
	}
}

func (m *AudioMixer) pumpLoop() {
	aiBuf := make([]byte, mixerChunkBytes)
	medBuf := make([]byte, mixerChunkBytes)
	outBuf := make([]byte, mixerChunkBytes)
	zeroChunk := make([]byte, mixerChunkBytes) // 20ms frame-aligned digital silence
	duckCur := 1.0
	idleTicks := 0
	var (
		nextTick            time.Time
		sessionBytesWritten int64
		playStart           time.Time
		consecutiveGapFill  int64
		lastResetGen        = m.sinkResetGen.Load()
	)
	resetSession := func() {
		sessionBytesWritten = 0
		playStart = time.Time{}
		consecutiveGapFill = 0
		nextTick = time.Time{}
	}

	for {
		select {
		case <-m.stopCh:
			return
		default:
		}

		if gen := m.sinkResetGen.Load(); gen != lastResetGen {
			lastResetGen = gen
			resetSession()
		}

		if m.suspended.Load() {
			m.closeAplay()
			resetSession()
			time.Sleep(30 * time.Millisecond)
			continue
		}

		// Smooth duck ramp per 20ms chunk (~120ms fade down, ~280ms fade up)
		target := m.DuckTarget()
		if duckCur > target {
			duckCur -= 0.16
			if duckCur < target {
				duckCur = target
			}
		} else if duckCur < target {
			duckCur += 0.08
			if duckCur > target {
				duckCur = target
			}
		}

		m.lastDuckBits.Store(math.Float64bits(duckCur))
		aiN := m.aiQ.ReadUpTo(aiBuf)
		medN := 0
		if !m.mediaPause.Load() && duckCur > 0.005 {
			medN = m.mediaQ.ReadUpTo(medBuf)
			if medN > 0 && m.eq != nil {
				m.eq.ProcessMediaStereoS16LE(medBuf[:medN])
			}
		} else if m.mediaLive.Load() {
			// Live radio: drop muted frames while paused/ducked so resume stays at live edge
			if dropped := m.mediaQ.DropUpTo(mixerChunkBytes); dropped > 0 {
				m.droppedLiveBytes.Add(int64(dropped))
			}
		}

		if aiN > 0 {
			m.aiActive.Store(true)
		} else if m.aiActive.Load() {
			m.aiActive.Store(false)
			m.lastAIEnd.Store(time.Now().UnixNano())
		}

		outN := aiN
		if medN > outN {
			outN = medN
		}
		if outN == 0 {
			// Native bounded silence gap-fill: ONLY when an active AI TTS stream has already
			// started playing real audio (never prepend silence before real audio) and the
			// estimated ALSA buffer is near underrun. Capped by maxGapFillBytes so dead
			// streams still release plughw:0,0 cleanly.
			if m.aplayActive.Load() && sessionBytesWritten > 0 && m.aiStreamOpen.Load() && consecutiveGapFill < m.maxGapFillBytes {
				now := time.Now()
				estBuf := sessionBytesWritten
				if !playStart.IsZero() {
					estBuf = sessionBytesWritten - int64(now.Sub(playStart).Seconds()*float64(pcmBytesPerSec))
				}
				if estBuf <= m.lowWaterBytes {
					if estBuf < 0 {
						// Re-anchor estimate if hardware actually ran dry
						playStart = time.Time{}
						sessionBytesWritten = 0
					}
					sink, err := m.ensureAplay()
					if err == nil {
						if _, werr := sink.Write(zeroChunk); werr == nil {
							sessionBytesWritten += int64(len(zeroChunk))
							consecutiveGapFill += int64(len(zeroChunk))
							m.gapFillCount.Add(1)
							m.gapFillBytes.Add(int64(len(zeroChunk)))
							m.outBytes.Add(int64(len(zeroChunk)))
							if playStart.IsZero() && sessionBytesWritten >= m.startThresholdBytes {
								playStart = time.Now()
							}
							idleTicks = 0
							chunkDur := time.Duration(len(zeroChunk)) * time.Millisecond / 192
							if nextTick.IsZero() || now.Sub(nextTick) > 100*time.Millisecond {
								nextTick = now.Add(chunkDur)
							} else {
								nextTick = nextTick.Add(chunkDur)
							}
							if wait := time.Until(nextTick); wait > 2*time.Millisecond {
								time.Sleep(wait)
							}
							continue
						}
						m.closeAplay()
						resetSession()
					}
				}
			}
			idleTicks++
			if idleTicks >= 20 { // 400ms idle -> release plughw:0,0 cleanly
				m.closeAplay()
				resetSession()
				idleTicks = 20
			}
			nextTick = time.Time{}
			time.Sleep(20 * time.Millisecond)
			continue
		}
		idleTicks = 0
		consecutiveGapFill = 0
		outN &^= (pcmFrameBytes - 1) // enforce strict S16_LE stereo frame alignment
		if outN == 0 {
			continue
		}

		masterGain := m.player.gainFactor()
		assistScale := 1.0
		if m.eq != nil {
			assistScale = m.eq.AssistantGainLinear()
		}
		aiGain := masterGain * assistScale
		medGain := masterGain * duckCur

		var aiSumSq float64
		var aiSamples int
		const inv32768 = 1.0 / 32768.0
		for i := 0; i < outN; i += 2 {
			var acc float64
			if i+1 < aiN {
				s := int16(binary.LittleEndian.Uint16(aiBuf[i : i+2]))
				if m.eq != nil {
					as := float64(s) * assistScale * inv32768
					aiSumSq += as * as
					aiSamples++
				}
				acc += float64(s) * aiGain
			}
			if i+1 < medN {
				s := int16(binary.LittleEndian.Uint16(medBuf[i : i+2]))
				acc += float64(s) * medGain
			}
			// Protective soft-ceiling on combined AI+Media mix to prevent clipping during ducking
			if acc > 28000 || acc < -28000 {
				norm, _ := softLimit(acc / 32768.0)
				acc = norm * 32767.0
			}
			v := math.Round(acc)
			if v > 32767 {
				v = 32767
			} else if v < -32768 {
				v = -32768
			}
			binary.LittleEndian.PutUint16(outBuf[i:i+2], uint16(int16(v)))
		}
		if aiSamples > 0 && m.eq != nil {
			m.eq.RecordAIRMS(math.Sqrt(aiSumSq / float64(aiSamples)))
		}

		sink, err := m.ensureAplay()
		if err != nil {
			resetSession()
			time.Sleep(50 * time.Millisecond)
			continue
		}
		// Sync reset generation right after ensureAplay so our own open does not wipe sessionBytesWritten
		lastResetGen = m.sinkResetGen.Load()
		t0 := time.Now()
		if _, err := sink.Write(outBuf[:outN]); err != nil {
			m.closeAplay()
			resetSession()
			continue
		}
		now := time.Now()
		m.outBytes.Add(int64(outN))
		sessionBytesWritten += int64(outN)
		if playStart.IsZero() && sessionBytesWritten >= m.startThresholdBytes {
			playStart = now
			m.prefillCount.Add(1)
		} else if !playStart.IsZero() && now.Sub(t0) > 15*time.Millisecond && m.bufferBytes > 0 {
			// Slow write indicates ALSA ring buffer backpressure: re-anchor playback clock
			playStart = now.Add(-time.Duration(float64(sessionBytesWritten-m.bufferBytes) / float64(pcmBytesPerSec) * float64(time.Second)))
		}

		// Real-time pacer with bounded prefill lead (40ms): feeds the initial 40ms start threshold
		// immediately without over-filling the 64KB Linux pipe (prevents premature WaitEmpty & echo!).
		chunkDur := time.Duration(outN) * time.Millisecond / 192
		if nextTick.IsZero() || now.Sub(nextTick) > 100*time.Millisecond {
			lead := m.prefillLead
			if lead > 60*time.Millisecond {
				lead = 60 * time.Millisecond
			}
			nextTick = now.Add(chunkDur - lead)
		} else {
			nextTick = nextTick.Add(chunkDur)
		}
		if wait := time.Until(nextTick); wait > 2*time.Millisecond {
			time.Sleep(wait)
		}
	}
}

// ---------- Genius Media Player (Ogg/Opus HTTP(S) -> opus2pcm -> AudioMixer) ----------

type MediaPlayOpts struct {
	URL       string
	Title     string
	Kind      string
	Engine    string
	PreHold   bool
	VideoID   string
	ExpireTS  int64
	RefreshFn func(ctx context.Context) (newURL string, newExpireTS int64, err error)
}

type MediaStatus struct {
	State           string `json:"state"` // playing, ducked, paused, stopped
	PlaybackMode    string `json:"playback_mode,omitempty"` // normal, ducked_speaking, ducked_voice_turn, pre_hold, user_paused, stopped
	UserPaused      bool   `json:"user_paused"`
	InterruptPaused bool   `json:"interrupt_paused"`
	SpeakingDuck    bool   `json:"speaking_duck"`
	PreHold         bool   `json:"pre_hold"`
	WillAutoResume  bool   `json:"will_auto_resume"`
	DuckPercent     int    `json:"duck_percent"`
	Title           string `json:"title,omitempty"`
	Kind            string `json:"kind,omitempty"`
	URL             string `json:"url,omitempty"`
	VideoID         string `json:"video_id,omitempty"`
	ExpireTS        int64  `json:"expire_ts,omitempty"`
	Engine          string `json:"engine,omitempty"`
	ICYTitle        string `json:"icy_title,omitempty"`
	NowPlaying      string `json:"now_playing,omitempty"`
	NetBytes        int64  `json:"net_bytes"`
	PCMBytes        int64  `json:"pcm_bytes"`
	Reconnects      int64  `json:"reconnects"`
	URLRefreshes    int64  `json:"url_refreshes"`
	CompletedCount  int64  `json:"completed_count"`
	LastEndReason   string `json:"last_end_reason,omitempty"`
	DecoderPID      int    `json:"decoder_pid"`
	FirstAudioMs    int64  `json:"first_audio_ms"`
	LastErr         string `json:"last_err,omitempty"`
}

type MediaPlayer struct {
	mixer       *AudioMixer
	onEvent     func(state, url, title, kind, errMsg string)
	httpClient  *http.Client
	readTimeout time.Duration

	mu              sync.Mutex
	cancel          context.CancelFunc
	doneCh          chan struct{}
	playing         bool
	userPaused      bool // explicit user pause (NEVER auto-resumes)
	interruptPaused bool // temporary pause for voice barge-in (auto-resumes)
	speakingDuck    bool // temporarily allow 12% ducked radio while AI speaks
	preHold         bool // held silently while AI finishes "Oke, memutar..." TTS
	title           string
	kind            string
	url             string
	videoID         string
	expireTS        int64

	engineVal      atomic.Value
	icyTitleVal    atomic.Value
	lastErrVal     atomic.Value
	lastEndReason  atomic.Value
	netBytes       atomic.Int64
	pcmBytes       atomic.Int64
	reconnects     atomic.Int64
	urlRefreshes   atomic.Int64
	completedCount atomic.Int64
	decPID         atomic.Int32
	firstAudioMs   atomic.Int64
	startAtNs      atomic.Int64
}

func NewMediaPlayer(mixer *AudioMixer, onEvent func(state, url, title, kind, errMsg string)) *MediaPlayer {
	mp := &MediaPlayer{
		mixer:       mixer,
		onEvent:     onEvent,
		httpClient:  newNativeHTTPClient(),
		readTimeout: nativeReadTimeout,
	}
	mp.firstAudioMs.Store(-1)
	return mp
}

func (mp *MediaPlayer) setEngine(e string)    { mp.engineVal.Store(e) }
func (mp *MediaPlayer) setICYTitle(t string)  { mp.icyTitleVal.Store(t) }
func (mp *MediaPlayer) setLastErr(err string) { mp.lastErrVal.Store(err) }

func (mp *MediaPlayer) syncMixerPauseLocked() {
	paused := mp.userPaused || mp.preHold || (mp.interruptPaused && !mp.speakingDuck)
	mp.mixer.mediaPause.Store(paused)
}

// SetDuckSpeaking enables or disables soft ducked media (12%) while the AI is
// actively speaking during a voice interrupt. It never overrides userPaused,
// preHold, or stopped states.
func (mp *MediaPlayer) SetDuckSpeaking(active bool) {
	mp.mu.Lock()
	wasSpeakingDuck := mp.speakingDuck
	mp.speakingDuck = active
	if !mp.playing || mp.userPaused || !mp.interruptPaused || mp.preHold {
		mp.speakingDuck = false
		mp.syncMixerPauseLocked()
		mp.mu.Unlock()
		return
	}
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()
	if wasSpeakingDuck && !active && mp.mixer.mediaLive.Load() {
		mp.mixer.mediaQ.Clear()
	}
}

func (mp *MediaPlayer) IsActive() bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return mp.playing
}

func (mp *MediaPlayer) IsAudible() bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return mp.playing && !mp.userPaused && !mp.interruptPaused && !mp.preHold
}

func (mp *MediaPlayer) IsUserPaused() bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return mp.playing && mp.userPaused
}

func (mp *MediaPlayer) IsInterruptPaused() bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return mp.playing && mp.interruptPaused && !mp.userPaused
}

func (mp *MediaPlayer) Status() MediaStatus {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	st := "stopped"
	mode := "stopped"
	duckPct := 0
	willAutoResume := false
	if mp.playing {
		if mp.userPaused {
			st = "paused"
			mode = "user_paused"
			duckPct = 0
			willAutoResume = false
		} else if mp.preHold {
			st = "ducked"
			mode = "pre_hold"
			duckPct = 0
			willAutoResume = true
		} else if mp.interruptPaused {
			st = "ducked"
			willAutoResume = true
			if mp.speakingDuck {
				mode = "ducked_speaking"
				duckPct = 12
				if mp.mixer != nil {
					duckPct = int(math.Round(mp.mixer.DuckTarget() * 100.0))
				}
			} else {
				mode = "ducked_voice_turn"
				duckPct = 0
			}
		} else {
			st = "playing"
			mode = "normal"
			duckPct = 100
			if mp.mixer != nil {
				duckPct = int(math.Round(mp.mixer.DuckTarget() * 100.0))
			}
		}
	}
	eng, _ := mp.engineVal.Load().(string)
	icyT, _ := mp.icyTitleVal.Load().(string)
	lerr, _ := mp.lastErrVal.Load().(string)
	endR, _ := mp.lastEndReason.Load().(string)
	nowPlaying := icyT
	if nowPlaying == "" {
		nowPlaying = mp.title
	}
	return MediaStatus{
		State:           st,
		PlaybackMode:    mode,
		UserPaused:      mp.userPaused,
		InterruptPaused: mp.interruptPaused,
		SpeakingDuck:    mp.speakingDuck,
		PreHold:         mp.preHold,
		WillAutoResume:  willAutoResume,
		DuckPercent:     duckPct,
		Title:           mp.title,
		Kind:            mp.kind,
		URL:             mp.url,
		VideoID:         mp.videoID,
		ExpireTS:        mp.expireTS,
		Engine:          eng,
		ICYTitle:        icyT,
		NowPlaying:      nowPlaying,
		NetBytes:        mp.netBytes.Load(),
		PCMBytes:        mp.pcmBytes.Load(),
		Reconnects:      mp.reconnects.Load(),
		URLRefreshes:    mp.urlRefreshes.Load(),
		CompletedCount:  mp.completedCount.Load(),
		LastEndReason:   endR,
		DecoderPID:      int(mp.decPID.Load()),
		FirstAudioMs:    mp.firstAudioMs.Load(),
		LastErr:         lerr,
	}
}

func (mp *MediaPlayer) PlayURL(url, title, kind string, preHold bool) error {
	return mp.PlayURLWithEngine(url, title, kind, "auto", preHold)
}

func (mp *MediaPlayer) PlayURLWithEngine(url, title, kind, forceEngine string, preHold bool) error {
	return mp.PlayWithOpts(MediaPlayOpts{
		URL:     url,
		Title:   title,
		Kind:    kind,
		Engine:  forceEngine,
		PreHold: preHold,
	})
}

func (mp *MediaPlayer) PlayWithOpts(opts MediaPlayOpts) error {
	mp.Stop(false)

	if opts.Engine == "" {
		opts.Engine = "auto"
	}
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	isLive := (opts.Kind == "radio" || opts.Kind == "quran_radio") || strings.Contains(opts.URL, "live=1") || strings.HasSuffix(strings.ToLower(opts.URL), ".m3u8")

	mp.netBytes.Store(0)
	mp.pcmBytes.Store(0)
	mp.reconnects.Store(0)
	mp.urlRefreshes.Store(0)
	mp.firstAudioMs.Store(-1)
	mp.startAtNs.Store(time.Now().UnixNano())
	mp.setEngine("")
	mp.setICYTitle("")
	mp.setLastErr("")
	mp.lastEndReason.Store("")

	mp.mu.Lock()
	mp.cancel = cancel
	mp.doneCh = doneCh
	mp.playing = true
	mp.userPaused = false
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = opts.PreHold
	mp.title = opts.Title
	mp.kind = opts.Kind
	mp.url = opts.URL
	mp.videoID = opts.VideoID
	mp.expireTS = opts.ExpireTS
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()

	mp.mixer.mediaLive.Store(isLive)
	mp.mixer.mediaQ.Clear()
	if mp.mixer.eq != nil {
		mp.mixer.eq.ResetLoudness()
	}

	go mp.streamWorker(ctx, doneCh, opts, isLive)
	return nil
}

// ReleasePreHold unmutes media that was held while AI finished confirmation TTS.
func (mp *MediaPlayer) ReleasePreHold() {
	mp.mu.Lock()
	if mp.playing && mp.preHold {
		mp.preHold = false
		mp.syncMixerPauseLocked()
		fmt.Println("[MEDIA] Pre-hold dilepas -> audio media aktif 100%")
	}
	mp.mu.Unlock()
}

// InterruptPause temporarily pauses active media before opening mic for voice barge-in.
// Waits briefly so ALSA buffer drains completely to silence before recording starts.
func (mp *MediaPlayer) InterruptPause() bool {
	mp.mu.Lock()
	if !mp.playing || mp.userPaused {
		mp.mu.Unlock()
		return false
	}
	mp.interruptPaused = true
	mp.speakingDuck = false
	mp.preHold = false
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()

	if mp.mixer.mediaLive.Load() {
		mp.mixer.mediaQ.Clear()
	}
	mp.mixer.FlushHardware()
	fmt.Println("[MEDIA] Dijeda sementara untuk percakapan suara (barge-in)")
	time.Sleep(120 * time.Millisecond) // clean acoustic settle after hardware flush
	return true
}

// InterruptResume resumes media ONLY if it was temporarily paused by a voice interrupt.
func (mp *MediaPlayer) InterruptResume() bool {
	mp.mu.Lock()
	if !mp.playing || !mp.interruptPaused || mp.userPaused {
		mp.mu.Unlock()
		return false
	}
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = false
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()
	fmt.Println("[MEDIA] Melanjutkan media otomatis setelah percakapan selesai")
	return true
}

// Pause is an explicit user pause; media will NOT auto-resume after conversation ends.
func (mp *MediaPlayer) Pause() bool {
	mp.mu.Lock()
	if !mp.playing {
		mp.mu.Unlock()
		return false
	}
	mp.userPaused = true
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = false
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()
	fmt.Println("[MEDIA] Playback dijeda eksplisit oleh pengguna (userPaused)")
	return true
}

// Resume clears explicit user pause; if preHold is true, stays silent until AI confirmation finishes.
func (mp *MediaPlayer) Resume(preHold bool) bool {
	mp.mu.Lock()
	if !mp.playing {
		mp.mu.Unlock()
		return false
	}
	mp.userPaused = false
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = preHold
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()
	fmt.Printf("[MEDIA] Playback dilanjutkan oleh pengguna (preHold=%v)\n", preHold)
	return true
}

func (mp *MediaPlayer) Stop(emitEvent bool) {
	mp.mu.Lock()
	cancel := mp.cancel
	done := mp.doneCh
	wasPlaying := mp.playing
	url := mp.url
	title := mp.title
	kind := mp.kind
	mp.cancel = nil
	mp.doneCh = nil
	mp.playing = false
	mp.userPaused = false
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = false
	mp.title = ""
	mp.kind = ""
	mp.url = ""
	mp.videoID = ""
	mp.expireTS = 0
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()

	mp.mixer.mediaLive.Store(false)
	if cancel != nil {
		cancel()
	}
	mp.mixer.mediaQ.Clear()
	if mp.mixer.eq != nil {
		mp.mixer.eq.ResetLoudness()
	}
	mp.mixer.FlushHardware()
	if done != nil {
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
	if emitEvent && wasPlaying && mp.onEvent != nil {
		mp.onEvent("stopped", url, title, kind, "")
	}
}

func (mp *MediaPlayer) emit(state, url, title, kind, errMsg string) {
	if mp.onEvent != nil {
		mp.onEvent(state, url, title, kind, errMsg)
	}
}

func (mp *MediaPlayer) streamWorker(ctx context.Context, doneCh chan struct{}, opts MediaPlayOpts, isLive bool) {
	defer close(doneCh)
	curURL := opts.URL
	curExpire := opts.ExpireTS
	title := opts.Title
	kind := opts.Kind
	forceEngine := opts.Engine

	fmt.Printf("[MEDIA] Mulai stream (%s, engine=%s, vid=%s): %s\n", kind, forceEngine, opts.VideoID, title)
	mp.emit("starting", curURL, title, kind, "")

	backoff := 1500 * time.Millisecond
	const maxBackoff = 20 * time.Second
	maxAttempts := 3
	if isLive {
		maxAttempts = 0 // keep live radio alive with capped backoff until user stops
	}

	refreshes := 0
	tryRefreshURL := func(reason string) bool {
		if opts.RefreshFn == nil || refreshes >= ytMaxRefreshesPerPlay {
			return false
		}
		refreshes++
		mp.urlRefreshes.Add(1)
		fmt.Printf("[MEDIA][YT] Refresh URL on-demand #%d (reason=%s, vid=%s)...\n", refreshes, reason, opts.VideoID)
		newURL, newExp, rerr := opts.RefreshFn(ctx)
		if rerr != nil {
			mp.setLastErr("refresh gagal: " + rerr.Error())
			fmt.Printf("[MEDIA][YT] Refresh URL gagal: %v\n", rerr)
			return false
		}
		curURL = newURL
		curExpire = newExp
		mp.mu.Lock()
		mp.url = curURL
		mp.expireTS = curExpire
		mp.mu.Unlock()
		fmt.Printf("[MEDIA][YT] Refresh URL OK (new_expire=%d)\n", curExpire)
		return true
	}

	var lastErr error
	sentPlaying := false
	for attempt := 1; maxAttempts == 0 || attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		// Pre-connect expiry guard for YouTube URLs (refresh if expired or <60s left)
		if curExpire > 0 && time.Now().Unix() >= curExpire-60 {
			if !tryRefreshURL("url_expired") {
				lastErr = fmt.Errorf("URL kedaluwarsa (expire=%d) dan gagal refresh", curExpire)
				mp.setLastErr(lastErr.Error())
				break
			}
		}

		tryStart := time.Now()
		err := mp.playStreamOnce(ctx, curURL, forceEngine, isLive, func() {
			if !sentPlaying {
				sentPlaying = true
				mp.emit("playing", curURL, title, kind, "")
			}
		})
		if ctx.Err() != nil {
			return
		}
		if err == nil && !isLive {
			mp.mixer.mediaQ.WaitEmpty(5 * time.Second)
			if ctx.Err() != nil {
				return
			}
			mp.completedCount.Add(1)
			mp.lastEndReason.Store("completed")
			mp.mu.Lock()
			mp.playing = false
			mp.userPaused = false
			mp.interruptPaused = false
			mp.speakingDuck = false
			mp.preHold = false
			mp.syncMixerPauseLocked()
			mp.mu.Unlock()
			fmt.Printf("[MEDIA] Selesai alami (completed EOF): %s (net=%dB pcm=%dB)\n", title, mp.netBytes.Load(), mp.pcmBytes.Load())
			mp.emit("completed", curURL, title, kind, "")
			return
		}
		if time.Since(tryStart) >= 30*time.Second {
			backoff = 1500 * time.Millisecond
		}
		lastErr = err
		mp.reconnects.Add(1)
		if err != nil {
			mp.setLastErr(err.Error())
		}
		fmt.Printf("[MEDIA] Stream terputus (percobaan %d, dur=%s): %v -> retry %s\n",
			attempt, time.Since(tryStart).Round(100*time.Millisecond), err, backoff)
		if maxAttempts > 0 && attempt >= maxAttempts {
			break
		}
		// Auto-refresh URL on HTTP 403/410 or non-live mid-stream failure when RefreshFn exists
		if err != nil && opts.RefreshFn != nil {
			es := err.Error()
			if strings.Contains(es, "HTTP 403") || strings.Contains(es, "HTTP 410") || !isLive {
				_ = tryRefreshURL(es)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}

	mp.lastEndReason.Store("error")
	mp.mu.Lock()
	mp.playing = false
	mp.userPaused = false
	mp.interruptPaused = false
	mp.speakingDuck = false
	mp.preHold = false
	mp.syncMixerPauseLocked()
	mp.mu.Unlock()
	errText := ""
	if lastErr != nil {
		errText = lastErr.Error()
	}
	mp.emit("error", curURL, title, kind, errText)
}

func (mp *MediaPlayer) playOggFromResponse(ctx context.Context, reqCancel context.CancelFunc, resp *http.Response, timeout time.Duration, onFirstAudio func()) error {
	rt := newReadTimeoutReader(resp.Body, timeout, reqCancel)
	defer rt.Stop()

	opusCmd := exec.CommandContext(ctx, "/usr/bin/opus2pcm")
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
	mp.decPID.Store(int32(opusCmd.Process.Pid))
	defer mp.decPID.Store(0)

	decDone := make(chan struct{})
	go func() {
		defer close(decDone)
		buf := make([]byte, 7680) // 40ms chunks
		first := true
		for {
			n, rerr := opusOut.Read(buf)
			if n > 0 {
				mp.pcmBytes.Add(int64(n))
				if first {
					first = false
					if mp.firstAudioMs.Load() < 0 {
						if st := mp.startAtNs.Load(); st > 0 {
							mp.firstAudioMs.Store((time.Now().UnixNano() - st) / 1e6)
						}
					}
					if onFirstAudio != nil {
						onFirstAudio()
					}
				}
				if werr := mp.mixer.mediaQ.Write(ctx, buf[:n]); werr != nil {
					break
				}
			}
			if rerr != nil {
				break
			}
		}
	}()

	parseErr := demuxOggOpus(ctx, rt, opusIn, mp)
	_ = opusIn.Close()
	<-decDone
	_ = opusCmd.Wait()
	return parseErr
}

// demuxOggOpus parses a standard RFC 3533 Ogg stream containing Opus packets
// and writes length-prefixed Opus frames ([2-byte LE len][payload]) to dst.
func demuxOggOpus(ctx context.Context, src io.Reader, dst io.Writer, mp *MediaPlayer) error {
	br := bufio.NewReaderSize(src, 16384)
	var pkt bytes.Buffer
	var hdr [27]byte
	var lenHdr [2]byte
	segTable := make([]byte, 255)
	pageBuf := make([]byte, 0, 65536)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Sync to "OggS" page capture pattern
		if _, err := io.ReadFull(br, hdr[:4]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		for !(hdr[0] == 'O' && hdr[1] == 'g' && hdr[2] == 'g' && hdr[3] == 'S') {
			b, err := br.ReadByte()
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
			hdr[0], hdr[1], hdr[2], hdr[3] = hdr[1], hdr[2], hdr[3], b
		}
		if _, err := io.ReadFull(br, hdr[4:27]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		numSegs := int(hdr[26])
		if numSegs > 0 {
			if _, err := io.ReadFull(br, segTable[:numSegs]); err != nil {
				return err
			}
		}
		bodyLen := 0
		for i := 0; i < numSegs; i++ {
			bodyLen += int(segTable[i])
		}
		if cap(pageBuf) < bodyLen {
			pageBuf = make([]byte, bodyLen)
		} else {
			pageBuf = pageBuf[:bodyLen]
		}
		if bodyLen > 0 {
			if _, err := io.ReadFull(br, pageBuf); err != nil {
				if err == io.EOF || err == io.ErrUnexpectedEOF {
					return nil
				}
				return err
			}
		}

		// If page does not continue a packet, reset any partial packet buffer
		if (hdr[5] & 0x01) == 0 {
			pkt.Reset()
		}

		off := 0
		for i := 0; i < numSegs; i++ {
			sl := int(segTable[i])
			if sl > 0 {
				pkt.Write(pageBuf[off : off+sl])
				off += sl
			}
			if sl < 255 {
				// Complete Opus packet
				data := pkt.Bytes()
				if len(data) > 0 && !bytes.HasPrefix(data, []byte("OpusHead")) && !bytes.HasPrefix(data, []byte("OpusTags")) {
					if len(data) <= 4096 {
						// Only pause demuxing during explicit user pause; during short preHold/interrupt,
						// let opus2pcm pre-buffer up to 3s into mediaQ so HTTP stays alive & start is instant!
						for !mp.mixer.mediaLive.Load() && mp.IsUserPaused() {
							if ctx.Err() != nil {
								return ctx.Err()
							}
							time.Sleep(40 * time.Millisecond)
						}
						binary.LittleEndian.PutUint16(lenHdr[:], uint16(len(data)))
						if _, err := dst.Write(lenHdr[:]); err != nil {
							return err
						}
						if _, err := dst.Write(data); err != nil {
							return err
						}
					}
				}
				pkt.Reset()
			}
		}
	}
}

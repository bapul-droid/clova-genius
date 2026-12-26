package main

import (
	"bytes"
	"encoding/binary"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockAudioSink struct {
	mu           sync.Mutex
	buf          bytes.Buffer
	writeTimes   []time.Time
	writeLens    []int
	writeDelay   time.Duration
	closed       atomic.Bool
	killed       atomic.Bool
	onWrite      func(n int)
}

func (s *mockAudioSink) Write(p []byte) (int, error) {
	if s.writeDelay > 0 {
		time.Sleep(s.writeDelay)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() || s.killed.Load() {
		return 0, bytes.ErrTooLarge
	}
	n, err := s.buf.Write(p)
	s.writeTimes = append(s.writeTimes, time.Now())
	s.writeLens = append(s.writeLens, n)
	if s.onWrite != nil {
		s.onWrite(n)
	}
	return n, err
}

func (s *mockAudioSink) Close() error {
	s.closed.Store(true)
	return nil
}

func (s *mockAudioSink) Kill() error {
	s.killed.Store(true)
	return nil
}

func (s *mockAudioSink) Snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]byte, s.buf.Len())
	copy(out, s.buf.Bytes())
	return out
}

func makeNonZeroPCM(nBytes int, seed byte) []byte {
	out := make([]byte, nBytes)
	for i := 0; i < nBytes; i += 2 {
		v := int16(1000 + ((int(seed)*31 + i) % 12000))
		binary.LittleEndian.PutUint16(out[i:i+2], uint16(v))
	}
	return out
}

func newTestMixer(t *testing.T, writeDelay time.Duration) (*AudioMixer, *AudioPlayer, func() *mockAudioSink) {
	t.Helper()
	p := &AudioPlayer{volume: 100}
	var mu sync.Mutex
	var lastSink *mockAudioSink
	factory := func() (audioSink, error) {
		s := &mockAudioSink{writeDelay: writeDelay}
		mu.Lock()
		lastSink = s
		mu.Unlock()
		return s, nil
	}
	m := newAudioMixerWithSink(p, factory)
	m.eq = nil // isolate pure mixer behavior without EQ gain scaling
	p.mixer = m
	t.Cleanup(func() {
		m.Stop()
	})
	return m, p, func() *mockAudioSink {
		mu.Lock()
		defer mu.Unlock()
		return lastSink
	}
}

func TestAudioMixerAplayArgsNativeAntiUnderrun(t *testing.T) {
	args := strings.Join(aplayArgs(), " ")
	for _, want := range []string{"-q", "-B 200000", "-F 20000", "-R 40000", "-D plughw:0,0", "-t raw", "-f S16_LE", "-r 48000", "-c 2"} {
		if !strings.Contains(args, want) {
			t.Fatalf("aplayArgs missing %q: %s", want, args)
		}
	}
	if strings.Contains(args, "-R 1 ") {
		t.Fatalf("aplayArgs must not retain -R 1: %s", args)
	}
}

func TestAudioMixerNoLeadingSilenceBeforeRealAudio(t *testing.T) {
	m, _, getSink := newTestMixer(t, 0)
	m.SetAIStreamOpen(true)
	// Wait 120ms while stream is open but NO real audio has arrived yet
	time.Sleep(120 * time.Millisecond)
	if s := getSink(); s != nil && len(s.Snapshot()) > 0 {
		t.Fatalf("expected 0 bytes before first real audio, got %d", len(s.Snapshot()))
	}
	if m.gapFillCount.Load() != 0 {
		t.Fatalf("gapFillCount must be 0 before real audio starts, got %d", m.gapFillCount.Load())
	}

	// Now send 60ms of non-zero real audio
	real := makeNonZeroPCM(mixerChunkBytes*3, 7)
	if err := m.aiQ.Write(nil, real); err != nil {
		t.Fatalf("aiQ.Write: %v", err)
	}
	m.aiQ.WaitEmpty(time.Second)
	time.Sleep(60 * time.Millisecond)

	s := getSink()
	if s == nil {
		t.Fatalf("expected sink to open once real audio arrived")
	}
	got := s.Snapshot()
	if len(got) < len(real) {
		t.Fatalf("expected at least %d bytes, got %d", len(real), len(got))
	}
	// First 4 bytes MUST be non-zero (no silence prepended ahead of real audio)
	if bytes.Equal(got[:4], []byte{0, 0, 0, 0}) {
		t.Fatalf("leading silence detected before first real audio frame")
	}
}

func TestAudioMixerJitterGapFillBoundedAndFrameAligned(t *testing.T) {
	m, _, getSink := newTestMixer(t, 0)
	m.SetAIStreamOpen(true)

	// Send 80ms of real audio to exceed 40ms start threshold
	part1 := makeNonZeroPCM(mixerChunkBytes*4, 3)
	if err := m.aiQ.Write(nil, part1); err != nil {
		t.Fatalf("write part1: %v", err)
	}
	m.aiQ.WaitEmpty(time.Second)

	// Induce 180ms network jitter stall while AI stream is still open
	time.Sleep(180 * time.Millisecond)

	// Send 60ms more real audio
	part2 := makeNonZeroPCM(mixerChunkBytes*3, 9)
	if err := m.aiQ.Write(nil, part2); err != nil {
		t.Fatalf("write part2: %v", err)
	}
	m.aiQ.WaitEmpty(time.Second)
	m.SetAIStreamOpen(false)
	m.DrainAIGraceful(time.Second)

	s := getSink()
	if s == nil {
		t.Fatalf("sink was never opened")
	}
	got := s.Snapshot()
	if len(got)%pcmFrameBytes != 0 {
		t.Fatalf("output not 4-byte frame aligned: len=%d", len(got))
	}
	if m.gapFillCount.Load() == 0 {
		t.Fatalf("expected native gap-fill during 180ms jitter stall, got 0")
	}
	if m.gapFillBytes.Load()%pcmFrameBytes != 0 {
		t.Fatalf("gapFillBytes not frame aligned: %d", m.gapFillBytes.Load())
	}
	// Verify silence cap is respected (<= maxGapFillBytes)
	if m.gapFillBytes.Load() > m.maxGapFillBytes {
		t.Fatalf("gapFillBytes exceeded cap: %d > %d", m.gapFillBytes.Load(), m.maxGapFillBytes)
	}
	// Verify all real audio bytes survived intact and in order (strip 4-byte zero frames)
	var stripped []byte
	for i := 0; i < len(got); i += 4 {
		if got[i] == 0 && got[i+1] == 0 && got[i+2] == 0 && got[i+3] == 0 {
			continue
		}
		stripped = append(stripped, got[i:i+4]...)
	}
	wantReal := append(append([]byte(nil), part1...), part2...)
	if !bytes.Equal(stripped, wantReal) {
		t.Fatalf("real audio corrupted or reordered: got %dB want %dB", len(stripped), len(wantReal))
	}
}

func TestAudioMixerOddWriteFrameAlignment(t *testing.T) {
	m, _, getSink := newTestMixer(t, 0)
	m.SetAIStreamOpen(true)

	// Write 1001 bytes (misaligned), stall 80ms, then complete the remaining 3 bytes + 1 full chunk
	odd := makeNonZeroPCM(1004, 5)
	if err := m.aiQ.Write(nil, odd[:1001]); err != nil {
		t.Fatalf("write odd1: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := m.aiQ.Write(nil, odd[1001:]); err != nil {
		t.Fatalf("write odd2: %v", err)
	}
	if err := m.aiQ.Write(nil, makeNonZeroPCM(mixerChunkBytes*2, 11)); err != nil {
		t.Fatalf("write tail: %v", err)
	}
	m.aiQ.WaitEmpty(time.Second)
	m.SetAIStreamOpen(false)
	m.DrainAIGraceful(time.Second)

	s := getSink()
	if s == nil {
		t.Fatalf("sink not opened")
	}
	got := s.Snapshot()
	if len(got)%pcmFrameBytes != 0 {
		t.Fatalf("misaligned output len=%d", len(got))
	}
}

func TestAudioMixerGapFillCapReleasesDeviceWhenDead(t *testing.T) {
	m, _, getSink := newTestMixer(t, 0)
	m.maxGapFillBytes = mixerChunkBytes * 3 // 60ms cap for fast test
	m.SetAIStreamOpen(true)

	if err := m.aiQ.Write(nil, makeNonZeroPCM(mixerChunkBytes*3, 2)); err != nil {
		t.Fatalf("write: %v", err)
	}
	m.aiQ.WaitEmpty(time.Second)
	// Stall long enough to exceed 60ms gap-fill cap + 400ms idle release
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !m.aplayActive.Load() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.aplayActive.Load() {
		t.Fatalf("expected dead stream to stop gap-filling and release aplay cleanly")
	}
	if s := getSink(); s == nil || !s.closed.Load() {
		t.Fatalf("expected sink to be closed after idle timeout")
	}
	if m.gapFillBytes.Load() > m.maxGapFillBytes {
		t.Fatalf("gap fill exceeded cap: %d > %d", m.gapFillBytes.Load(), m.maxGapFillBytes)
	}
}

func TestAudioMixerBargeInFlushAndBluetoothSuspendResponsive(t *testing.T) {
	m, _, getSink := newTestMixer(t, 0)
	m.SetAIStreamOpen(true)
	if err := m.aiQ.Write(nil, makeNonZeroPCM(mixerChunkBytes*10, 4)); err != nil {
		t.Fatalf("write: %v", err)
	}
	// Wait until sink is opened
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && getSink() == nil {
		time.Sleep(5 * time.Millisecond)
	}
	s := getSink()
	if s == nil {
		t.Fatalf("sink did not open")
	}

	t0 := time.Now()
	m.aiQ.Clear()
	m.FlushHardware()
	flushDur := time.Since(t0)
	if !s.killed.Load() {
		t.Fatalf("FlushHardware must kill active sink immediately")
	}
	if flushDur > 100*time.Millisecond {
		t.Fatalf("FlushHardware too slow for barge-in: %v", flushDur)
	}
	if m.aiStreamOpen.Load() {
		t.Fatalf("FlushHardware must clear aiStreamOpen")
	}

	// Bluetooth suspend test
	m.SetSuspended(true)
	if m.aplayActive.Load() {
		t.Fatalf("SetSuspended(true) must release aplay")
	}
	m.SetSuspended(false)
}

func TestAudioMixerBackpressureReanchor(t *testing.T) {
	// Simulate 25ms slow write (ALSA ring buffer backpressure)
	m, _, getSink := newTestMixer(t, 25*time.Millisecond)
	m.SetAIStreamOpen(true)
	if err := m.aiQ.Write(nil, makeNonZeroPCM(mixerChunkBytes*4, 6)); err != nil {
		t.Fatalf("write: %v", err)
	}
	m.aiQ.WaitEmpty(2 * time.Second)
	m.SetAIStreamOpen(false)
	m.DrainAIGraceful(2 * time.Second)

	s := getSink()
	if s == nil || len(s.Snapshot()) < mixerChunkBytes*4 {
		t.Fatalf("backpressure write dropped audio")
	}
}

package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestThinkingChimeFiresOnlyAfterValidSpeechAndDelay(t *testing.T) {
	c := newThinkingChimeController(true, 500*time.Millisecond)
	defer c.Cancel()

	var played atomic.Int32
	c.delayNs.Store(int64(40 * time.Millisecond))
	c.Schedule(func() bool { return false }, func(pcm []byte) { played.Add(1) })
	time.Sleep(80 * time.Millisecond)
	if played.Load() != 0 {
		t.Fatalf("chime fired despite shouldPlay=false")
	}

	var gotLen atomic.Int32
	c.Schedule(func() bool { return true }, func(pcm []byte) {
		played.Add(1)
		gotLen.Store(int32(len(pcm)))
	})
	time.Sleep(80 * time.Millisecond)
	if played.Load() != 1 {
		t.Fatalf("expected chime to fire once, got %d", played.Load())
	}
	if gotLen.Load() == 0 || gotLen.Load()%pcmFrameBytes != 0 {
		t.Fatalf("chime PCM invalid length: %d", gotLen.Load())
	}
}

func TestThinkingChimeCancelsImmediatelyOnTTSStartOrAbort(t *testing.T) {
	c := newThinkingChimeController(true, 500*time.Millisecond)
	c.delayNs.Store(int64(80 * time.Millisecond))
	var played atomic.Int32
	c.Schedule(func() bool { return true }, func(pcm []byte) { played.Add(1) })
	time.Sleep(20 * time.Millisecond)
	c.Cancel()
	time.Sleep(120 * time.Millisecond)
	if played.Load() != 0 {
		t.Fatalf("cancelled chime must not play, got %d", played.Load())
	}
}

func TestThinkingChimeDisabledViaConfigAndEnv(t *testing.T) {
	f := false
	en, delay := resolveThinkingChimeSettings(&ClovaConfig{ThinkingChime: &f, ThinkingChimeDelayMs: 1400})
	if en {
		t.Fatalf("expected disabled when config ThinkingChime=false")
	}
	if delay != 1400*time.Millisecond {
		t.Fatalf("expected delay 1400ms, got %v", delay)
	}

	t.Setenv("THINKING_CHIME", "0")
	en2, _ := resolveThinkingChimeSettings(&ClovaConfig{})
	if en2 {
		t.Fatalf("expected THINKING_CHIME=0 env to disable chime")
	}
}

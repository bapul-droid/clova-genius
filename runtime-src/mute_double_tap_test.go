package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestMuteTapSingleInstantWhenNoMedia(t *testing.T) {
	d := newMuteTapDetector(120 * time.Millisecond)
	var single, dbl atomic.Int32
	start := time.Now()
	d.Tap(false, func() { single.Add(1) }, func() { dbl.Add(1) })
	elapsed := time.Since(start)
	if single.Load() != 1 || dbl.Load() != 0 {
		t.Fatalf("expected single=1 double=0, got single=%d double=%d", single.Load(), dbl.Load())
	}
	if elapsed > 40*time.Millisecond {
		t.Fatalf("expected instant mute toggle without media, took %v", elapsed)
	}
}

func TestMuteTapDoubleStopsMediaWithoutTogglingMute(t *testing.T) {
	d := newMuteTapDetector(100 * time.Millisecond)
	var single, dbl atomic.Int32
	done := make(chan struct{}, 1)

	d.Tap(true, func() { single.Add(1) }, func() {
		dbl.Add(1)
		done <- struct{}{}
	})
	time.Sleep(25 * time.Millisecond)
	d.Tap(true, func() { single.Add(1) }, func() {
		dbl.Add(1)
		done <- struct{}{}
	})

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("double-tap callback did not fire")
	}
	time.Sleep(140 * time.Millisecond)
	if dbl.Load() != 1 {
		t.Fatalf("expected double=1, got %d", dbl.Load())
	}
	if single.Load() != 0 {
		t.Fatalf("double-tap must not toggle mute, got single=%d", single.Load())
	}
}

func TestMuteTapSingleDuringMediaStillTogglesMute(t *testing.T) {
	d := newMuteTapDetector(60 * time.Millisecond)
	var single, dbl atomic.Int32
	done := make(chan struct{}, 1)

	d.Tap(true, func() {
		single.Add(1)
		done <- struct{}{}
	}, func() { dbl.Add(1) })

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("single-tap mute fallback did not fire after window")
	}
	if single.Load() != 1 || dbl.Load() != 0 {
		t.Fatalf("expected single=1 double=0, got single=%d double=%d", single.Load(), dbl.Load())
	}
}

func TestMuteTapResetCancelsPendingClick(t *testing.T) {
	d := newMuteTapDetector(60 * time.Millisecond)
	var single, dbl atomic.Int32

	d.Tap(true, func() { single.Add(1) }, func() { dbl.Add(1) })
	d.Reset()
	time.Sleep(100 * time.Millisecond)
	if single.Load() != 0 || dbl.Load() != 0 {
		t.Fatalf("Reset should cancel pending tap, got single=%d double=%d", single.Load(), dbl.Load())
	}
}

func TestHandleMuteDoubleStopsMediaAndPreservesMuteAndBluetooth(t *testing.T) {
	mixer := &AudioMixer{
		mediaQ: newPCMQueue(16),
		aiQ:    newPCMQueue(16),
	}
	var stoppedEvents atomic.Int32
	mp := NewMediaPlayer(mixer, func(state, url, title, kind, errMsg string) {
		if state == "stopped" {
			stoppedEvents.Add(1)
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(doneCh)
	}()

	mp.mu.Lock()
	mp.playing = true
	mp.cancel = cancel
	mp.doneCh = doneCh
	mp.url = "https://example.invalid/stream.mp3"
	mp.title = "Test Radio"
	mp.kind = "radio"
	mp.mu.Unlock()
	mixer.mediaLive.Store(true)

	lib := &MediaLibrary{}
	beforeGen := lib.playGen.Load()

	app := &ClovaApp{
		media:   mp,
		library: lib,
		player:  &AudioPlayer{mixer: mixer},
	}
	app.stateInt.Store(int32(StateMediaPlaying))
	app.mediaStartedInSess.Store(1)

	if !app.hasActiveMediaForMuteDoubleTap() {
		t.Fatal("expected hasActiveMediaForMuteDoubleTap() == true during StateMediaPlaying")
	}

	app.handleMuteDouble()

	if mp.IsActive() {
		t.Fatal("expected MediaPlayer.IsActive() == false after handleMuteDouble")
	}
	if app.State() != StateStandby {
		t.Fatalf("expected StateStandby after handleMuteDouble, got %v", app.State())
	}
	if app.micMuted.Load() {
		t.Fatal("handleMuteDouble must not mute mic")
	}
	if app.mediaStartedInSess.Load() != 0 {
		t.Fatal("expected mediaStartedInSess cleared")
	}
	if lib.playGen.Load() <= beforeGen {
		t.Fatal("expected library.playGen incremented to cancel queued autoplay")
	}
	if stoppedEvents.Load() != 1 {
		t.Fatalf("expected 1 stopped playback event, got %d", stoppedEvents.Load())
	}

	// Verify Bluetooth state keeps keyMute on instant BT Audio Mute path
	mp.mu.Lock()
	mp.playing = true
	mp.mu.Unlock()
	app.stateInt.Store(int32(StateBluetooth))
	if app.hasActiveMediaForMuteDoubleTap() {
		t.Fatal("Bluetooth mode must not intercept keyMute for media double-tap")
	}
}

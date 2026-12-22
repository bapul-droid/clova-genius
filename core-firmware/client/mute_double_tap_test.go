package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestMuteTapDetector_SingleTapNoMediaIsImmediate(t *testing.T) {
	d := newMuteTapDetector(120 * time.Millisecond)
	var singles, doubles atomic.Int32
	start := time.Now()
	d.Tap(false, func() { singles.Add(1) }, func() { doubles.Add(1) })
	if time.Since(start) > 40*time.Millisecond {
		t.Fatalf("expected immediate single tap when no media is active")
	}
	if singles.Load() != 1 || doubles.Load() != 0 {
		t.Fatalf("got singles=%d doubles=%d want 1, 0", singles.Load(), doubles.Load())
	}
}

func TestMuteTapDetector_DoubleTapWithActiveMediaStopsMediaWithoutMuting(t *testing.T) {
	d := newMuteTapDetector(120 * time.Millisecond)
	var singles, doubles atomic.Int32
	done := make(chan struct{}, 1)
	d.Tap(true, func() { singles.Add(1) }, func() { doubles.Add(1); done <- struct{}{} })
	time.Sleep(25 * time.Millisecond)
	d.Tap(true, func() { singles.Add(1) }, func() { doubles.Add(1); done <- struct{}{} })
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatalf("expected double-tap callback to fire")
	}
	time.Sleep(150 * time.Millisecond)
	if singles.Load() != 0 || doubles.Load() != 1 {
		t.Fatalf("got singles=%d doubles=%d want 0, 1", singles.Load(), doubles.Load())
	}
}

func TestMuteTapDetector_SingleTapWithActiveMediaFiresAfterWindow(t *testing.T) {
	d := newMuteTapDetector(60 * time.Millisecond)
	var singles, doubles atomic.Int32
	done := make(chan struct{}, 1)
	d.Tap(true, func() { singles.Add(1); done <- struct{}{} }, func() { doubles.Add(1) })
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("expected single-tap callback after window")
	}
	if singles.Load() != 1 || doubles.Load() != 0 {
		t.Fatalf("got singles=%d doubles=%d want 1, 0", singles.Load(), doubles.Load())
	}
}

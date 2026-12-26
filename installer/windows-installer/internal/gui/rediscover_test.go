package gui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"clova-xiaozhi-installer/internal/landiscover"
	"clova-xiaozhi-installer/internal/usb"
)

func TestWaitForRebootTargetEnforcesWallClockDeadline(t *testing.T) {
	var scans int32
	start := time.Now()
	_, _, found, err := WaitForRebootTarget(
		context.Background(),
		"d4:12:43:00:00:02",
		160*time.Millisecond,
		35*time.Millisecond,
		func(ctx context.Context, mac string) ([]landiscover.DiscoveredHost, error) {
			atomic.AddInt32(&scans, 1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(60 * time.Millisecond):
				return nil, nil
			}
		},
	)
	elapsed := time.Since(start)
	if found {
		t.Fatalf("expected found=false on timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("wall-clock deadline was not enforced: elapsed=%v", elapsed)
	}
	if atomic.LoadInt32(&scans) == 0 {
		t.Fatalf("expected at least one scan attempt before deadline")
	}
}

func TestWaitForRebootTargetCancelsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, _, found, err := WaitForRebootTarget(
		ctx,
		"d4:12:43:00:00:02",
		5*time.Second,
		2*time.Second,
		func(ctx context.Context, mac string) ([]landiscover.DiscoveredHost, error) {
			return nil, nil
		},
	)
	elapsed := time.Since(start)
	if found {
		t.Fatalf("expected found=false when cancelled")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("cancellation took too long: %v", elapsed)
	}
}

func TestWaitForRebootTargetMatchesOnlyTargetMAC(t *testing.T) {
	var calls int
	host, _, found, err := WaitForRebootTarget(
		context.Background(),
		"d4:12:43:00:00:02",
		2*time.Second,
		10*time.Millisecond,
		func(ctx context.Context, mac string) ([]landiscover.DiscoveredHost, error) {
			calls++
			if calls == 1 {
				return []landiscover.DiscoveredHost{
					{IP: "192.168.1.99", MAC: "aa:bb:cc:dd:ee:ff", IsClova: true},
				}, nil
			}
			return []landiscover.DiscoveredHost{
				{IP: "192.168.1.99", MAC: "aa:bb:cc:dd:ee:ff", IsClova: true},
				{IP: "192.168.10.21", MAC: "d4:12:43:00:00:02", IsClova: true, SSHOpen: true},
			}, nil
		},
	)
	if err != nil || !found {
		t.Fatalf("expected target match, got found=%v err=%v", found, err)
	}
	if host.IP != "192.168.10.21" {
		t.Fatalf("matched wrong host: %+v", host)
	}
	if calls != 2 {
		t.Fatalf("expected match on 2nd scan, got %d", calls)
	}
}

func TestNextUSBPollIntervalBackoff(t *testing.T) {
	if got := NextUSBPollInterval(true, usb.StateDisconnected, 10); got != 1500*time.Millisecond {
		t.Fatalf("active job poll interval = %v, want 1.5s", got)
	}
	idleStart := NextUSBPollInterval(false, usb.StateDisconnected, 0)
	idleSteady := NextUSBPollInterval(false, usb.StateDisconnected, 5)
	if idleSteady <= idleStart {
		t.Fatalf("expected idle backoff to slow down: start=%v steady=%v", idleStart, idleSteady)
	}
	if idleSteady != 5*time.Second {
		t.Fatalf("expected steady idle interval 5s, got %v", idleSteady)
	}
}

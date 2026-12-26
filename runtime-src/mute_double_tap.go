package main

import (
	"clova-xiaozhi-v2/internal/mutegesture"
	"fmt"
	"os"
	"sync"
	"time"
)

const muteDoubleTapWindow = 380 * time.Millisecond

// muteTapDetector distinguishes single-tap MIC (toggle mute) from double-tap MIC
// (permanently stop active media playback without muting the mic or starting a
// voice session). When no media is active, single-tap fires immediately with
// zero added latency.
type muteTapDetector struct {
	mu     sync.Mutex
	clicks int
	gen    uint64
	window time.Duration
	timer  *time.Timer
}

func newMuteTapDetector(window time.Duration) *muteTapDetector {
	if window <= 0 {
		window = muteDoubleTapWindow
	}
	return &muteTapDetector{window: window}
}

func (d *muteTapDetector) Reset() {
	d.mu.Lock()
	d.clicks = 0
	d.gen++
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	d.mu.Unlock()
}

func (d *muteTapDetector) Tap(mediaActive bool, onSingle func(), onDouble func()) {
	d.mu.Lock()
	// Zero-latency path: when no media is active and no first tap is pending,
	// toggle mute immediately without waiting for the double-tap window.
	if !mediaActive && d.clicks == 0 {
		d.gen++
		d.mu.Unlock()
		if onSingle != nil {
			onSingle()
		}
		return
	}

	d.clicks++
	d.gen++
	clicks := d.clicks
	myGen := d.gen

	if clicks >= 2 {
		d.clicks = 0
		if d.timer != nil {
			d.timer.Stop()
			d.timer = nil
		}
		d.mu.Unlock()
		if onDouble != nil {
			go onDouble()
		}
		return
	}

	if d.timer != nil {
		d.timer.Stop()
	}
	d.timer = time.AfterFunc(d.window, func() {
		d.mu.Lock()
		fire := (d.gen == myGen && d.clicks == 1)
		if fire {
			d.clicks = 0
			d.timer = nil
		}
		d.mu.Unlock()
		if fire && onSingle != nil {
			onSingle()
		}
	})
	d.mu.Unlock()
}

func (a *ClovaApp) hasActiveMediaForMuteDoubleTap() bool {
	if a == nil || a.media == nil {
		return false
	}
	if a.State() == StateBluetooth {
		return false
	}
	return a.media.IsActive()
}

func (a *ClovaApp) handleMuteSingle(muteOnRelease bool) {
	if a.State() == StateBluetooth {
		bm := !a.btMuted.Load()
		a.btMuted.Store(bm)
		fmt.Printf("[BTN] Bluetooth Audio Mute -> %v\n", bm)
		if bm {
			a.queueBTVolume(0)
		} else {
			a.queueBTVolume(a.player.Volume())
		}
		return
	}
	muted := !a.micMuted.Load()
	if muteOnRelease && !labRAMOnly {
		var err error
		if muted {
			err = os.WriteFile(mutegesture.MutedFile, nil, 0600)
		} else {
			err = os.Remove(mutegesture.MutedFile)
		}
		if err != nil && !os.IsNotExist(err) {
			fmt.Println("[BTN] Status mute sesaat tidak dapat disimpan")
		}
	}
	a.micMuted.Store(muted)
	fmt.Printf("[BTN] Mic Mute -> %v\n", muted)
	if muted {
		a.player.AbortStream()
		a.closeWS()
		if a.media.IsActive() && !a.media.IsUserPaused() {
			setLED("red")
		} else {
			a.setState(StateStandby) // shows red
		}
	} else {
		if a.State() == StateMediaPlaying {
			setLED("cyan")
		} else {
			a.setState(StateStandby) // shows green
		}
	}
}

func (a *ClovaApp) handleMuteDouble() {
	fmt.Println("[BTN] Tombol MIC (DOUBLE-TAP) -> Hentikan playback media permanen")
	a.stopGeniusMedia(true)
}

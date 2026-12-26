package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Genius Voice — Gemini Fola prompts for Bluetooth Speaker mode (48 kHz stereo S16LE).
//
//go:embed btvoice/bt_active.pcm
var btVoiceActivePCM []byte

//go:embed btvoice/bt_connected.pcm
var btVoiceConnectedPCM []byte

//go:embed btvoice/bt_disconnected.pcm
var btVoiceDisconnectedPCM []byte

//go:embed btvoice/bt_exit.pcm
var btVoiceExitPCM []byte

// btCtlPath returns the Bluetooth stack controller path (overridable for testing).
func btCtlPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_BT_CTL")); p != "" {
		return p
	}
	return "/opt/bt/bin/clova-bt-ctl"
}

// playBTClipHook overrides playback in offline unit tests (nil in production).
var playBTClipHook func(pcm []byte)

// playBTClip plays a short chime through the AI mixer (which applies device volume).
// The caller decides whether the mixer is suspended.
func (a *ClovaApp) playBTClip(pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	if playBTClipHook != nil {
		playBTClipHook(pcm)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := a.player.playRaw48kStereo(ctx, pcm); err != nil {
		fmt.Printf("[BT] Gagal putar suara Bluetooth Fola: %v\n", err)
	}
}

// playBTNotify plays a short chime while the BlueALSA A2DP sink owns plughw:0,0.
// It releases the sink, plays through the mixer, then hands the device back so
// music playback resumes seamlessly. No AVRCP transport commands are sent.
func (a *ClovaApp) playBTNotify(pcm []byte) {
	a.btNotifyMu.Lock()
	defer a.btNotifyMu.Unlock()
	if !a.btActive.Load() {
		return
	}
	_ = exec.Command(btCtlPath(), "aplay-stop").Run()
	time.Sleep(250 * time.Millisecond)
	a.player.mixer.SetSuspended(false)
	a.playBTClip(pcm)
	a.player.mixer.SetSuspended(true)
	_ = exec.Command(btCtlPath(), "aplay-start").Run()
}

// readBTConnState reads the connection state published by clova-bt-ctl's watcher.
func readBTConnState() string {
	b, err := os.ReadFile("/tmp/clova-bt/state")
	if err != nil {
		return "idle"
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "idle"
	}
	return s
}

// btConnDebouncer filters transient BlueZ A2DP state flaps (e.g. codec
// negotiation glitches) so active music playback is never needlessly paused by
// spurious connect/disconnect chimes.
type btConnDebouncer struct {
	stableState         string
	pendingIdleCount    int
	disconnectThreshold int
	cooldown            time.Duration
	lastChimeAt         time.Time
}

func newBTConnDebouncer() *btConnDebouncer {
	return &btConnDebouncer{
		stableState:         "idle",
		disconnectThreshold: 2, // require 2 consecutive idle polls (~3s) before announcing disconnect
		cooldown:            4 * time.Second,
	}
}

// step processes one observed state ("connected" or "idle") and returns the
// debounced event ("connected", "disconnected", or "" for no notification).
func (d *btConnDebouncer) step(state string, now time.Time) string {
	switch state {
	case "connected":
		d.pendingIdleCount = 0
		if d.stableState != "connected" {
			d.stableState = "connected"
			if d.lastChimeAt.IsZero() || now.Sub(d.lastChimeAt) >= d.cooldown {
				d.lastChimeAt = now
				return "connected"
			}
		}
	case "idle":
		if d.stableState == "connected" {
			d.pendingIdleCount++
			if d.pendingIdleCount >= d.disconnectThreshold {
				d.stableState = "idle"
				d.pendingIdleCount = 0
				if d.lastChimeAt.IsZero() || now.Sub(d.lastChimeAt) >= d.cooldown {
					d.lastChimeAt = now
					return "disconnected"
				}
			}
		}
	}
	return ""
}

// watchBTConnection chimes on debounced phone connect/disconnect while in
// Bluetooth Speaker mode without interrupting A2DP on transient state flaps.
func (a *ClovaApp) watchBTConnection(gen uint64) {
	deb := newBTConnDebouncer()
	for a.btActive.Load() && a.btWatchGen.Load() == gen {
		switch deb.step(readBTConnState(), time.Now()) {
		case "connected":
			fmt.Println("[BT] Ponsel terhubung -> Genius Voice Fola connected")
			a.playBTNotify(btVoiceConnectedPCM)
		case "disconnected":
			fmt.Println("[BT] Ponsel terputus -> Genius Voice Fola disconnected")
			a.playBTNotify(btVoiceDisconnectedPCM)
		}
		time.Sleep(1500 * time.Millisecond)
	}
}

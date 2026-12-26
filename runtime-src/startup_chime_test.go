package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func pcmPeak(pcm []byte) int {
	peak := 0
	for i := 0; i+1 < len(pcm); i += 2 {
		s := int(int16(binary.LittleEndian.Uint16(pcm[i:])))
		if s < 0 {
			s = -s
		}
		if s > peak {
			peak = s
		}
	}
	return peak
}

func TestGeniusChimesDistinctSafeAndNonSilent(t *testing.T) {
	chimes := map[string][]byte{
		"startup":         chimeStartupPCM(),
		"pairing_ready":   chimePairingReadyPCM(),
		"success":         chimeSuccessPCM(),
		"error":           chimeErrorPCM(),
		"bt_active":       chimeBTActivePCM(),
		"bt_connected":    chimeBTConnectedPCM(),
		"bt_disconnected": chimeBTDisconnectedPCM(),
		"bt_exit":         chimeBTExitPCM(),
		"wake_ack":        chimeWakeAckPCM(),
		"goodbye":         chimeGoodbyePCM(),
	}
	names := []string{"startup", "pairing_ready", "success", "error", "bt_active", "bt_connected", "bt_disconnected", "bt_exit", "wake_ack", "goodbye"}
	for _, n := range names {
		pcm := chimes[n]
		if len(pcm) < 4096 || len(pcm)%4 != 0 {
			t.Fatalf("chime %s invalid length: %d", n, len(pcm))
		}
		peak := pcmPeak(pcm)
		if peak < 1500 || peak > 20000 {
			t.Fatalf("chime %s peak out of safe range (1500..20000): %d", n, peak)
		}
	}
	// Every chime must remain distinct.
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if bytes.Equal(chimes[names[i]], chimes[names[j]]) {
				t.Fatalf("chimes %s and %s are identical", names[i], names[j])
			}
		}
	}
	// Startup audio combines Genius Startup Chime + Fola welcome voice.
	startupPCM, src := buildStartupAudioPCM()
	if src != "genius-voice-fola-startup" {
		t.Fatalf("unexpected startup source=%q, want genius-voice-fola-startup", src)
	}
	if len(startupPCM) <= len(chimes["startup"]) || len(startupPCM)%4 != 0 {
		t.Fatalf("unexpected startup PCM length=%d (chime=%d)", len(startupPCM), len(chimes["startup"]))
	}
	if peak := pcmPeak(startupPCM); peak < 3000 || peak > 32767 {
		t.Fatalf("startup PCM peak out of expected range: %d", peak)
	}
}

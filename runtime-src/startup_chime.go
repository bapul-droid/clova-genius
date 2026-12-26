package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"time"
)

//go:embed startup_chime_and_welcome.pcm
var startupChimeAndWelcomePCM []byte

// buildStartupAudioPCM returns the combined Genius Startup Chime + Fola Indonesian
// welcome prompt (48 kHz stereo S16LE).
func buildStartupAudioPCM() ([]byte, string) {
	return startupChimeAndWelcomePCM, "genius-voice-fola-startup"
}

func (p *AudioPlayer) playOriginalStartupChime() {
	// /tmp is reset at cold boot. A supervised client restart should stay silent.
	marker, err := os.OpenFile("/tmp/clova-original-startup-played", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return
	}
	if err != nil {
		fmt.Printf("[AUDIO] Cannot create startup marker: %v\n", err)
		return
	}
	_ = marker.Close()

	pcm, src := buildStartupAudioPCM()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := p.playRaw48kStereo(ctx, pcm); err != nil {
		p.mixer.aiQ.Clear()
		fmt.Printf("[AUDIO] Startup voice (%s) failed: %v\n", src, err)
		return
	}
	fmt.Printf("[AUDIO] Startup voice (%s) queued and drained\n", src)
}

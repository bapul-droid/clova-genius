package main

import (
	"encoding/binary"
	"math"
)

// Genius Chimes: 100% original synthesized short harmonic tones (48 kHz stereo S16LE),
// soft-limited to safe comfortable speaker loudness (zero clipping, zero voice clips,
// zero vendor or third-party TTS audio).

type chimeNote struct {
	startSec float64
	durSec   float64
	freqHz   float64
	amp      float64
	decay    float64
	harm2    float64
}

func renderGeniusChime48kStereo(totalSec float64, notes []chimeNote, peakScale float64) []byte {
	const sampleRate = 48000.0
	if peakScale <= 0 || peakScale > 18000 {
		peakScale = 15500.0
	}
	totalSamples := int(math.Round(totalSec * sampleRate))
	if totalSamples < 480 {
		totalSamples = 480
	}
	out := make([]byte, totalSamples*4)
	for i := 0; i < totalSamples; i++ {
		t := float64(i) / sampleRate
		var mix float64
		for _, n := range notes {
			dt := t - n.startSec
			if dt < 0 || dt > n.durSec {
				continue
			}
			decay := n.decay
			if decay <= 0 {
				decay = 5.5
			}
			env := math.Exp(-dt * decay)
			if dt < 0.012 {
				env *= dt / 0.012
			}
			if rem := n.durSec - dt; rem < 0.025 {
				env *= rem / 0.025
			}
			wave := math.Sin(2*math.Pi*n.freqHz*dt) + n.harm2*math.Sin(4*math.Pi*n.freqHz*dt)
			mix += n.amp * env * wave
		}
		sample := int16(math.Tanh(mix) * peakScale)
		off := i * 4
		binary.LittleEndian.PutUint16(out[off:], uint16(sample))
		binary.LittleEndian.PutUint16(out[off+2:], uint16(sample))
	}
	return out
}

// Startup: warm ascending 4-note C-major bell arpeggio (~0.95s).
func chimeStartupPCM() []byte {
	return renderGeniusChime48kStereo(0.95, []chimeNote{
		{0.00, 0.38, 523.25, 0.24, 5.2, 0.16}, // C5
		{0.12, 0.40, 659.25, 0.24, 5.2, 0.16}, // E5
		{0.24, 0.42, 783.99, 0.26, 5.0, 0.16}, // G5
		{0.38, 0.55, 1046.50, 0.28, 4.4, 0.14}, // C6
	}, 16000)
}

// Pairing / Activation Ready: bright Bluetooth-style double sonar ping (~0.68s).
func chimePairingReadyPCM() []byte {
	return renderGeniusChime48kStereo(0.68, []chimeNote{
		{0.00, 0.14, 880.00, 0.26, 7.5, 0.12},  // A5
		{0.10, 0.18, 1318.51, 0.28, 7.0, 0.10}, // E6
		{0.36, 0.14, 880.00, 0.26, 7.5, 0.12},  // A5
		{0.46, 0.20, 1318.51, 0.28, 6.5, 0.10}, // E6
	}, 15500)
}

// Connected / Pairing Success / Wi-Fi Saved: crisp happy rising confirmation (~0.44s).
func chimeSuccessPCM() []byte {
	return renderGeniusChime48kStereo(0.44, []chimeNote{
		{0.00, 0.18, 783.99, 0.26, 6.5, 0.14},  // G5
		{0.11, 0.30, 1046.50, 0.30, 5.2, 0.14}, // C6
	}, 15500)
}

// Error / Timeout / Retry: gentle low descending 2-tone (~0.46s).
func chimeErrorPCM() []byte {
	return renderGeniusChime48kStereo(0.46, []chimeNote{
		{0.00, 0.20, 392.00, 0.26, 6.0, 0.10}, // G4
		{0.18, 0.26, 293.66, 0.28, 5.5, 0.08}, // D4
	}, 15000)
}

// Bluetooth Mode Active: warm 3-note rising D-major triad (~0.52s).
func chimeBTActivePCM() []byte {
	return renderGeniusChime48kStereo(0.52, []chimeNote{
		{0.00, 0.22, 587.33, 0.24, 6.0, 0.14}, // D5
		{0.10, 0.24, 739.99, 0.25, 6.0, 0.14}, // F#5
		{0.20, 0.30, 880.00, 0.28, 5.2, 0.14}, // A5
	}, 15500)
}

// Bluetooth Phone Connected: crisp bright 2-note ascending (~0.38s).
func chimeBTConnectedPCM() []byte {
	return renderGeniusChime48kStereo(0.38, []chimeNote{
		{0.00, 0.16, 739.99, 0.26, 6.8, 0.12}, // F#5
		{0.10, 0.26, 987.77, 0.28, 5.6, 0.12}, // B5
	}, 15500)
}

// Bluetooth Phone Disconnected: soft 2-note descending (~0.38s).
func chimeBTDisconnectedPCM() []byte {
	return renderGeniusChime48kStereo(0.38, []chimeNote{
		{0.00, 0.16, 987.77, 0.24, 6.8, 0.12}, // B5
		{0.12, 0.24, 739.99, 0.24, 6.0, 0.10}, // F#5
	}, 15000)
}

// Bluetooth Exit (back to AI mode): warm descending 3-note triad (~0.48s).
func chimeBTExitPCM() []byte {
	return renderGeniusChime48kStereo(0.48, []chimeNote{
		{0.00, 0.18, 880.00, 0.24, 6.5, 0.12}, // A5
		{0.10, 0.18, 739.99, 0.24, 6.5, 0.12}, // F#5
		{0.20, 0.26, 587.33, 0.26, 5.5, 0.12}, // D5
	}, 15000)
}

// Wake Acknowledgement: instant short bright rising ping (~0.18s).
func chimeWakeAckPCM() []byte {
	return renderGeniusChime48kStereo(0.18, []chimeNote{
		{0.00, 0.08, 783.99, 0.24, 10.0, 0.10}, // G5
		{0.05, 0.12, 1174.66, 0.26, 9.0, 0.10}, // D6
	}, 14500)
}

// Goodbye / Idle Standby: gentle soft descending 2-note chime (~0.36s).
func chimeGoodbyePCM() []byte {
	return renderGeniusChime48kStereo(0.36, []chimeNote{
		{0.00, 0.16, 659.25, 0.22, 6.5, 0.10}, // E5
		{0.11, 0.23, 523.25, 0.22, 6.0, 0.10}, // C5
	}, 14000)
}

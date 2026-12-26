package main

import (
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
)

// synthesizeTestSpeechWave generates a pure-math vowel-like harmonic speech fixture
// (fundamental 210 Hz + formants at 630/1050/1890 Hz with syllable envelope) for VAD testing
// without embedding any external voice PCM asset.
func synthesizeTestSpeechSample(idx16k int) float64 {
	if idx16k < 0 || idx16k >= 32000 {
		return 0
	}
	t := float64(idx16k) / 16000.0
	env := 0.85 + 0.15*math.Cos(2*math.Pi*3.5*t)
	s := 0.50*math.Sin(2*math.Pi*210*t) +
		0.30*math.Sin(2*math.Pi*630*t) +
		0.15*math.Sin(2*math.Pi*1050*t) +
		0.08*math.Sin(2*math.Pi*1890*t)
	return env * s * 24000.0
}

// Replay synthetic speech / noise through the real mic DSP, with repeatable attenuation.
func TestC1PlaybackSweep(t *testing.T) {
	le := binary.LittleEndian
	for _, kind := range []string{"voice", "rain", "fan", "echo"} {
		for _, db := range []int{24, 28, 32, 36, 38, 40, 44} {
			var first [2]int
			for mode := 0; mode < 2; mode++ {
				rng := rand.New(rand.NewSource(17))
				dc := DCBlocker{gain: 2.5}
				noise, floor := 70., 45.
				streak := 0
				in, out := make([]byte, 1920), make([]byte, 1920)
				for i := 0; i < 80; i++ {
					for j := 0; j < 960; j++ {
						n := 960*i + j
						v := rng.NormFloat64() * 8
						switch kind {
						case "voice", "echo":
							idx := n - 9600
							if kind == "echo" {
								idx = n
							}
							if idx >= 0 {
								gain := math.Pow(10, -float64(db)/20.)
								if kind == "echo" {
									gain *= math.Exp(-float64(n) / 1250)
								}
								v += gain * synthesizeTestSpeechSample(idx)
							}
						case "fan":
							v += float64(db) * 12 * math.Sin(2*math.Pi*95*float64(n)/16000)
						case "rain":
							v += rng.NormFloat64() * float64(db) * 8
						}
						le.PutUint16(in[j*2:], uint16(int16(math.Round(v))))
					}
					fm := dc.Process(in, out)
					var hit bool
					if mode == 0 {
						d := classifyVADFrame(fm, floor)
						updateAmbientFloors(&noise, &floor, fm, !d.isVoicedSpeech || d.isBroadbandNoise)
						if i >= 5 && d.isVoicedSpeech {
							streak++
						} else {
							streak = 0
						}
						hit = streak >= 4
					} else {
						hit, _ = stepFollowUpVAD(&streak, &noise, &floor, fm, int64(i*60))
					}
					if hit {
						first[mode] = (i + 1) * 60
						break
					}
				}
			}
			if kind == "voice" {
				t.Logf("attenuation %d dB | old/new trigger ms %v (0=miss)", db, first)
				if (db == 36 || db == 38) && (first[1] == 0 || first[1] > 900) {
					t.Error("missed early soft speech")
				}
				if first[0] > 0 && first[1] == 0 {
					t.Error("regression")
				}
			} else if first[1] != 0 {
				t.Errorf("false trigger %s %d %v", kind, db, first)
			}
		}
	}
}

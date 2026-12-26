package main

import (
	"context"
	_ "embed"
	"fmt"
	"time"
)

// Genius Voice — Gemini Fola (Indonesian) offline prompts for Xiaozhi activation
// code readout and physical Android pairing PIN readout (hold O >= 2s).
//
// All clips are 48 kHz stereo S16LE raw PCM processed by
// voice-lab/scripts/process_fola_voice.py. Status: INTERNAL_LAB_ONLY_PENDING_LICENSE_AUDIT.
//
//go:embed actvoice/lead.pcm
var actVoiceLeadPCM []byte

//go:embed actvoice/pair_lead.pcm
var actVoicePairLeadPCM []byte

//go:embed actvoice/pair_success.pcm
var actVoicePairSuccessPCM []byte

//go:embed actvoice/d0.pcm
var actVoiceDigit0PCM []byte

//go:embed actvoice/d1.pcm
var actVoiceDigit1PCM []byte

//go:embed actvoice/d2.pcm
var actVoiceDigit2PCM []byte

//go:embed actvoice/d3.pcm
var actVoiceDigit3PCM []byte

//go:embed actvoice/d4.pcm
var actVoiceDigit4PCM []byte

//go:embed actvoice/d5.pcm
var actVoiceDigit5PCM []byte

//go:embed actvoice/d6.pcm
var actVoiceDigit6PCM []byte

//go:embed actvoice/d7.pcm
var actVoiceDigit7PCM []byte

//go:embed actvoice/d8.pcm
var actVoiceDigit8PCM []byte

//go:embed actvoice/d9.pcm
var actVoiceDigit9PCM []byte

var actVoiceDigitsPCM = [10][]byte{
	actVoiceDigit0PCM, actVoiceDigit1PCM, actVoiceDigit2PCM, actVoiceDigit3PCM,
	actVoiceDigit4PCM, actVoiceDigit5PCM, actVoiceDigit6PCM, actVoiceDigit7PCM,
	actVoiceDigit8PCM, actVoiceDigit9PCM,
}

const (
	actDigitGapMs    = 260 // clear pause between spoken digits
	actLeadGapMs     = 420 // pause after "Kode aktivasi Clova Anda adalah"
	pairLeadGapMs    = 350 // pause after "Mode pairing aktif. Masukkan PIN berikut di aplikasi Android."
	pairRepeatGapMs  = 700 // pause between first and second 6-digit PIN readout
)

// actAnnounceHook overrides playback in offline unit tests (nil in production).
var actAnnounceHook func(code string, pcm []byte)

// actSilencePCM returns ms of silent 48 kHz stereo S16LE PCM.
func actSilencePCM(ms int) []byte {
	return make([]byte, 48000*ms/1000*4)
}

func extractDigitsOnly(s string) string {
	var digits []byte
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits = append(digits, s[i])
		}
	}
	return string(digits)
}

// activationAnnouncementPCM assembles the Fola lead-in plus every digit of code,
// separated by a fixed pause, so a 6-digit code is spoken clearly one digit at
// a time. Non-digit characters are ignored; a code with no digits yields nil.
func activationAnnouncementPCM(code string) []byte {
	digits := extractDigitsOnly(code)
	if len(digits) == 0 {
		return nil
	}
	out := make([]byte, 0, len(actVoiceLeadPCM)+len(digits)*len(actVoiceDigitsPCM[0]))
	out = append(out, actVoiceLeadPCM...)
	out = append(out, actSilencePCM(actLeadGapMs)...)
	for i := 0; i < len(digits); i++ {
		out = append(out, actVoiceDigitsPCM[digits[i]-'0']...)
		if i < len(digits)-1 {
			out = append(out, actSilencePCM(actDigitGapMs)...)
		}
	}
	return out
}

// announceActivationCode speaks a pending Xiaozhi activation code with Fola.
func (a *ClovaApp) announceActivationCode(code string) {
	pcm := activationAnnouncementPCM(code)
	if len(pcm) == 0 {
		return
	}
	if actAnnounceHook != nil {
		actAnnounceHook(code, pcm)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.player.playRaw48kStereo(ctx, pcm); err != nil {
		fmt.Printf("[OTA] Gagal membacakan kode aktivasi Fola: %v\n", err)
	}
}

// pairingPinPCM builds an offline Fola spoken readout of the 6-digit Android
// pairing PIN (gentle chime + pair_lead + 6 digits repeated twice) when the
// user holds button O for >= 2s.
func pairingPinPCM(pin string) []byte {
	digits := extractDigitsOnly(pin)
	if len(digits) == 0 {
		return nil
	}
	out := make([]byte, 0, len(actVoicePairLeadPCM)+len(digits)*len(actVoiceDigitsPCM[0])*2)
	out = append(out, genTone48kStereo([]float64{880, 1175}, 120, 0.28)...)
	out = append(out, actSilencePCM(180)...)
	out = append(out, actVoicePairLeadPCM...)
	out = append(out, actSilencePCM(pairLeadGapMs)...)
	for repeat := 0; repeat < 2; repeat++ {
		for i := 0; i < len(digits); i++ {
			out = append(out, actVoiceDigitsPCM[digits[i]-'0']...)
			if i < len(digits)-1 {
				out = append(out, actSilencePCM(actDigitGapMs)...)
			}
		}
		if repeat == 0 {
			out = append(out, actSilencePCM(pairRepeatGapMs)...)
		}
	}
	return out
}

// announcePairingPIN speaks the active physical-pairing 6-digit PIN aloud with Fola
// when the 3-minute physical pairing window opens (hold O >= 2s, blue LED).
// The offline Wi-Fi Setup Portal remains available as an alternative.
func (a *ClovaApp) announcePairingPIN(pin string) {
	pcm := pairingPinPCM(pin)
	if len(pcm) == 0 {
		return
	}
	if actAnnounceHook != nil {
		actAnnounceHook(pin, pcm)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.player.playRaw48kStereo(ctx, pcm); err != nil {
		fmt.Printf("[API-AUTH] Gagal membacakan PIN pairing Fola: %v\n", err)
	}
}

// playPairingSuccessChime plays the Fola confirmation voice once Android pairs.
func (a *ClovaApp) playPairingSuccessChime() {
	if a.player == nil {
		return
	}
	pcm := actVoicePairSuccessPCM
	if len(pcm) == 0 {
		pcm = chimeSuccessPCM()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.player.playRaw48kStereo(ctx, pcm)
	}()
}

// shouldReplayActivationCode reports whether pressing O replays the activation code.
func (a *ClovaApp) shouldReplayActivationCode() bool {
	return a.pendingActivationCode != ""
}

// markActivated clears the pending activation code once the device reaches the server.
func (a *ClovaApp) markActivated() {
	a.pendingActivationCode = ""
}

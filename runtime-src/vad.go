package main

import "math"

const (
	defaultMicGain        = 2.5
	defaultIdleStandbySec = 30
	vadFrameMs            = 60
	vadMaxHighRatio       = 0.85
	vadMinZCR             = 0.015
	vadMaxZCR             = 0.28
	vadFollowUpGuardMs    = 300
	vadTTSStopEchoGuardMs = 450
	vadRecentlyPlayedMs   = 450

	// Global / LISTENING VAD thresholds (preserved from v1.1)
	globalVADMinRMS        = 130.0
	globalVADNoiseMult     = 2.35
	globalVADMinVoiceRatio = 0.42
	globalVADContMinRMS    = 105.0
	globalVADContNoiseMult = 1.85
	globalVADContMinRatio  = 0.36
	globalVADContMaxZCR    = 0.34

	// FOLLOWUP (LED ungu) VAD tuning (v1.2)
	followUpVADMinRMS         = 80.0
	followUpVADNoiseMult      = 1.7
	followUpVADMinVoiceRatio  = 0.38
	followUpVADRequiredFrames = 3 // 3 * 60ms = 180ms
)

type vadDecision struct {
	minVoiceOnset    float64
	minVoiceCont     float64
	followUpMinOnset float64
	voiceSNR         float64
	isVoicedSpeech   bool
	isFollowUpSpeech bool
	isActiveSpeech   bool
	isBroadbandNoise bool
}

func classifyVADFrame(fm FrameMetrics, voiceFloor float64) vadDecision {
	minVoiceOnset := math.Max(globalVADMinRMS, voiceFloor*globalVADNoiseMult)
	minVoiceCont := math.Max(globalVADContMinRMS, voiceFloor*globalVADContNoiseMult)
	followUpMinOnset := math.Max(followUpVADMinRMS, voiceFloor*followUpVADNoiseMult)
	voiceSNR := fm.VoiceRMS / math.Max(voiceFloor, 30.0)
	guardOK := fm.HighRatio <= vadMaxHighRatio && fm.ZCR >= vadMinZCR && fm.ZCR <= vadMaxZCR

	isVoiced := fm.VoiceRMS > minVoiceOnset && fm.VoiceRatio >= globalVADMinVoiceRatio && guardOK
	isFollowUp := fm.VoiceRMS > followUpMinOnset && fm.VoiceRatio >= followUpVADMinVoiceRatio && guardOK
	isActive := isVoiced || (fm.VoiceRMS > minVoiceCont && fm.VoiceRatio >= globalVADContMinRatio && fm.ZCR <= globalVADContMaxZCR)
	isBroadband := fm.ZCR > vadMaxZCR || fm.HighRatio > vadMaxHighRatio || fm.VoiceRatio < 0.40

	return vadDecision{
		minVoiceOnset:    minVoiceOnset,
		minVoiceCont:     minVoiceCont,
		followUpMinOnset: followUpMinOnset,
		voiceSNR:         voiceSNR,
		isVoicedSpeech:   isVoiced,
		isFollowUpSpeech: isFollowUp,
		isActiveSpeech:   isActive,
		isBroadbandNoise: isBroadband,
	}
}

func updateAmbientFloors(noiseFloor, voiceFloor *float64, fm FrameMetrics, allowUpward bool) {
	if fm.TotalRMS < *noiseFloor {
		*noiseFloor = 0.90*(*noiseFloor) + 0.10*fm.TotalRMS
	} else if allowUpward {
		*noiseFloor = 0.94*(*noiseFloor) + 0.06*fm.TotalRMS
	}
	if *noiseFloor < 30.0 {
		*noiseFloor = 30.0
	} else if *noiseFloor > 1200.0 {
		*noiseFloor = 1200.0
	}

	if fm.VoiceRMS < *voiceFloor {
		*voiceFloor = 0.90*(*voiceFloor) + 0.10*fm.VoiceRMS
	} else if allowUpward {
		*voiceFloor = 0.94*(*voiceFloor) + 0.06*fm.VoiceRMS
	}
	if *voiceFloor < 25.0 {
		*voiceFloor = 25.0
	} else if *voiceFloor > 1000.0 {
		*voiceFloor = 1000.0
	}
}

func stepFollowUpVAD(voiceFrames *int, noiseFloor, voiceFloor *float64, fm FrameMetrics, sinceEnterMs int64) (bool, vadDecision) {
	vd := classifyVADFrame(fm, *voiceFloor)
	// Keep adapting ambient floor on rain/fan/noise while avoiding poisoning voiceFloor during soft follow-up onset.
	updateAmbientFloors(noiseFloor, voiceFloor, fm, !vd.isFollowUpSpeech)
	if sinceEnterMs < vadFollowUpGuardMs {
		*voiceFrames = 0
		return false, vd
	}
	if vd.isFollowUpSpeech {
		*voiceFrames++
		if *voiceFrames >= followUpVADRequiredFrames {
			*voiceFrames = 0
			return true, vd
		}
		return false, vd
	}
	*voiceFrames = 0
	return false, vd
}

// FOLLOWUP has already passed the echo guard and three voiced frames.
// Keep its quiet speech audible to the silence timer after handoff.
func listeningSpeech(v vadDecision, fromFollowUp bool, frame int) bool {
	if fromFollowUp {
		return v.isFollowUpSpeech || v.isActiveSpeech
	}
	return frame > 3 && v.isActiveSpeech
}

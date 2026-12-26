package main

import (
	"bytes"
	"testing"
)

func TestActivationAndPairingFolaVoiceAssembly(t *testing.T) {
	actPCM := activationAnnouncementPCM("042197")
	wantActLen := len(actVoiceLeadPCM) + len(actSilencePCM(actLeadGapMs))
	for i, d := range []int{0, 4, 2, 1, 9, 7} {
		wantActLen += len(actVoiceDigitsPCM[d])
		if i < 5 {
			wantActLen += len(actSilencePCM(actDigitGapMs))
		}
	}
	if len(actPCM) != wantActLen || len(actPCM)%4 != 0 {
		t.Fatalf("activationAnnouncementPCM length=%d, want %d", len(actPCM), wantActLen)
	}
	if !bytes.HasPrefix(actPCM, actVoiceLeadPCM) {
		t.Fatal("activationAnnouncementPCM must start with Fola lead.pcm")
	}

	// Formatted code with spaces/hyphens must match raw digits.
	if !bytes.Equal(activationAnnouncementPCM("042-197"), actPCM) {
		t.Fatal("formatted activation code did not match plain digits")
	}

	// Pairing PIN must include gentle chime + pair_lead + 6 digits repeated twice.
	pinPCM := pairingPinPCM("654321")
	chimeLen := len(genTone48kStereo([]float64{880, 1175}, 120, 0.28))
	wantPinLen := chimeLen + len(actSilencePCM(180)) + len(actVoicePairLeadPCM) + len(actSilencePCM(pairLeadGapMs))
	onePass := 0
	for i, d := range []int{6, 5, 4, 3, 2, 1} {
		onePass += len(actVoiceDigitsPCM[d])
		if i < 5 {
			onePass += len(actSilencePCM(actDigitGapMs))
		}
	}
	wantPinLen += onePass + len(actSilencePCM(pairRepeatGapMs)) + onePass
	if len(pinPCM) != wantPinLen || len(pinPCM)%4 != 0 {
		t.Fatalf("pairingPinPCM length=%d, want %d", len(pinPCM), wantPinLen)
	}
	if !bytes.Contains(pinPCM, actVoicePairLeadPCM) {
		t.Fatal("pairingPinPCM must include Fola pair_lead.pcm")
	}

	// Pair success clip must be non-empty and 4-byte aligned.
	if len(actVoicePairSuccessPCM) < 48000*4/2 || len(actVoicePairSuccessPCM)%4 != 0 {
		t.Fatalf("actVoicePairSuccessPCM invalid length: %d", len(actVoicePairSuccessPCM))
	}

	for _, bad := range []string{"", "-", "ABCDEF", "  "} {
		if pcm := activationAnnouncementPCM(bad); pcm != nil {
			t.Fatalf("non-numeric code %q returned %d bytes, want nil", bad, len(pcm))
		}
		if pcm := pairingPinPCM(bad); pcm != nil {
			t.Fatalf("non-numeric PIN %q returned %d bytes, want nil", bad, len(pcm))
		}
	}
}

func TestAnnounceActivationCodeAndPairingPINSpeakLatest(t *testing.T) {
	var gotCode string
	var gotPCM []byte
	actAnnounceHook = func(code string, pcm []byte) { gotCode, gotPCM = code, pcm }
	defer func() { actAnnounceHook = nil }()

	app := &ClovaApp{pendingActivationCode: "042197"}
	app.announceActivationCode(app.pendingActivationCode)
	if gotCode != "042197" || !bytes.Equal(gotPCM, activationAnnouncementPCM("042197")) {
		t.Fatalf("unexpected activation announce: code=%q len=%d", gotCode, len(gotPCM))
	}

	app.announcePairingPIN("654321")
	if gotCode != "654321" || !bytes.Equal(gotPCM, pairingPinPCM("654321")) {
		t.Fatalf("unexpected pairing PIN announce: code=%q len=%d", gotCode, len(gotPCM))
	}

	gotCode, gotPCM = "stale", nil
	app.pendingActivationCode = ""
	app.announceActivationCode(app.pendingActivationCode)
	if gotCode != "stale" || gotPCM != nil {
		t.Fatal("an activated device still played an activation voice")
	}
}

func TestActivationCodeIsForgottenOnceTheDeviceReachesTheServer(t *testing.T) {
	app := &ClovaApp{pendingActivationCode: "042197"}
	if !app.shouldReplayActivationCode() {
		t.Fatal("an unactivated device must replay the activation code when O is pressed")
	}
	app.markActivated()
	if app.shouldReplayActivationCode() {
		t.Fatal("O must open a session again once the device is activated")
	}
}

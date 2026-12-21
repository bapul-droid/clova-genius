package usb

import (
	"errors"
	"strings"
	"testing"
)

func TestDiagnoseBootModeCoversEveryCondition(t *testing.T) {
	cases := []struct {
		name string
		det  DetectedDevice
		err  error
		want BootCondition
	}{
		{"belum dicolok", DetectedDevice{State: StateDisconnected}, nil, CondNotDetected},
		{"mode normal/ADB", DetectedDevice{State: StateLegacyOrADB}, nil, CondNotDetected},
		{"boot mode, driver belum pasang", DetectedDevice{State: StateUBootNeedsDriver}, nil, CondDriverMissing},
		{"boot mode, driver sedang init", DetectedDevice{State: StateUBootInitializing}, nil, CondBootModeDetected},
		{"siap (U-Boot)", DetectedDevice{State: StateUBootReady}, nil, CondReady},
		{"siap (RAM Linux)", DetectedDevice{State: StateRAMLinuxRNDIS}, nil, CondReady},
		{"transfer gagal", DetectedDevice{State: StateUBootReady}, errors.New("BulkWrite timeout"), CondCommFailed},
	}
	for _, tc := range cases {
		got, guidance := DiagnoseBootMode(tc.det, tc.err)
		if got != tc.want {
			t.Errorf("%s: condition = %v, want %v", tc.name, got, tc.want)
		}
		if strings.TrimSpace(guidance) == "" {
			t.Errorf("%s: guidance is empty", tc.name)
		}
	}
}

func TestDiagnoseBootModeGuidanceMentionsTheCheckForThatCondition(t *testing.T) {
	checks := []struct {
		det     DetectedDevice
		err     error
		keyword string
	}{
		{DetectedDevice{State: StateUBootNeedsDriver}, nil, "Install Driver WinUSB"},
		{DetectedDevice{State: StateDisconnected}, nil, "Boot Mode"},
		{DetectedDevice{State: StateUBootReady}, errors.New("timeout"), "kabel"},
	}
	for _, c := range checks {
		_, guidance := DiagnoseBootMode(c.det, c.err)
		if !strings.Contains(guidance, c.keyword) {
			t.Errorf("guidance for %v missing %q: %s", c.det.State, c.keyword, guidance)
		}
	}
}

func TestDiagnoseBootModeDoesNotRequireHoldingMute(t *testing.T) {
	for _, st := range []DeviceState{StateDisconnected, StateLegacyOrADB} {
		_, guidance := DiagnoseBootMode(DetectedDevice{State: st}, nil)
		low := strings.ToLower(guidance)
		if strings.Contains(low, "tahan tombol mute") {
			t.Fatalf("guidance for %v must not instruct holding mute: %s", st, guidance)
		}
		if !strings.Contains(low, "tidak perlu menahan tombol mute") {
			t.Fatalf("guidance for %v should clarify no mute hold needed: %s", st, guidance)
		}
	}
}

func TestBulkTransferTimeoutProportional(t *testing.T) {
	if got := BulkTransferTimeoutMs(4096); got != 4000 {
		t.Fatalf("4 KiB bulk slice timeout = %d ms, want 4000 ms", got)
	}
	if got := BulkTransferTimeoutMs(512); got != 4000 {
		t.Fatalf("512 B bulk slice timeout = %d ms, want 4000 ms", got)
	}
	if got := BulkTransferTimeoutMs(65536); got != 15000 {
		t.Fatalf("64 KiB bulk transfer timeout = %d ms, want 15000 ms", got)
	}
}

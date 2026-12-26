package netcfg

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
)

func TestFindIPv4InInterfaces(t *testing.T) {
	snaps := []netIfaceSnapshot{
		{
			Name: "Ethernet",
			Addrs: []net.Addr{
				&net.IPNet{IP: net.IPv4(192, 168, 1, 10), Mask: net.CIDRMask(24, 32)},
			},
		},
		{
			Name:         "Ethernet 3",
			HardwareAddr: net.HardwareAddr{0x02, 0x43, 0x4c, 0x56, 0x00, 0x02},
			Addrs: []net.Addr{
				&net.IPNet{IP: net.IPv4(192, 168, 77, 2), Mask: net.CIDRMask(30, 32)},
			},
		},
	}

	ok, ifName := findIPv4InInterfaces(snaps, HostIP)
	if !ok || ifName != "Ethernet 3" {
		t.Fatalf("expected HostIP on Ethernet 3, got ok=%v name=%q", ok, ifName)
	}
	if ok, _ := findIPv4InInterfaces(snaps, "192.168.77.99"); ok {
		t.Fatalf("unexpected match for absent IP")
	}

	macIf, found := findMACInInterfaces(snaps, ExpectedMAC)
	if !found || macIf != "Ethernet 3" {
		t.Fatalf("expected MAC match on Ethernet 3, got found=%v name=%q", found, macIf)
	}
}

func TestAdapterValidationAndElevationDetection(t *testing.T) {
	if !isValidAdapterName("Ethernet 3") {
		t.Fatalf("valid adapter name rejected")
	}
	for _, bad := range []string{"", "   ", `Eth"3`, "Eth\n3", "Eth\r3"} {
		if isValidAdapterName(bad) {
			t.Fatalf("unsafe adapter name accepted: %q", bad)
		}
	}
	if !needsElevationOutput(errors.New("exit status 1"), "The requested operation requires elevation (Run as administrator).") {
		t.Fatalf("expected elevation detection to match English netsh error")
	}
	if needsElevationOutput(errors.New("exit status 1"), "The filename, directory name, or volume label syntax is incorrect.") {
		t.Fatalf("unexpected elevation detection on unrelated error")
	}
}

func TestWindowsRNDISUsesCreateNoWindowAndPreChecksIP(t *testing.T) {
	raw, err := os.ReadFile("rndis_windows.go")
	if err != nil {
		t.Fatalf("read rndis_windows.go: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "0x08000000") || !strings.Contains(s, "CreationFlags") {
		t.Fatalf("rndis_windows.go must set CREATE_NO_WINDOW (0x08000000)")
	}
	if !strings.Contains(s, "HasLocalIPv4(HostIP)") {
		t.Fatalf("rndis_windows.go must check HasLocalIPv4(HostIP) before calling netsh")
	}
	if !strings.Contains(s, "ShellExecuteExW") || !strings.Contains(s, `"runas"`) {
		t.Fatalf("rndis_windows.go must support on-demand runas elevation for netsh")
	}
}

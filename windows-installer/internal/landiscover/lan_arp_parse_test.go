package landiscover

import (
	"context"
	"encoding/binary"
	"net"
	"os"
	"strings"
	"testing"
)

func buildTestIPNetRow(ifIdx uint32, physLen uint32, mac [8]byte, ip [4]byte, rowType uint32) []byte {
	row := make([]byte, mibIPNetRowSize)
	binary.LittleEndian.PutUint32(row[0:4], ifIdx)
	binary.LittleEndian.PutUint32(row[4:8], physLen)
	copy(row[8:16], mac[:])
	copy(row[16:20], ip[:])
	binary.LittleEndian.PutUint32(row[20:24], rowType)
	return row
}

func TestParseWindowsIPNetTable(t *testing.T) {
	rows := [][]byte{
		// Dynamic valid Clova example row
		buildTestIPNetRow(3, 6, [8]byte{0xd4, 0x12, 0x43, 0x00, 0x11, 0x22}, [4]byte{192, 168, 1, 50}, 3),
		// Static valid router row
		buildTestIPNetRow(3, 6, [8]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x01}, [4]byte{192, 168, 1, 1}, 4),
		// Invalid type (MIB_IPNET_TYPE_INVALID = 2) -> skip
		buildTestIPNetRow(3, 6, [8]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc}, [4]byte{192, 168, 1, 40}, 2),
		// Broadcast MAC -> skip
		buildTestIPNetRow(3, 6, [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, [4]byte{192, 168, 1, 255}, 4),
		// Multicast MAC (01:00:5e:...) -> skip
		buildTestIPNetRow(3, 6, [8]byte{0x01, 0x00, 0x5e, 0x00, 0x00, 0xfb}, [4]byte{224, 0, 0, 251}, 4),
		// Zero MAC -> skip
		buildTestIPNetRow(3, 6, [8]byte{0, 0, 0, 0, 0, 0}, [4]byte{192, 168, 1, 51}, 3),
		// Wrong physLen -> skip
		buildTestIPNetRow(3, 0, [8]byte{0xd4, 0x12, 0x43, 0x00, 0x00, 0x01}, [4]byte{192, 168, 1, 52}, 3),
	}

	buf := make([]byte, 4+len(rows)*mibIPNetRowSize)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(rows)))
	for i, r := range rows {
		copy(buf[4+i*mibIPNetRowSize:], r)
	}

	got := parseWindowsIPNetTable(buf)
	if len(got) != 2 {
		t.Fatalf("expected 2 valid ARP rows, got %d: %v", len(got), got)
	}
	if got["192.168.1.50"] != "d4:12:43:00:11:22" {
		t.Fatalf("Clova IP MAC mismatch: got %q", got["192.168.1.50"])
	}
	if got["192.168.1.1"] != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("router IP MAC mismatch: got %q", got["192.168.1.1"])
	}

	// Truncated / empty buffers must never panic.
	if m := parseWindowsIPNetTable(nil); len(m) != 0 {
		t.Fatalf("expected empty map for nil buffer, got %v", m)
	}
	trunc := make([]byte, 12)
	binary.LittleEndian.PutUint32(trunc[0:4], 99)
	if m := parseWindowsIPNetTable(trunc); len(m) != 0 {
		t.Fatalf("expected empty map for truncated buffer, got %v", m)
	}
}

func TestWindowsARPUseNativeGetIpNetTableWithoutArpSubprocess(t *testing.T) {
	winSrc, err := os.ReadFile("lan_arp_windows.go")
	if err != nil {
		t.Fatalf("read lan_arp_windows.go: %v", err)
	}
	s := string(winSrc)
	if !strings.Contains(s, "GetIpNetTable") || !strings.Contains(s, "parseWindowsIPNetTable") {
		t.Fatalf("lan_arp_windows.go must use native GetIpNetTable")
	}
	if !strings.Contains(s, "var macBuf [8]byte") || !strings.Contains(s, "srcIPMapForSubnets()") {
		t.Fatalf("lan_arp_windows.go must use 8-byte SendARP MAC buffer and bind explicit SrcIP")
	}
	if strings.Contains(s, "exec.Command") || strings.Contains(s, `"arp"`) {
		t.Fatalf("lan_arp_windows.go must not spawn arp.exe")
	}
	lanSrc, err := os.ReadFile("lan.go")
	if err != nil {
		t.Fatalf("read lan.go: %v", err)
	}
	if strings.Contains(string(lanSrc), `exec.Command("arp"`) {
		t.Fatalf("lan.go must not spawn arp.exe on Windows")
	}
}

func TestSelectLANSubnetsAllowsWiFiRandomMACAndTracksSrcIP(t *testing.T) {
	randWiFiMAC, _ := net.ParseMAC("02:11:22:33:44:55")
	directMAC, _ := net.ParseMAC("02:aa:bb:cc:dd:ee")
	wslMAC, _ := net.ParseMAC("00:15:5d:78:2e:f1")
	rndisMAC, _ := net.ParseMAC("02:43:4c:56:00:02")

	subs := selectLANSubnets([]lanIfaceCandidate{
		{Name: "vEthernet (WSL (Hyper-V firewall))", Flags: net.FlagUp, MAC: wslMAC, Addrs: []net.IP{net.ParseIP("172.26.16.1")}},
		{Name: "Microsoft Wi-Fi Direct Virtual Adapter", Flags: net.FlagUp, MAC: directMAC, Addrs: []net.IP{net.ParseIP("192.168.137.1")}},
		{Name: "USB Ethernet/RNDIS Gadget", Flags: net.FlagUp, MAC: rndisMAC, Addrs: []net.IP{net.ParseIP("192.168.77.2")}},
		{Name: "Wi-Fi", Flags: net.FlagUp, MAC: randWiFiMAC, Addrs: []net.IP{net.ParseIP("192.168.1.42")}},
	})
	if len(subs) != 1 || subs[0].Prefix != "192.168.1." || subs[0].SrcIP.String() != "192.168.1.42" {
		t.Fatalf("expected physical Wi-Fi with randomized MAC to be selected with SrcIP, got %+v", subs)
	}
}

func TestScanLANForTargetDirectARPFastPathAndFallback(t *testing.T) {
	origPrefixes := localLANPrefixesFunc
	origARP := resolveSubnetARPFunc
	origHost := resolveHostARPFunc
	origSSH := probeSSHPortFunc
	origLastIP := lastDeviceIPForMACFunc
	defer func() {
		localLANPrefixesFunc = origPrefixes
		resolveSubnetARPFunc = origARP
		resolveHostARPFunc = origHost
		probeSSHPortFunc = origSSH
		lastDeviceIPForMACFunc = origLastIP
	}()

	const targetMAC = "d4:12:43:00:11:22"
	localLANPrefixesFunc = func() []string { return []string{"192.168.1."} }
	lastDeviceIPForMACFunc = func(mac string) string { return "192.168.1.50" }
	probeSSHPortFunc = func(ctx context.Context, ip string) (bool, string) { return false, "" }

	// Case 1: fast-path hits target directly without running full /24 sweep.
	sweepCalled := false
	resolveSubnetARPFunc = func(ctx context.Context, prefixes []string) (map[string]string, error) {
		sweepCalled = true
		return map[string]string{}, nil
	}
	resolveHostARPFunc = func(ctx context.Context, ip string) (string, bool) {
		if ip == "192.168.1.50" {
			return targetMAC, true
		}
		return "", false
	}
	hosts, err := ScanLANForTarget(context.Background(), targetMAC, nil)
	if err != nil {
		t.Fatalf("fast-path ScanLANForTarget error: %v", err)
	}
	if sweepCalled {
		t.Fatalf("expected direct SendARP fast-path to skip full /24 sweep")
	}
	if len(hosts) != 1 || hosts[0].IP != "192.168.1.50" || hosts[0].MAC != targetMAC {
		t.Fatalf("unexpected fast-path hosts: %+v", hosts)
	}

	// Case 2: DHCP IP changed -> fast-path misses, seamlessly falls back to /24 sweep.
	resolveHostARPFunc = func(ctx context.Context, ip string) (string, bool) { return "", false }
	resolveSubnetARPFunc = func(ctx context.Context, prefixes []string) (map[string]string, error) {
		sweepCalled = true
		return map[string]string{"192.168.1.88": targetMAC}, nil
	}
	hosts2, err := ScanLANForTarget(context.Background(), targetMAC, nil)
	if err != nil {
		t.Fatalf("fallback ScanLANForTarget error: %v", err)
	}
	if !sweepCalled || len(hosts2) != 1 || hosts2[0].IP != "192.168.1.88" {
		t.Fatalf("expected fallback /24 sweep to find moved host at 192.168.1.88, sweepCalled=%v hosts=%+v", sweepCalled, hosts2)
	}
}

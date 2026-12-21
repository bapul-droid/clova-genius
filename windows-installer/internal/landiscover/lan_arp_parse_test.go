package landiscover

import (
	"encoding/binary"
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

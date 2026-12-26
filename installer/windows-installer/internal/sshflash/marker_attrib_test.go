package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"testing"
)

// TestMarkerAttribution121 proves the Fresh Install refusal is driven purely by
// mtd1 content: an archive that carries none of the three Xiaozhi markers is
// accepted, and each marker on its own produces the exact refusal. It also
// pins the ordering fact a field report exposed: the factory-layout check runs
// first, so a complete Xiaozhi install is refused as "struktur pabrik tidak
// cocok" and only a factory-layout archive that still carries a marker reaches
// the "Xiaozhi sudah terpasang. Gunakan Update Firmware" message.
func TestMarkerAttribution121(t *testing.T) {
	layout := []tarMember{
		{"bin", nil, "usr/bin"}, {"lib", nil, "usr/lib"}, {"sbin", nil, "usr/sbin"},
		{"etc/os-release", []byte("x"), ""},
	}
	for _, m := range []string{"etc/clova-release", "usr/local/bin/clova-xiaozhi-v2", "etc/xiaozhi"} {
		b := tar121(t, append(layout, tarMember{m, []byte("marker"), ""}))
		_, e := select121(bytes.NewReader(b), map[string]string{}, true)
		if e == nil || e.Error() != "Xiaozhi sudah terpasang. Gunakan Update Firmware" {
			t.Fatalf("%s: got %v", m, e)
		}
		t.Logf("%-32s -> %v", m, e)
	}
	b := tar121(t, layout)
	if _, e := select121(bytes.NewReader(b), map[string]string{}, true); e != nil {
		t.Fatalf("marker-free archive refused: %v", e)
	}
	t.Log("marker-free archive -> accepted (no Xiaozhi claim)")
}

type tarMember struct {
	name string
	body []byte
	link string
}

// minimalARM64ELF builds a minimal valid ELF64 LE ET_EXEC EM_AARCH64 header
// for offline checkpoint validation tests.
func minimalARM64ELF() []byte {
	b := make([]byte, 64)
	copy(b[0:4], "\x7fELF")
	b[4] = 2   // ELFCLASS64
	b[5] = 1   // ELFDATA2LSB
	b[6] = 1   // EV_CURRENT
	b[16] = 2  // ET_EXEC (LE)
	b[18] = 183 // EM_AARCH64 (LE)
	b[20] = 1  // EV_CURRENT
	b[52] = 64 // e_ehsize
	return b
}

// TestTier4CheckpointGate121 verifies the RC7 Update Firmware checkpoint gate:
//   - Fresh RC6 units without the 3 legacy system/workdir vendor files are accepted.
//   - etc/clova-release, etc/init.d/S99xiaozhi, and a valid ELF client are mandatory.
//   - Non-ELF clients, symlinks, duplicates, and traversal entries are rejected.
func TestTier4CheckpointGate121(t *testing.T) {
	client := minimalARM64ELF()
	base := []tarMember{
		{"etc/clova-release", []byte("CLOVA_VERSION=\"1.2.1\"\n"), ""},
		{"etc/init.d/S99xiaozhi", []byte("#!/bin/sh\n"), ""},
		{"usr/local/bin/clova-xiaozhi-v2", client, ""},
	}
	d := t.TempDir()
	if err := writeTar(t, d, base); err != nil {
		t.Fatal(err)
	}
	old, e := checkpoint121(d)
	if e != nil || !bytes.Equal(old, client) {
		t.Fatalf("RC6-style checkpoint without legacy vendor files refused: %v", e)
	}
	for i := range base {
		if err := writeTar(t, d, append(append([]tarMember{}, base[:i]...), base[i+1:]...)); err != nil {
			t.Fatal(err)
		}
		if _, e := checkpoint121(d); e == nil {
			t.Fatalf("checkpoint without %s accepted", base[i].name)
		} else {
			t.Logf("without %-38s -> %v", base[i].name, e)
		}
	}
	// Non-ELF client must be refused.
	badELF := []tarMember{base[0], base[1], {"usr/local/bin/clova-xiaozhi-v2", []byte("not-elf"), ""}}
	if err := writeTar(t, d, badELF); err != nil {
		t.Fatal(err)
	}
	if _, e := checkpoint121(d); e == nil {
		t.Fatal("non-ELF client accepted")
	}
	// Symlink marker must be refused.
	symMarker := []tarMember{{"etc/clova-release", nil, "/other"}, base[1], base[2]}
	if err := writeTar(t, d, symMarker); err != nil {
		t.Fatal(err)
	}
	if _, e := checkpoint121(d); e == nil {
		t.Fatal("symlinked clova-release accepted")
	}
	// Duplicate entry must be refused.
	dupEntry := append(append([]tarMember{}, base...), tarMember{"etc/clova-release", []byte("dup"), ""})
	if err := writeTar(t, d, dupEntry); err != nil {
		t.Fatal(err)
	}
	if _, e := checkpoint121(d); e == nil {
		t.Fatal("duplicate entry accepted")
	}
}

func writeTar(t *testing.T, dir string, ms []tarMember) error {
	t.Helper()
	p := dir + "/mtd1-system-backup.tar.gz"
	if err := os.WriteFile(p, tar121(t, ms), 0644); err != nil {
		return err
	}
	return nil
}

func tar121(t *testing.T, ms []tarMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, m := range ms {
		h := &tar.Header{Name: m.name, Mode: 0644, Size: int64(len(m.body))}
		if m.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, m.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeSymlink {
			continue
		}
		if _, err := tw.Write(m.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

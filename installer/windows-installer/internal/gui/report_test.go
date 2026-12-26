package gui

import (
	"clova-xiaozhi-installer/internal/orchestrator"
	"clova-xiaozhi-installer/internal/sshflash"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportPrivate(t *testing.T) {
	d := t.TempDir()
	r := openReport(d)
	secret := "SECRET_VALUE password=guess SSID=X key=ABC 192.0.2.1 02:00:00:00:00:01 C:\\Users\\example 123456"
	r.start(orchestrator.ModeUpdateKeepConfig)
	r.event("[USB] " + secret)
	r.progress("Backup "+secret, 77)
	r.event("[AKTIVASI] " + secret)
	r.event("ERROR: " + secret + "\n[FAKE]")
	r.done(errors.New(secret + " UPDATE-SPACE Tersedia 9216 KiB pada mtd1. Perlu lebih dari 16384 KiB."))
	r.close()
	r = openReport(d)
	r.done(context.Canceled)
	r.done(nil)
	r.close()
	b, e := os.ReadFile(filepath.Join(d, "log.txt"))
	if e != nil {
		t.Fatal(e)
	}
	s := string(b)
	for _, word := range strings.Fields(secret + " FAKE") {
		if strings.Contains(s, word) {
			t.Fatal("raw input leaked")
		}
	}
	for _, want := range []string{"Update Firmware", "Backup 77%", "UPDATE-SPACE tersedia=9216 KiB batas=16384 KiB", "BATAL", "SELESAI OK"} {
		if !strings.Contains(s, want) {
			t.Fatal(want)
		}
	}
	if strings.Count(s, "SESI ") != 2 {
		t.Fatal("lost history")
	}
}
func TestReportFallback(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	n := filepath.Join(a, "log.txt")
	if e := os.WriteFile(n, []byte("unrelated"), 0600); e != nil {
		t.Fatal(e)
	}
	r := openReport(a, b)
	defer r.close()
	if !strings.Contains(r.hint(), filepath.Join(b, "log.txt")) {
		t.Fatal("fallback missing")
	}
	if s, _ := os.ReadFile(n); string(s) != "unrelated" {
		t.Fatal("overwrote another file")
	}
	u := openReport(a)
	u.done(errors.New("x"))
	if u.f != nil {
		t.Fatal("foreign file opened")
	}
}
func TestReportRotate(t *testing.T) {
	d := t.TempDir()
	n := filepath.Join(d, "log.txt")
	if e := os.WriteFile(n, []byte(banner+strings.Repeat("x", 524288)), 0600); e != nil {
		t.Fatal(e)
	}
	r := openReport(d)
	r.close()
	m, _ := filepath.Glob(filepath.Join(d, "log-*.txt"))
	if len(m) != 1 {
		t.Fatal("rotation")
	}
}
func TestReportCodes(t *testing.T) {
	for _, c := range strings.Fields("SPACE POSTSPACE WRITE ROLLBACK COMMIT SYNC CLEANUP UNMOUNT UPTODATE CHECKPOINT DF FILE LINK HASH STALE ATTACH DIR MOUNT CD STAGE METADATA CAPACITY POSTCAPACITY") {
		if reason("SSH UPDATE-"+c+" secret") != "UPDATE-"+c {
			t.Fatal(c)
		}
	}
	if got := reason("x UPDATE-POSTSPACE Sisa 3200 KiB pada mtd1 setelah staging. Perlu lebih dari 3844 KiB sebelum commit secret"); got != "UPDATE-POSTSPACE sisa=3200 KiB batas=3844 KiB" {
		t.Fatalf("postspace mismatch: %q", got)
	}
	d := t.TempDir()
	r := openReport(d)
	r.event("UPDATE-CAPACITY tersedia=15476 KiB perlu_awal=15004 KiB sisa_komit_min=3844 KiB staged=10912 KiB meta=496 KiB overhead=620 KiB gc=2976 KiB leb=124 KiB secret=DO_NOT_LEAK")
	r.event("UPDATE-POSTCAPACITY tersedia=4316 KiB sisa_komit_min=3844 KiB token=DO_NOT_LEAK")
	r.done(sshflash.ErrAlreadyUpToDate)
	r.close()
	raw, err := os.ReadFile(filepath.Join(d, "log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	if strings.Contains(out, "DO_NOT_LEAK") || strings.Contains(out, "GAGAL") || strings.Contains(out, "SELESAI OK") {
		t.Fatalf("unexpected leak or status in report: %s", out)
	}
	for _, want := range []string{
		"UPDATE-CAPACITY tersedia=15476 KiB perlu_awal=15004 KiB sisa_komit_min=3844 KiB staged=10912 KiB meta=496 KiB overhead=620 KiB gc=2976 KiB leb=124 KiB",
		"UPDATE-POSTCAPACITY tersedia=4316 KiB sisa_komit_min=3844 KiB",
		"UPDATE-UPTODATE",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("report missing %q:\n%s", want, out)
		}
	}
}

func TestReportUpdateReasonsAndNoLeak(t *testing.T) {
	cases := []struct {
		msg  string
		want string
	}{
		{"codec MP3 Windows gagal. Periksa Media Feature Pack", "CODEC"},
		{"decoder audio tidak tersedia", "CODEC"},
		{"hasil audio tidak sesuai 48 kHz stereo PCM 16-bit", "CODEC"},
		{"audio boot unit (legacyTone) tidak valid atau tidak sesuai profil", "CODEC"},
		{"SHA256 delta salah", "DELTA"},
		{"open C:\\Users\\alice\\client-v1.2.1.delta: missing", "DELTA"},
		{"SHA256 hasil rakit v1.0 tidak termasuk target yang diizinkan (deadbeef)", "TARGET"},
		{"SHA256 klien tidak cocok", "TARGET"},
		{"SHA256 klien target tidak diizinkan", "TARGET"},
		{"basis klien atau paket tidak kompatibel, update dibatalkan", "BASIS-KLIEN"},
		{"UPDATE-CHECKPOINT arsip checkpoint tidak aman C:\\Users\\alice", "UPDATE-CHECKPOINT"},
		{"checkpoint belum memenuhi syarat Tier 4", "CHECKPOINT-TIER4"},
		{"SHA256 fresh121.gz salah atau berkas hilang untuk migrasi v1.0", "PAKET-FRESH"},
		{"metadata tidak valid", "METADATA"},
		{"UPDATE-CAPACITY tersedia=15476 KiB perlu_awal=15004 KiB sisa_komit_min=3844 KiB staged=10912 KiB meta=496 KiB overhead=620 KiB gc=2976 KiB leb=124 KiB secret=X", "UPDATE-CAPACITY tersedia=15476 KiB perlu_awal=15004 KiB sisa_komit_min=3844 KiB staged=10912 KiB meta=496 KiB overhead=620 KiB gc=2976 KiB leb=124 KiB"},
		{"UPDATE-POSTCAPACITY tersedia=4316 KiB sisa_komit_min=3844 KiB secret=X", "UPDATE-POSTCAPACITY tersedia=4316 KiB sisa_komit_min=3844 KiB"},
		{"Gagal membaca kapasitas UBIFS", "KAPASITAS"},
		{"UPDATE-CHECKPOINT izin eksekusi microWakeWord tidak valid: opt/mww/bin/kws_stdin (mode=0644) alice", "UPDATE-MWW-IZIN"},
		{"UPDATE-CHECKPOINT microWakeWord tidak lengkap atau tidak valid: opt/mww/lib/libc.so.6 secret", "UPDATE-MWW"},
		{"UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: format JSON wakeword.json rusak", "UPDATE-MWW"},
		{"Genius: direktori konfigurasi tidak aman C:\\Users\\alice", "BUKTI-GENIUS"},
		{"audio boot tidak ditemukan dan fragmen audio klien Genius tidak valid: deadbeef", "BUKTI-GENIUS"},
		{"struktur pabrik tidak cocok: bin=reg", "STRUKTUR-PABRIK"},
	}
	for _, tc := range cases {
		got := reason(tc.msg)
		if got != tc.want {
			t.Errorf("reason(%q) = %q, want %q", tc.msg, got, tc.want)
		}
		if strings.Contains(got, "alice") || strings.Contains(got, "secret") || strings.Contains(got, "deadbeef") {
			t.Errorf("reason(%q) leaked raw detail: %q", tc.msg, got)
		}
	}
}

func TestReportNANDAuditReasonRedacted(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{"tidak ada nand-audit.txt di C:\\Users\\alice\\Rev2\\backups maupun di subfolder", "GAGAL ECC-NO-BASELINE"},
		{"backup itu milik perangkat lain (dump mtd2-ecc.bin tidak cocok; C:\\Users\\alice)", "GAGAL ECC-FOREIGN-BACKUP"},
		{"kerusakan di backup C:\\Users\\alice berbeda dari perangkat sekarang: blok baru", "GAGAL ECC-MISMATCH"},
		{"alasan lain C:\\Users\\alice", "GAGAL ECC"},
	}
	for _, tc := range cases {
		d := t.TempDir()
		r := openReport(d)
		wrapped := fmt.Errorf("operasi tulis diblokir oleh audit NAND: %w", &sshflash.NANDAuditError{
			Detail:      "Audit NAND mtd1 menemukan 1 blok dengan error ECC",
			ProofReason: tc.reason,
		})
		r.done(wrapped)
		r.close()
		raw, err := os.ReadFile(filepath.Join(d, "log.txt"))
		if err != nil {
			t.Fatal(err)
		}
		out := string(raw)
		if !strings.Contains(out, tc.want) {
			t.Fatalf("expected %q in log.txt, got:\n%s", tc.want, out)
		}
		if strings.Contains(out, "alice") || strings.Contains(out, "C:\\") {
			t.Fatalf("path/user leaked in log.txt:\n%s", out)
		}
	}
}

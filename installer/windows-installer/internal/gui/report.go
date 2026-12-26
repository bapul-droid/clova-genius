package gui

import (
	"clova-xiaozhi-installer/internal/edition"
	"clova-xiaozhi-installer/internal/orchestrator"
	"clova-xiaozhi-installer/internal/sshflash"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Used only on the GUI thread. Never persist untrusted messages or user fields.
type supportReport struct {
	f    *os.File
	last string
}

const banner = "Clova | laporan otomatis 01\r\n"

func openReport(dirs ...string) *supportReport {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		name := filepath.Join(dir, "log.txt")
		f, e := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			if _, e = io.WriteString(f, banner); e != nil {
				f.Close()
				continue
			}
		} else {
			st, err := os.Lstat(name)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			f, e = os.OpenFile(name, os.O_RDWR|os.O_APPEND, 0600)
			if e != nil {
				continue
			}
			data := make([]byte, len(banner))
			_, e = io.ReadFull(f, data)
			if e != nil || string(data) != banner {
				f.Close()
				continue
			}
			if st.Size() > 512*1024 {
				f.Close()
				if os.Rename(name, filepath.Join(dir, fmt.Sprintf("log-%d.txt", time.Now().UnixNano()))) != nil {
					continue
				}
				return openReport(dirs...)
			}
		}
		r := &supportReport{f: f}
		r.record("SESI " + edition.Name)
		if r.f != nil {
			return r
		}
	}
	return &supportReport{}
}
func newReport() *supportReport {
	exe, err := os.Executable()
	if err == nil {
		if r := openReport(filepath.Dir(exe)); r.f != nil {
			return r
		}
	}
	if d, e := os.UserCacheDir(); e == nil {
		d = filepath.Join(d, "ClovaXiaozhiInstaller")
		if os.MkdirAll(d, 0700) == nil {
			return openReport(d)
		}
	}
	return &supportReport{}
}
func (r *supportReport) close() {
	if r != nil && r.f != nil {
		r.f.Close()
		r.f = nil
	}
}
func (r *supportReport) hint() string {
	if r == nil || r.f == nil {
		return "Log otomatis tidak tersedia. Periksa izin folder atau ruang disk."
	}
	return "Log untuk dibagikan: " + r.f.Name()
}
func (r *supportReport) record(s string) {
	if r == nil || r.f == nil || s == "" || r.last == s {
		return
	}
	if _, e := fmt.Fprintf(r.f, "%s | %s\r\n", time.Now().Format("2006-01-02 15:04:05"), s); e != nil {
		r.close()
		return
	}
	r.last = s
}
func (r *supportReport) start(m orchestrator.OperationMode) {
	name := map[orchestrator.OperationMode]string{
		orchestrator.ModeFreshInstall: "Fresh Install", orchestrator.ModeUpdateKeepConfig: "Update Firmware",
		orchestrator.ModeConfigureOnly: "Konfigurasi", orchestrator.ModeRestoreBackup: "Restore",
		orchestrator.ModeBackupOnly: "Backup", orchestrator.ModeTestRAMBootOnly: "RAM Boot",
		orchestrator.ModeSSHAccess: "Akses SSH"}[m]
	r.record("MULAI " + name)
}
func (r *supportReport) progress(stage string, pct int) {
	if pct < 0 || pct > 100 {
		return
	}
	switch stage {
	case "Verifikasi Paket", "Jaringan RNDIS", "Koneksi SSH", "Test RAM Boot", "Verifikasi Hardware", "Audit NAND", "Tier 4", "Fresh", "Konfigurasi", "Akses SSH", "Menunggu U-Boot", "Inisialisasi WinUSB", "Menunggu Replug", "Verifikasi SHA256", "Selesai", "Restore":
	default:
		switch {
		case strings.HasPrefix(stage, "Backup"):
			stage = "Backup"
		case strings.HasPrefix(stage, "RAM Boot"):
			stage = "RAM Boot"
		default:
			stage = "Operasi"
		}
	}
	r.record(fmt.Sprintf("TAHAP %s %d%%", stage, pct))
}

var (
	spaceRE     = regexp.MustCompile(`UPDATE-SPACE Tersedia ([0-9]{1,7}) KiB pada mtd1[.] Perlu lebih dari ([0-9]{1,7}) KiB`)
	postSpaceRE = regexp.MustCompile(`UPDATE-POSTSPACE Sisa ([0-9]{1,7}) KiB pada mtd1 setelah staging[.] Perlu lebih dari ([0-9]{1,7}) KiB`)
	capacityRE  = regexp.MustCompile(`UPDATE-CAPACITY tersedia=([0-9]{1,6}) KiB perlu_awal=([0-9]{1,6}) KiB sisa_komit_min=([0-9]{1,6}) KiB staged=([0-9]{1,6}) KiB meta=([0-9]{1,6}) KiB overhead=([0-9]{1,6}) KiB gc=([0-9]{1,6}) KiB leb=([0-9]{1,4}) KiB`)
	postCapRE   = regexp.MustCompile(`UPDATE-POSTCAPACITY tersedia=([0-9]{1,6}) KiB sisa_komit_min=([0-9]{1,6}) KiB`)
)

func reason(msg string) string {
	if m := spaceRE.FindStringSubmatch(msg); m != nil {
		return "UPDATE-SPACE tersedia=" + m[1] + " KiB batas=" + m[2] + " KiB"
	}
	if m := postSpaceRE.FindStringSubmatch(msg); m != nil {
		return "UPDATE-POSTSPACE sisa=" + m[1] + " KiB batas=" + m[2] + " KiB"
	}
	if m := capacityRE.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("UPDATE-CAPACITY tersedia=%s KiB perlu_awal=%s KiB sisa_komit_min=%s KiB staged=%s KiB meta=%s KiB overhead=%s KiB gc=%s KiB leb=%s KiB", m[1], m[2], m[3], m[4], m[5], m[6], m[7], m[8])
	}
	if m := postCapRE.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("UPDATE-POSTCAPACITY tersedia=%s KiB sisa_komit_min=%s KiB", m[1], m[2])
	}
	s := strings.ToLower(msg)
	if strings.Contains(s, "izin eksekusi microwakeword") {
		return "UPDATE-MWW-IZIN"
	}
	if strings.Contains(s, "microwakeword") {
		return "UPDATE-MWW"
	}
	for _, code := range strings.Fields("SPACE POSTSPACE CAPACITY POSTCAPACITY WRITE ROLLBACK COMMIT SYNC CLEANUP UNMOUNT UPTODATE CHECKPOINT METADATA DF LINK FILE HASH STALE ATTACH DIR MOUNT CD STAGE") {
		if strings.Contains(msg, "UPDATE-"+code+" ") || strings.HasSuffix(msg, "UPDATE-"+code) {
			return "UPDATE-" + code
		}
	}
	for _, p := range [][2]string{
		{"genius: direktori konfigurasi", "BUKTI-GENIUS"}, {"fragmen audio klien genius", "BUKTI-GENIUS"}, {"mniroy: direktori konfigurasi", "BUKTI-MNIROY"},
		{"codec mp3", "CODEC"}, {"decoder audio", "CODEC"}, {"hasil dekode", "CODEC"}, {"hasil audio", "CODEC"}, {"format audio windows", "CODEC"}, {"audio boot unit", "CODEC"},
		{"target tidak diizinkan", "TARGET"}, {"termasuk target", "TARGET"}, {"sha256 klien tidak cocok", "TARGET"}, {"sha256 klien target", "TARGET"},
		{"client-v1.2.1.delta", "DELTA"}, {"sha256 delta", "DELTA"}, {"delta salah", "DELTA"},
		{"basis klien", "BASIS-KLIEN"}, {"fragmen audio", "BASIS-KLIEN"},
		{"fresh121.gz", "PAKET-FRESH"}, {"aset .welcome", "PAKET-FRESH"}, {"metadata tidak valid", "METADATA"},
		{"syarat tier 4", "CHECKPOINT-TIER4"}, {"duplikat klien", "CHECKPOINT"}, {"struktur pabrik", "STRUKTUR-PABRIK"}, {"konflik sumber", "KONFLIK-SUMBER"},
		{"kapasitas ubifs", "KAPASITAS"},
		{"glibc", "ABI"}, {"vermagic", "MODUL-KERNEL"}, {"ecc", "ECC"}, {"sha256", "SHA256"}, {"no space left", "DISK-PENUH"}, {"permission denied", "IZIN"}, {"timeout", "TIMEOUT"}, {"eof", "EOF"}, {"ssh gagal (exit=1,", "SSH-EXIT-1"}, {"ssh", "SSH"}, {"rndis", "RNDIS"}, {"usb", "USB"}, {"backup", "BACKUP"}, {"checkpoint", "CHECKPOINT"}, {"wi-fi", "WIFI"}, {"lan", "LAN"},
	} {
		if strings.Contains(s, p[0]) {
			return p[1]
		}
	}
	return "LAINNYA"
}
func (r *supportReport) event(s string) {
	switch {
	case strings.HasPrefix(s, "UPDATE-CAPACITY "):
		if m := capacityRE.FindStringSubmatch(s); m != nil {
			r.record(fmt.Sprintf("UPDATE-CAPACITY tersedia=%s KiB perlu_awal=%s KiB sisa_komit_min=%s KiB staged=%s KiB meta=%s KiB overhead=%s KiB gc=%s KiB leb=%s KiB", m[1], m[2], m[3], m[4], m[5], m[6], m[7], m[8]))
		} else {
			r.record("UPDATE-CAPACITY")
		}
	case strings.HasPrefix(s, "UPDATE-POSTCAPACITY "):
		if m := postCapRE.FindStringSubmatch(s); m != nil {
			r.record(fmt.Sprintf("UPDATE-POSTCAPACITY tersedia=%s KiB sisa_komit_min=%s KiB", m[1], m[2]))
		} else {
			r.record("UPDATE-POSTCAPACITY")
		}
	case strings.Contains(s, "UPDATE-UPTODATE"):
		r.record("UPDATE-UPTODATE")
	case strings.HasPrefix(s, "[CHECKPOINT]"):
		r.record("CHECKPOINT")
	case strings.HasPrefix(s, "[LAN] Memulai"):
		r.record("MULAI Deteksi LAN")
	case strings.HasPrefix(s, "[STATUS] Memeriksa"):
		r.record("MULAI Status LAN")
	case strings.HasPrefix(s, "[NAND-ECC]") && strings.Contains(s, "ECC-FAIL"):
		r.record("PERINGATAN ECC-FAIL")
	case strings.HasPrefix(s, "[NAND]"):
		r.record("AUDIT NAND")
	case strings.HasPrefix(s, "[BATAL]"):
		r.record("BATAL")
	case strings.HasPrefix(s, "ERROR:"):
		r.record("GAGAL " + reason(s))
	case strings.HasPrefix(s, "[USB]"):
		r.record("USB")
	}
}
func nandAuditReason(ne *sshflash.NANDAuditError) string {
	if ne == nil {
		return "ECC"
	}
	p := strings.ToLower(ne.ProofReason)
	switch {
	case strings.Contains(p, "tidak ada nand-audit.txt"),
		strings.Contains(p, "masih kosong"),
		strings.Contains(p, "tidak ada folder backup"):
		return "ECC-NO-BASELINE"
	case strings.Contains(p, "milik perangkat lain"):
		return "ECC-FOREIGN-BACKUP"
	case strings.Contains(p, "berbeda dari perangkat sekarang"):
		return "ECC-MISMATCH"
	default:
		return "ECC"
	}
}

func (r *supportReport) done(err error) {
	var nandErr *sshflash.NANDAuditError
	switch {
	case errors.Is(err, context.Canceled):
		r.record("BATAL")
	case errors.Is(err, sshflash.ErrAlreadyUpToDate):
		r.record("UPDATE-UPTODATE")
	case errors.As(err, &nandErr):
		r.record("GAGAL " + nandAuditReason(nandErr))
	case err != nil:
		r.record("GAGAL " + reason(err.Error()))
	default:
		r.record("SELESAI OK")
	}
}

package sshflash

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Pinned SHA-256 checksums for Universal RC8.1 Public LAB runtime binaries.
	RC81Version        = "1.2.1-rc8.1"
	RC81Edition        = "universal-rc8.1-public"
	RC81ClientSHA256   = "458d2054d825f8e708a4b91033d97d50c19adbf1f9da68f68f9638301e7a8286"
	RC81ReleaseSHA256  = "98793fd4799c9c700806557702737055814e3f8c246afa5a42c03f45e131b7e3"
	RC81WebIntelSHA256 = "1db33dc9a839f172d01ad44bde205c8c721147bece5a5118ec485d651d543375"

	rc81PublicDirName = "rc81-public"
	rc81ManifestName  = "rc81-manifest.json"

	rc81ClientDest   = "usr/local/bin/clova-xiaozhi-v2"
	rc81ReleaseDest  = "etc/clova-release"
	rc81WebIntelDest = "usr/local/bin/clova-web-rust"
	rc81ConfigDest   = "etc/xiaozhi/config.json"
)

type rc81ManifestFile struct {
	Src      string `json:"src"`
	Dest     string `json:"dest"`
	Mode     int64  `json:"mode"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	ELF      bool   `json:"elf"`
	Optional bool   `json:"optional"`
}

type rc81Manifest struct {
	Version string             `json:"version"`
	Edition string             `json:"edition"`
	Files   []rc81ManifestFile `json:"files"`
}

type rc81LoadedFile struct {
	Src      string
	Dest     string
	Mode     int64
	Data     []byte
	SHA256   string
	Optional bool
}

type rc81Overlay struct {
	Dir             string
	Manifest        rc81Manifest
	WebIntelEnabled bool
	Client          rc81LoadedFile
	Release         rc81LoadedFile
	WebIntel        *rc81LoadedFile
}

func rc81PinnedSHA(dest string) (string, bool) {
	switch dest {
	case rc81ClientDest:
		return RC81ClientSHA256, true
	case rc81ReleaseDest:
		return RC81ReleaseSHA256, true
	case rc81WebIntelDest:
		return RC81WebIntelSHA256, true
	default:
		return "", false
	}
}

func verifyRC81AArch64ELF(name string, data []byte) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("RC81-ELF berkas %s bukan ELF valid: %w", name, err)
	}
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != elf.EM_AARCH64 {
		return fmt.Errorf("RC81-ELF arsitektur %s tidak sesuai ELF64 AArch64 (class=%v data=%v machine=%v)", name, f.Class, f.Data, f.Machine)
	}
	return nil
}

// loadRC81PublicOverlay loads and verifies the Universal RC8.1 Public overlay
// located at <fwDir>/rc81-public/. Returns (nil, nil) if the overlay directory
// does not exist (preserving compatibility with legacy unit tests).
func loadRC81PublicOverlay(fwDir string, webIntelEnabled bool) (*rc81Overlay, error) {
	if strings.TrimSpace(fwDir) == "" {
		return nil, nil
	}
	ovDir := filepath.Join(fwDir, rc81PublicDirName)
	manifestPath := filepath.Join(ovDir, rc81ManifestName)
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("RC81-MANIFEST gagal membaca %s: %w", manifestPath, err)
	}
	var mf rc81Manifest
	if err := json.Unmarshal(rawManifest, &mf); err != nil {
		return nil, fmt.Errorf("RC81-MANIFEST format JSON tidak valid: %w", err)
	}
	if mf.Version != RC81Version || mf.Edition != RC81Edition {
		return nil, fmt.Errorf("RC81-MANIFEST versi/edisi tidak cocok (got %q/%q)", mf.Version, mf.Edition)
	}

	ov := &rc81Overlay{
		Dir:             ovDir,
		Manifest:        mf,
		WebIntelEnabled: webIntelEnabled,
	}
	var hasClient, hasRelease bool

	for _, entry := range mf.Files {
		pinned, ok := rc81PinnedSHA(entry.Dest)
		if !ok {
			return nil, fmt.Errorf("RC81-MANIFEST target berkas tidak diizinkan: %s", entry.Dest)
		}
		if entry.SHA256 != pinned {
			return nil, fmt.Errorf("RC81-HASH manifest sha256 %s tidak cocok dengan pin RC8.1", entry.Dest)
		}
		if entry.Optional && !webIntelEnabled {
			continue
		}
		srcPath := filepath.Join(ovDir, filepath.Base(entry.Src))
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return nil, fmt.Errorf("RC81-FILE gagal membaca %s: %w", entry.Src, err)
		}
		if int64(len(data)) != entry.Size {
			return nil, fmt.Errorf("RC81-SIZE ukuran %s tidak cocok (got=%d want=%d)", entry.Src, len(data), entry.Size)
		}
		gotSHA := digest121(data)
		if gotSHA != pinned {
			return nil, fmt.Errorf("RC81-HASH checksum %s tidak cocok (got=%s want=%s)", entry.Src, gotSHA, pinned)
		}
		if entry.ELF {
			if err := verifyRC81AArch64ELF(entry.Src, data); err != nil {
				return nil, err
			}
		}
		loaded := rc81LoadedFile{
			Src:      entry.Src,
			Dest:     entry.Dest,
			Mode:     entry.Mode,
			Data:     data,
			SHA256:   gotSHA,
			Optional: entry.Optional,
		}
		switch entry.Dest {
		case rc81ClientDest:
			ov.Client = loaded
			hasClient = true
		case rc81ReleaseDest:
			ov.Release = loaded
			hasRelease = true
		case rc81WebIntelDest:
			cp := loaded
			ov.WebIntel = &cp
		}
	}

	if !hasClient || !hasRelease {
		return nil, fmt.Errorf("RC81-MANIFEST berkas wajib client/release tidak lengkap")
	}
	if webIntelEnabled && ov.WebIntel == nil {
		return nil, fmt.Errorf("RC81-MANIFEST binary Web Intelligence diminta tetapi tidak tersedia di manifest")
	}
	return ov, nil
}

// applyRC81PublicToImage overlays the verified Universal RC8.1 Public runtime
// onto the Fresh Install image before ABI validation and streaming.
func applyRC81PublicToImage(fwDir string, m *image121, webIntelEnabled bool) error {
	ov, err := loadRC81PublicOverlay(fwDir, webIntelEnabled)
	if err != nil {
		return err
	}
	if ov == nil {
		return nil
	}
	m.add(ov.Client.Dest, ov.Client.Data, ov.Client.Mode)
	m.add(ov.Release.Dest, ov.Release.Data, ov.Release.Mode)
	if webIntelEnabled && ov.WebIntel != nil {
		m.add(ov.WebIntel.Dest, ov.WebIntel.Data, ov.WebIntel.Mode)
	} else {
		delete(m.files, rc81WebIntelDest)
		delete(m.modes, rc81WebIntelDest)
	}
	return nil
}

// mergeRC81WebIntelConfigJSON updates only the web_intel_enabled flag in an
// existing etc/xiaozhi/config.json while preserving all user settings.
func mergeRC81WebIntelConfigJSON(existing []byte, webIntelEnabled bool) ([]byte, error) {
	doc := map[string]any{}
	trimmed := bytes.TrimSpace(existing)
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &doc); err != nil {
			return nil, fmt.Errorf("RC81-CONFIG format etc/xiaozhi/config.json rusak: %w", err)
		}
	}
	doc["web_intel_enabled"] = webIntelEnabled
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// calcRC81UpdateSpace calculates UBIFS staging and pre-commit LEB requirements
// for all RC8.1 staged files (client, release, config.json, and optional clova-web-rust).
func calcRC81UpdateSpace(ov *rc81Overlay, configBytes int) (updateSpacePlan, error) {
	if ov == nil || len(ov.Client.Data) == 0 || len(ov.Release.Data) == 0 || configBytes <= 0 {
		return updateSpacePlan{}, fmt.Errorf("UPDATE-STAGE ukuran staging RC8.1 tidak valid")
	}
	sizes := []int{len(ov.Client.Data), len(ov.Release.Data), configBytes}
	if ov.WebIntelEnabled && ov.WebIntel != nil {
		sizes = append(sizes, len(ov.WebIntel.Data))
	}

	clientLEBs := ceilDivInt(len(ov.Client.Data), ubifsLEBBytes)
	releaseLEBs := ceilDivInt(len(ov.Release.Data), ubifsLEBBytes)
	stagedDataLEBs := 0
	dataNodes := 0
	for _, sz := range sizes {
		stagedDataLEBs += ceilDivInt(sz, ubifsLEBBytes)
		dataNodes += ceilDivInt(sz, ubifsBlockBytes)
	}

	stagedMetaLEBs := ceilDivInt(dataNodes*ubifsDataNodeHdrBytes+ubifsStageMetaBytes*len(sizes), ubifsLEBBytes)
	overheadLEBs := ceilDivInt(stagedDataLEBs, 20)
	if overheadLEBs < ubifsMinOverheadLEBs {
		overheadLEBs = ubifsMinOverheadLEBs
	}

	preLEBs := stagedDataLEBs + stagedMetaLEBs + ubifsCommitMetaLEBs + overheadLEBs + ubifsGCReserveLEBs
	postLEBs := ubifsCommitMetaLEBs + overheadLEBs + ubifsGCReserveLEBs

	return updateSpacePlan{
		LEBKiB:          ubifsLEBKiB,
		ClientLEBs:      clientLEBs,
		ReleaseLEBs:     releaseLEBs,
		StagedDataKiB:   stagedDataLEBs * ubifsLEBKiB,
		StagedMetaKiB:   stagedMetaLEBs * ubifsLEBKiB,
		CommitMetaKiB:   ubifsCommitMetaLEBs * ubifsLEBKiB,
		OverheadKiB:     overheadLEBs * ubifsLEBKiB,
		GCReserveKiB:    ubifsGCReserveLEBs * ubifsLEBKiB,
		PreStageMinKiB:  preLEBs * ubifsLEBKiB,
		PostStageMinKiB: postLEBs * ubifsLEBKiB,
	}, nil
}

func rc81UpdatePreflightScript(oldHash string, plan updateSpacePlan) string {
	return fmt.Sprintf(`
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
umount /mnt/sys 2>/dev/null || true
ubidetach -m 1 2>/dev/null || true
ubiattach -m 1 || fail ATTACH "Gagal menghubungkan UBI mtd1"
mkdir -p /mnt/sys || fail DIR "Tidak dapat membuat titik mount"
mount -t ubifs /dev/ubi0_0 /mnt/sys || fail MOUNT "Gagal memasang UBIFS"
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
for p in usr usr/local usr/local/bin etc usr/local/bin/clova-xiaozhi-v2 etc/clova-release usr/local/bin/clova-web-rust etc/xiaozhi/config.json; do
 test ! -L "$p" || fail LINK "Tautan tidak diizinkan: $p"
done
for p in etc/clova-release usr/local/bin/clova-xiaozhi-v2; do
 test -f "$p" || fail FILE "Berkas hilang atau bukan berkas biasa: $p"
done
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS tidak dikenali";; esac
test "$free" -gt %d || fail SPACE "Tersedia $free KiB pada mtd1. Perlu lebih dari %d KiB. Update dihentikan sebelum penggantian berkas."
echo "UPDATE-CAPACITY tersedia=$free KiB perlu_awal=%d KiB sisa_komit_min=%d KiB staged=%d KiB meta=%d KiB overhead=%d KiB gc=%d KiB leb=%d KiB"
echo '%s  usr/local/bin/clova-xiaozhi-v2' | sha256sum -c - || fail HASH "Klien aktif berbeda dari checkpoint"
if test -e .update121 || test -L .update121; then fail STALE "Direktori .update121 sudah ada. Pertahankan checkpoint dan periksa sesi sebelumnya."; fi
mkdir -m 700 .update121 || fail STAGE "Gagal membuat direktori kerja"
`,
		plan.PreStageMinKiB, plan.PreStageMinKiB,
		plan.PreStageMinKiB, plan.PostStageMinKiB,
		plan.StagedDataKiB, plan.StagedMetaKiB+plan.CommitMetaKiB,
		plan.OverheadKiB, plan.GCReserveKiB, plan.LEBKiB,
		oldHash,
	)
}

func rc81PostStageCheckScript(postStageMinKiB int, webIntelEnabled bool) string {
	stagedList := ".update121/client .update121/release .update121/config.json"
	if webIntelEnabled {
		stagedList += " .update121/webintel"
	}
	return fmt.Sprintf(`
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
test -d .update121 && test ! -L .update121 || fail STAGE "Direktori kerja .update121 tidak valid"
for p in %s; do
 test ! -L "$p" || fail LINK "Tautan tidak diizinkan: $p"
 test -f "$p" || fail FILE "Berkas staging hilang atau bukan berkas biasa: $p"
done
sync || fail SYNC "Gagal sinkronisasi berkas staging sebelum pemeriksaan ruang"
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS setelah staging"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df setelah staging"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS setelah staging tidak dikenali";; esac
test "$free" -gt %d || fail POSTSPACE "Sisa $free KiB pada mtd1 setelah staging. Perlu lebih dari %d KiB sebelum commit. Update dihentikan sebelum penggantian berkas."
echo "UPDATE-POSTCAPACITY tersedia=$free KiB sisa_komit_min=%d KiB"
`, stagedList, postStageMinKiB, postStageMinKiB, postStageMinKiB)
}

// rc81CommitScript builds the atomic commit + full rollback script for RC8.1 Public.
// rootDir defaults to "/mnt/sys" in production and may be overridden in offline simulation tests.
func rc81CommitScript(rootDir, clientSHA, releaseSHA, configSHA, webIntelSHA string, webIntelEnabled bool) string {
	if rootDir == "" {
		rootDir = "/mnt/sys"
	}
	webVerify := ""
	webAction := `rm -f usr/local/bin/clova-web-rust || rollback_all "Gagal menghapus binary Web Intelligence (mode OFF)"`
	if webIntelEnabled {
		webVerify = fmt.Sprintf("echo '%s  .update121/webintel' | sha256sum -c - || fail HASH \"Checksum berkas staging webintel tidak cocok\"\n", webIntelSHA)
		webAction = `mv -f .update121/webintel usr/local/bin/clova-web-rust || rollback_all "Gagal memasang binary Web Intelligence"`
	}
	return fmt.Sprintf(`
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd '%s' || fail CD "Tidak dapat masuk ke volume"
echo '%s  .update121/client' | sha256sum -c - || fail HASH "Checksum berkas staging client tidak cocok"
echo '%s  .update121/release' | sha256sum -c - || fail HASH "Checksum berkas staging release tidak cocok"
echo '%s  .update121/config.json' | sha256sum -c - || fail HASH "Checksum berkas staging config.json tidak cocok"
%ssync || fail SYNC "Gagal sinkronisasi staging sebelum commit"

ln usr/local/bin/clova-xiaozhi-v2 .update121/old_client || fail STAGE "Gagal membuat tautan rollback client lama"
ln etc/clova-release .update121/old_release || fail STAGE "Gagal membuat tautan rollback release lama"
if test -f etc/xiaozhi/config.json; then
 ln etc/xiaozhi/config.json .update121/old_config || fail STAGE "Gagal membuat tautan rollback config lama"
fi
if test -f usr/local/bin/clova-web-rust; then
 ln usr/local/bin/clova-web-rust .update121/old_webintel || fail STAGE "Gagal membuat tautan rollback webintel lama"
fi

rollback_all() {
 reason="$1"
 rb_ok=1
 if test -f .update121/old_client; then mv -f .update121/old_client usr/local/bin/clova-xiaozhi-v2 || rb_ok=0; fi
 if test -f .update121/old_release; then mv -f .update121/old_release etc/clova-release || rb_ok=0; fi
 if test -f .update121/old_config; then mv -f .update121/old_config etc/xiaozhi/config.json || rb_ok=0; fi
 if test -f .update121/old_webintel; then
  mv -f .update121/old_webintel usr/local/bin/clova-web-rust || rb_ok=0
 else
  rm -f usr/local/bin/clova-web-rust || true
 fi
 sync || rb_ok=0
 if test "$rb_ok" -eq 1; then
  fail COMMIT "$reason; seluruh berkas lama dipulihkan."
 fi
 fail ROLLBACK "$reason dan rollback gagal. Pertahankan .update121 dan gunakan Restore Firmware dari Backup."
}

mkdir -p etc/xiaozhi || rollback_all "Gagal menyiapkan direktori etc/xiaozhi"
mv -f .update121/client usr/local/bin/clova-xiaozhi-v2 || rollback_all "Gagal memindahkan klien RC8.1"
mv -f .update121/release etc/clova-release || rollback_all "Gagal memasang metadata release RC8.1"
%s
test ! -d etc/xiaozhi/config.json || rollback_all "Target etc/xiaozhi/config.json bukan berkas biasa"
mv -f .update121/config.json etc/xiaozhi/config.json || rollback_all "Gagal memasang config.json"

rm -f .update121/old_client .update121/old_release .update121/old_config .update121/old_webintel || { sync || true; fail CLEANUP "Update RC8.1 terpasang, tetapi gagal menghapus tautan rollback."; }
sync || fail SYNC "Update RC8.1 terpasang, tetapi gagal sinkronisasi UBIFS setelah commit."
`, rootDir, clientSHA, releaseSHA, configSHA, webVerify, webAction)
}

const cleanupStagingScriptRC81 = `
set -e
cd /mnt/sys
test -d .update121 && test ! -L .update121 || exit 1
for f in old_client old_release old_config old_webintel; do
 test ! -e ".update121/$f" && test ! -L ".update121/$f" || exit 1
done
rm -f .update121/client .update121/release .update121/webintel .update121/config.json
rmdir .update121
`

func (c *Client) updateRC81Public(ov *rc81Overlay, cpInfo checkpointInfo121, cfg UserConfig, prog ProgressFunc, logFn LogFunc) error {
	oldHash := digest121(cpInfo.client)
	if cpInfo.hasStaleUpdateDir {
		return fmt.Errorf("UPDATE-STALE ditemukan sisa direktori .update121 pada checkpoint; pertahankan checkpoint dan periksa sesi sebelumnya (tidak ada berkas yang ditulis dan tidak ada reboot)")
	}

	// Build fallback config.json (overridden with live /mnt/sys/etc/xiaozhi/config.json once mounted).
	fallbackCfg, err := BuildConfigJSON(cfg)
	if err != nil {
		return err
	}
	updatedCfg, err := mergeRC81WebIntelConfigJSON(fallbackCfg, cfg.WebIntelEnabled)
	if err != nil {
		return err
	}
	updatedCfgSHA := digest121(updatedCfg)

	plan, err := calcRC81UpdateSpace(ov, len(updatedCfg))
	if err != nil {
		return err
	}
	if prog != nil {
		prog("Tier 4", 25, "Payload RC8.1 Public terverifikasi. Menyiapkan pembaruan.")
	}
	if logFn != nil {
		modeStr := "OFF (bawaan)"
		if cfg.WebIntelEnabled {
			modeStr = "ON (opt-in)"
		}
		logFn(fmt.Sprintf("[UPDATE] RC8.1 Public overlay terverifikasi: client=%s... release=%s... web_intel=%s",
			ov.Client.SHA256[:12], ov.Release.SHA256[:12], modeStr))
	}

	mounted := true
	defer func() {
		if mounted {
			_, _ = c.Run("sync; umount /mnt/sys && ubidetach -m 1")
		}
	}()

	out, err := c.Run(rc81UpdatePreflightScript(oldHash, plan))
	if err != nil {
		return fmt.Errorf("pemeriksaan awal Update Firmware RC8.1: %w", err)
	}
	if logFn != nil {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "UPDATE-CAPACITY ") {
				logFn(line)
			}
		}
	}

	cleanup := func() error {
		_, cerr := c.Run(cleanupStagingScriptRC81)
		return cerr
	}

	// Refresh existing config.json directly from mounted UBIFS if present, so nothing is lost.
	if liveCfg, rerr := c.Run("if test -f /mnt/sys/etc/xiaozhi/config.json; then cat /mnt/sys/etc/xiaozhi/config.json; fi"); rerr == nil && strings.TrimSpace(liveCfg) != "" {
		if mergedLive, merr := mergeRC81WebIntelConfigJSON([]byte(liveCfg), cfg.WebIntelEnabled); merr == nil {
			updatedCfg = mergedLive
			updatedCfgSHA = digest121(updatedCfg)
		}
	}

	if werr := c.writeRemoteFile("/mnt/sys/.update121/client", ov.Client.Data, "0755"); werr != nil {
		e := fmt.Errorf("UPDATE-WRITE gagal menulis staging client RC8.1: %w", werr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	if werr := c.writeRemoteFile("/mnt/sys/.update121/release", ov.Release.Data, "0644"); werr != nil {
		e := fmt.Errorf("UPDATE-WRITE gagal menulis staging release RC8.1: %w", werr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	if werr := c.writeRemoteFile("/mnt/sys/.update121/config.json", updatedCfg, "0600"); werr != nil {
		e := fmt.Errorf("UPDATE-WRITE gagal menulis staging config.json: %w", werr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	webSHA := ""
	if cfg.WebIntelEnabled && ov.WebIntel != nil {
		webSHA = ov.WebIntel.SHA256
		if werr := c.writeRemoteFile("/mnt/sys/.update121/webintel", ov.WebIntel.Data, "0755"); werr != nil {
			e := fmt.Errorf("UPDATE-WRITE gagal menulis staging webintel RC8.1: %w", werr)
			if cerr := cleanup(); cerr != nil {
				return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
			}
			return e
		}
	}

	postOut, postErr := c.Run(rc81PostStageCheckScript(plan.PostStageMinKiB, cfg.WebIntelEnabled))
	if postErr != nil {
		e := fmt.Errorf("verifikasi staging Update Firmware RC8.1: %w", postErr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	if logFn != nil {
		for _, line := range strings.Split(postOut, "\n") {
			if strings.HasPrefix(line, "UPDATE-POSTCAPACITY ") {
				logFn(line)
			}
		}
	}

	commitCmd := rc81CommitScript("/mnt/sys", ov.Client.SHA256, ov.Release.SHA256, updatedCfgSHA, webSHA, cfg.WebIntelEnabled)
	if _, e := c.Run(commitCmd); e != nil {
		if safeToCleanupAfterCommitErr(e) {
			if cerr := cleanup(); cerr != nil {
				return fmt.Errorf("commit Update Firmware RC8.1: %w (cleanup staging gagal: %v)", e, cerr)
			}
			return fmt.Errorf("commit Update Firmware RC8.1: %w", e)
		}
		if strings.Contains(e.Error(), "UPDATE-ROLLBACK ") {
			return fmt.Errorf("commit Update Firmware RC8.1 (rollback gagal, pertahankan .update121): %w", e)
		}
		if strings.Contains(e.Error(), "UPDATE-CLEANUP ") {
			return fmt.Errorf("finalisasi tautan rollback Update Firmware RC8.1: %w", e)
		}
		if strings.Contains(e.Error(), "setelah commit") {
			return fmt.Errorf("sinkronisasi akhir Update Firmware RC8.1: %w", e)
		}
		return fmt.Errorf("commit Update Firmware RC8.1 (status tidak pasti, pertahankan .update121): %w", e)
	}
	if cerr := cleanup(); cerr != nil {
		return fmt.Errorf("UPDATE-CLEANUP pembersihan .update121 gagal setelah commit RC8.1: %w", cerr)
	}
	_, err = c.Run(unmountRebootScript121)
	if err == nil {
		mounted = false
	}
	return err
}

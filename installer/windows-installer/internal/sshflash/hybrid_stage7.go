package sshflash

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	hybridStage7Subdir          = "hybrid-stage7"
	hybridOptionalAzanAudioDest = "usr/local/share/clova/azan_regular.ogg"
	hybridOptionalClovaWiFiDest = "opt/clova-wifi/bin/clova-wifi"
)

var hybridFolaWiFiVoiceDests = []struct {
	Key  string
	Dest string
}{
	{"vstart", "opt/clova-wifi/voice/start.wav"},
	{"vretry", "opt/clova-wifi/voice/retry.wav"},
	{"vtest", "opt/clova-wifi/voice/testing.wav"},
	{"vsaved", "opt/clova-wifi/voice/saved.wav"},
	{"vtime", "opt/clova-wifi/voice/timeout.wav"},
	{"vcanc", "opt/clova-wifi/voice/cancel.wav"},
	{"vd0", "opt/clova-wifi/voice/0.wav"},
	{"vd1", "opt/clova-wifi/voice/1.wav"},
	{"vd2", "opt/clova-wifi/voice/2.wav"},
	{"vd3", "opt/clova-wifi/voice/3.wav"},
	{"vd4", "opt/clova-wifi/voice/4.wav"},
	{"vd5", "opt/clova-wifi/voice/5.wav"},
	{"vd6", "opt/clova-wifi/voice/6.wav"},
	{"vd7", "opt/clova-wifi/voice/7.wav"},
	{"vd8", "opt/clova-wifi/voice/8.wav"},
	{"vd9", "opt/clova-wifi/voice/9.wav"},
}

func isAllowedHybridDest(dest string) bool {
	for _, r := range hybridRequiredDests {
		if dest == r {
			return true
		}
	}
	if dest == hybridOptionalCABundleDest || dest == hybridOptionalAzanAudioDest || dest == hybridOptionalClovaWiFiDest {
		return true
	}
	for _, w := range hybridFolaWiFiVoiceDests {
		if dest == w.Dest {
			return true
		}
	}
	return false
}

func isValidWAVAsset(b []byte) bool {
	return len(b) >= 44 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

func (ov *loadedHybridOverlay) hasFolaWiFiVoicePack() bool {
	if ov == nil {
		return false
	}
	if _, ok := ov.Data[hybridOptionalClovaWiFiDest]; !ok {
		return false
	}
	for _, w := range hybridFolaWiFiVoiceDests {
		if _, ok := ov.Data[w.Dest]; !ok {
			return false
		}
	}
	return true
}

type hybridManifestFile struct {
	Src    string `json:"src"`
	Dest   string `json:"dest"`
	Mode   int64  `json:"mode"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	ELF    bool   `json:"elf"`
}

type hybridStage7Manifest struct {
	Version string               `json:"version"`
	Stage   string               `json:"stage"`
	Files   []hybridManifestFile `json:"files"`
}

type loadedHybridOverlay struct {
	Manifest hybridStage7Manifest
	Data     map[string][]byte // keyed by Dest
	Modes    map[string]int64  // keyed by Dest
	SHAs     map[string]string // keyed by Dest
}

var hybridRequiredDests = []string{
	"usr/local/bin/clova-xiaozhi-v2",
	"usr/local/bin/clova-yt-rust",
	"usr/local/bin/clova-media-dec",
	"usr/local/bin/clova-web-rust",
	"opt/bt/lib/ladspa/clova_bt_eq.so",
	"etc/clova-release",
}

// loadHybridStage7Overlay loads and cryptographically verifies the optional Stage 7 Hybrid bundle
// under <fwDir>/hybrid-stage7/. Returns (nil, nil) when not present so legacy RC7.2 tests stay untouched.
func loadHybridStage7Overlay(fwDir string) (*loadedHybridOverlay, error) {
	hybDir := filepath.Join(fwDir, hybridStage7Subdir)
	manPath := filepath.Join(hybDir, "hybrid-manifest.json")
	rawMan, err := os.ReadFile(manPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("HYBRID-MANIFEST gagal membaca manifest Stage 7: %w", err)
	}
	var man hybridStage7Manifest
	if err := json.Unmarshal(rawMan, &man); err != nil {
		return nil, fmt.Errorf("HYBRID-MANIFEST format JSON tidak valid: %w", err)
	}
	maxAllowedFiles := len(hybridRequiredDests) + 3 + len(hybridFolaWiFiVoiceDests)
	if man.Stage != "stage7" || strings.TrimSpace(man.Version) == "" || len(man.Files) < len(hybridRequiredDests) || len(man.Files) > maxAllowedFiles {
		return nil, fmt.Errorf("HYBRID-MANIFEST struktur paket Stage 7 tidak lengkap")
	}

	ov := &loadedHybridOverlay{
		Manifest: man,
		Data:     make(map[string][]byte, len(man.Files)),
		Modes:    make(map[string]int64, len(man.Files)),
		SHAs:     make(map[string]string, len(man.Files)),
	}
	for _, f := range man.Files {
		if filepath.Base(f.Src) != f.Src || strings.Contains(f.Dest, "..") || strings.HasPrefix(f.Dest, "/") {
			return nil, fmt.Errorf("HYBRID-MANIFEST path tidak aman: %s -> %s", f.Src, f.Dest)
		}
		if !isAllowedHybridDest(f.Dest) {
			return nil, fmt.Errorf("HYBRID-MANIFEST tujuan tidak terdaftar: %s", f.Dest)
		}
		if _, dup := ov.Data[f.Dest]; dup {
			return nil, fmt.Errorf("HYBRID-MANIFEST tujuan duplikat: %s", f.Dest)
		}
		b, rerr := os.ReadFile(filepath.Join(hybDir, f.Src))
		if rerr != nil {
			return nil, fmt.Errorf("HYBRID-FILE gagal membaca %s: %w", f.Src, rerr)
		}
		if len(b) != f.Size || digest121(b) != f.SHA256 {
			return nil, fmt.Errorf("HYBRID-HASH checksum/ukuran %s tidak cocok manifest", f.Src)
		}
		if f.ELF {
			obj, eerr := elf.NewFile(bytes.NewReader(b))
			if eerr != nil || obj.Class != elf.ELFCLASS64 || obj.Machine != elf.EM_AARCH64 || obj.Data != elf.ELFDATA2LSB {
				return nil, fmt.Errorf("HYBRID-ELF %s bukan ELF64 AArch64 valid", f.Src)
			}
		} else if f.Dest == "etc/clova-release" && !isValidGeniusReleaseMetadata(b) {
			return nil, fmt.Errorf("HYBRID-META etc/clova-release tidak valid")
		} else if f.Dest == hybridOptionalCABundleDest {
			if audit, aerr := ValidateCABundlePEM(b, time.Now().UTC()); aerr != nil || !audit.HasISRGX1 || !audit.HasISRGX2 {
				return nil, fmt.Errorf("HYBRID-CA etc/ssl/certs/ca-certificates.crt tidak valid atau tanpa ISRG Root X1/X2")
			}
		} else if f.Dest == hybridOptionalAzanAudioDest {
			if !bytes.HasPrefix(b, []byte("OggS")) || len(b) < 1024 {
				return nil, fmt.Errorf("HYBRID-AUDIO %s bukan berkas OGG Opus valid", f.Dest)
			}
		} else if strings.HasPrefix(f.Dest, "opt/clova-wifi/voice/") {
			if !isValidWAVAsset(b) {
				return nil, fmt.Errorf("HYBRID-AUDIO %s bukan berkas WAV PCM valid", f.Dest)
			}
		}
		ov.Data[f.Dest] = b
		ov.Modes[f.Dest] = f.Mode
		ov.SHAs[f.Dest] = f.SHA256
	}
	for _, req := range hybridRequiredDests {
		if _, ok := ov.Data[req]; !ok {
			return nil, fmt.Errorf("HYBRID-MANIFEST berkas wajib hilang: %s", req)
		}
	}
	return ov, nil
}

// applyHybridStage7ToImage overlays the verified Stage 7 Hybrid Go+Rust+FFmpeg+LADSPA binaries
// (and optional CA bundle, offline Azan audio, clova-wifi, and Genius Voice Fola Wi-Fi WAVs)
// onto an assembled Fresh Install image before ABI verification and .hashes generation.
func applyHybridStage7ToImage(fwDir string, m *image121) (*loadedHybridOverlay, error) {
	ov, err := loadHybridStage7Overlay(fwDir)
	if err != nil || ov == nil {
		return ov, err
	}
	dests := make([]string, 0, len(ov.Data))
	for dest := range ov.Data {
		dests = append(dests, dest)
	}
	sort.Strings(dests)
	for _, dest := range dests {
		m.add(dest, ov.Data[dest], ov.Modes[dest])
	}
	return ov, nil
}

const mountHybridStage7 = `
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
umount /mnt/sys 2>/dev/null || true
ubidetach -m 1 2>/dev/null || true
ubiattach -m 1 || fail ATTACH "Gagal menghubungkan UBI mtd1"
mkdir -p /mnt/sys || fail DIR "Tidak dapat membuat titik mount"
mount -t ubifs /dev/ubi0_0 /mnt/sys || fail MOUNT "Gagal memasang UBIFS"
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
for p in usr usr/local usr/local/bin usr/local/share usr/local/share/clova usr/local/share/clova/azan_regular.ogg opt opt/bt opt/bt/lib opt/bt/lib/ladspa opt/clova-wifi opt/clova-wifi/bin opt/clova-wifi/voice opt/xiaozhi opt/xiaozhi/sounds etc etc/ssl etc/ssl/certs etc/ssl/certs/ca-certificates.crt usr/local/bin/clova-xiaozhi-v2 etc/clova-release; do
 test ! -L "$p" || fail LINK "Tautan tidak diizinkan: $p"
done
for p in etc/clova-release usr/local/bin/clova-xiaozhi-v2; do
 test -f "$p" || fail FILE "Berkas hilang atau bukan berkas biasa: $p"
done
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS tidak dikenali";; esac
test "$free" -gt %d || fail SPACE "Tersedia $free KiB pada mtd1. Perlu lebih dari %d KiB untuk Stage 7 Hybrid. Update dibatalkan."
echo "UPDATE-CAPACITY tersedia=$free KiB perlu_awal=%d KiB sisa_komit_min=%d KiB staged=%d KiB meta=%d KiB overhead=%d KiB gc=%d KiB leb=%d KiB"
echo '%s  usr/local/bin/clova-xiaozhi-v2' | sha256sum -c - || fail HASH "Klien aktif berbeda dari checkpoint"
if test -e .update121 || test -L .update121; then fail STALE "Direktori .update121 sudah ada. Pertahankan checkpoint dan periksa sesi sebelumnya."; fi
`

var publicAudioWiFiAssets = []string{
	"opt/clova-wifi/bin/clova-wifi",
	"opt/clova-wifi/voice/start.wav",
	"opt/clova-wifi/voice/retry.wav",
	"opt/clova-wifi/voice/testing.wav",
	"opt/clova-wifi/voice/saved.wav",
	"opt/clova-wifi/voice/timeout.wav",
	"opt/clova-wifi/voice/cancel.wav",
	"opt/xiaozhi/sounds/greet.raw",
	"opt/xiaozhi/sounds/goodbye.raw",
}

var obsoleteDewiDigitWAVs = []string{
	"opt/clova-wifi/voice/0.wav",
	"opt/clova-wifi/voice/1.wav",
	"opt/clova-wifi/voice/2.wav",
	"opt/clova-wifi/voice/3.wav",
	"opt/clova-wifi/voice/4.wav",
	"opt/clova-wifi/voice/5.wav",
	"opt/clova-wifi/voice/6.wav",
	"opt/clova-wifi/voice/7.wav",
	"opt/clova-wifi/voice/8.wav",
	"opt/clova-wifi/voice/9.wav",
}

type publicAudioWiFiPack struct {
	Data  map[string][]byte
	SHAs  map[string]string
	Modes map[string]string
}

// loadPublicAudioWiFiPack extracts the verified Genius Chimes audio assets and
// hardened Public clova-wifi binary from fresh121.gz so Universal Update from
// older firmware brings Wi-Fi setup audio & portal security into full parity.
func loadPublicAudioWiFiPack(fwDir string) (*publicAudioWiFiPack, error) {
	freshPath := filepath.Join(fwDir, "fresh121.gz")
	raw, err := os.ReadFile(freshPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("HYBRID-AUDIO gagal membaca fresh121.gz: %w", err)
	}
	prof, err := profile()
	if err != nil {
		return nil, err
	}
	if digest121(raw) != prof.Pack {
		return nil, fmt.Errorf("HYBRID-AUDIO SHA256 fresh121.gz tidak cocok profil")
	}
	allAssets := map[string]string{".welcome": prof.Welcome}
	for n, t := range prof.F {
		if t.S == "" {
			allAssets[n] = t.H
		}
	}
	for _, name := range publicAudioWiFiAssets {
		if _, ok := allAssets[name]; !ok {
			return nil, fmt.Errorf("HYBRID-AUDIO profil tidak memuat %s", name)
		}
	}
	extracted, err := select121(bytes.NewReader(raw), allAssets, false)
	if err != nil {
		return nil, fmt.Errorf("HYBRID-AUDIO gagal memverifikasi aset fresh121.gz: %w", err)
	}
	pack := &publicAudioWiFiPack{
		Data:  make(map[string][]byte, len(publicAudioWiFiAssets)),
		SHAs:  make(map[string]string, len(publicAudioWiFiAssets)),
		Modes: make(map[string]string, len(publicAudioWiFiAssets)),
	}
	for _, name := range publicAudioWiFiAssets {
		b := extracted[name]
		pack.Data[name] = b
		pack.SHAs[name] = allAssets[name]
		if name == "opt/clova-wifi/bin/clova-wifi" {
			pack.Modes[name] = "0755"
		} else {
			pack.Modes[name] = "0644"
		}
	}
	return pack, nil
}

type hybridWaveItem struct {
	Key  string
	Dest string
	Mode string
	Req  bool
	Data []byte
	SHA  string
}

type hybridWave struct {
	Name         string
	Items        []hybridWaveItem
	RemoveAfter  []string // obsolete Dewi WAVs removed ONLY after atomic commit of new clova-wifi (with rollback)
	Plan         updateSpacePlan
	AddedLEBKiB  int
	ReclaimKiB   int // conservative 75% floored LEB reclaim from verified pre-existing checkpoint files
	NetDeltaKiB  int
}

type hybridWaveBudget struct {
	Waves             []hybridWave
	MinInitialFreeKiB int
	MaxWaveStageKiB   int
	PostStageMinKiB   int
	ProjectedFinalKiB int // net delta from initial free space (negative = more free space than before)
}

func roundUpLEBKiB(totalBytes int64) int {
	if totalBytes <= 0 {
		return 0
	}
	lebs := (totalBytes + ubifsLEBBytes - 1) / ubifsLEBBytes
	return int(lebs) * ubifsLEBKiB
}

func conservativeReclaimKiB(totalBytes int64) int {
	if totalBytes <= 0 {
		return 0
	}
	// Apply conservative 75% reclaim factor floored to whole UBIFS LEBs so journal/GC
	// overhead never causes an optimistic space estimate.
	effective := (totalBytes * 3) / 4
	lebs := effective / ubifsLEBBytes
	return int(lebs) * ubifsLEBKiB
}

// calcWaveSpace121 computes exact UBIFS staging space in 124 KiB LEBs for a single
// atomic wave without adding a dummy release LEB when etc/clova-release is absent,
// while preserving the full 30+ LEB (3720+ KiB) commit + overhead + GC floor.
func calcWaveSpace121(items []hybridWaveItem) (updateSpacePlan, error) {
	if len(items) == 0 {
		return updateSpacePlan{}, fmt.Errorf("UPDATE-STAGE gelombang kosong tidak valid")
	}
	totalBytes := 0
	dataNodes := 0
	for _, it := range items {
		n := len(it.Data)
		if n <= 0 {
			return updateSpacePlan{}, fmt.Errorf("UPDATE-STAGE ukuran berkas staging %s tidak valid (%d)", it.Key, n)
		}
		totalBytes += n
		dataNodes += ceilDivInt(n, ubifsBlockBytes)
	}
	stagedDataLEBs := ceilDivInt(totalBytes, ubifsLEBBytes)
	stagedMetaLEBs := ceilDivInt(dataNodes*ubifsDataNodeHdrBytes+len(items)*1024+ubifsStageMetaBytes, ubifsLEBBytes)
	overheadLEBs := ceilDivInt(stagedDataLEBs, 20)
	if overheadLEBs < ubifsMinOverheadLEBs {
		overheadLEBs = ubifsMinOverheadLEBs
	}
	preLEBs := stagedDataLEBs + stagedMetaLEBs + ubifsCommitMetaLEBs + overheadLEBs + ubifsGCReserveLEBs
	postLEBs := ubifsCommitMetaLEBs + overheadLEBs + ubifsGCReserveLEBs
	return updateSpacePlan{
		LEBKiB:          ubifsLEBKiB,
		ClientLEBs:      stagedDataLEBs,
		ReleaseLEBs:     0,
		StagedDataKiB:   stagedDataLEBs * ubifsLEBKiB,
		StagedMetaKiB:   stagedMetaLEBs * ubifsLEBKiB,
		CommitMetaKiB:   ubifsCommitMetaLEBs * ubifsLEBKiB,
		OverheadKiB:     overheadLEBs * ubifsLEBKiB,
		GCReserveKiB:    ubifsGCReserveLEBs * ubifsLEBKiB,
		PreStageMinKiB:  preLEBs * ubifsLEBKiB,
		PostStageMinKiB: postLEBs * ubifsLEBKiB,
	}, nil
}

func buildHybridWaves(ov *loadedHybridOverlay, pack *publicAudioWiFiPack, cp checkpointInfo121) (hybridWaveBudget, error) {
	var waves []hybridWave
	hasWiFi := cp.hasRegFile(hybridOptionalClovaWiFiDest)

	if ov.hasFolaWiFiVoicePack() {
		// Genius Voice Fola optimized 4-wave staging (without reducing audio quality):
		// Wave 1 (wifi-voice): 16 Fola Wi-Fi WAVs (5.60 MiB) — replaces old Dewi/Chime WAVs first,
		//   reclaiming space on Dewi devices BEFORE core-runtime stages.
		if hasWiFi {
			wVoice := make([]hybridWaveItem, 0, len(hybridFolaWiFiVoiceDests))
			for _, w := range hybridFolaWiFiVoiceDests {
				wVoice = append(wVoice, hybridWaveItem{w.Key, w.Dest, "0644", false, ov.Data[w.Dest], ov.SHAs[w.Dest]})
			}
			waves = append(waves, hybridWave{Name: "wifi-voice", Items: wVoice})
		}

		// Wave 2 (core-runtime): clova-xiaozhi-v2 (11.38 MiB) staged alone at maximum available free space
		waves = append(waves, hybridWave{
			Name: "core-runtime",
			Items: []hybridWaveItem{
				{"client", "usr/local/bin/clova-xiaozhi-v2", "0755", true, ov.Data["usr/local/bin/clova-xiaozhi-v2"], ov.SHAs["usr/local/bin/clova-xiaozhi-v2"]},
			},
		})

		// Wave 3 (wifi-binary): Fola clova-wifi (7.00 MiB, dynamic volume + 4-digit hotspot readout)
		// + standby/greet chimes from fresh121.gz (or chimes-only on v1.0 units without clova-wifi)
		var wBin []hybridWaveItem
		if hasWiFi {
			wBin = append(wBin, hybridWaveItem{
				"cwifi", hybridOptionalClovaWiFiDest, "0755", true,
				ov.Data[hybridOptionalClovaWiFiDest], ov.SHAs[hybridOptionalClovaWiFiDest],
			})
		}
		if pack != nil {
			wBin = append(wBin,
				hybridWaveItem{"greet", "opt/xiaozhi/sounds/greet.raw", "0644", false, pack.Data["opt/xiaozhi/sounds/greet.raw"], pack.SHAs["opt/xiaozhi/sounds/greet.raw"]},
				hybridWaveItem{"bye", "opt/xiaozhi/sounds/goodbye.raw", "0644", false, pack.Data["opt/xiaozhi/sounds/goodbye.raw"], pack.SHAs["opt/xiaozhi/sounds/goodbye.raw"]},
			)
		}
		if len(wBin) > 0 {
			waves = append(waves, hybridWave{Name: "wifi-binary", Items: wBin})
		}
	} else {
		// Legacy Public Rev4 Chimes 3-wave path (backward compatibility)
		if pack != nil {
			var w1Items []hybridWaveItem
			var rmAfter []string
			if hasWiFi {
				w1Items = append(w1Items,
					hybridWaveItem{"cwifi", "opt/clova-wifi/bin/clova-wifi", "0755", true, pack.Data["opt/clova-wifi/bin/clova-wifi"], pack.SHAs["opt/clova-wifi/bin/clova-wifi"]},
					hybridWaveItem{"vstart", "opt/clova-wifi/voice/start.wav", "0644", false, pack.Data["opt/clova-wifi/voice/start.wav"], pack.SHAs["opt/clova-wifi/voice/start.wav"]},
					hybridWaveItem{"vretry", "opt/clova-wifi/voice/retry.wav", "0644", false, pack.Data["opt/clova-wifi/voice/retry.wav"], pack.SHAs["opt/clova-wifi/voice/retry.wav"]},
					hybridWaveItem{"vtest", "opt/clova-wifi/voice/testing.wav", "0644", false, pack.Data["opt/clova-wifi/voice/testing.wav"], pack.SHAs["opt/clova-wifi/voice/testing.wav"]},
					hybridWaveItem{"vsaved", "opt/clova-wifi/voice/saved.wav", "0644", false, pack.Data["opt/clova-wifi/voice/saved.wav"], pack.SHAs["opt/clova-wifi/voice/saved.wav"]},
					hybridWaveItem{"vtime", "opt/clova-wifi/voice/timeout.wav", "0644", false, pack.Data["opt/clova-wifi/voice/timeout.wav"], pack.SHAs["opt/clova-wifi/voice/timeout.wav"]},
					hybridWaveItem{"vcanc", "opt/clova-wifi/voice/cancel.wav", "0644", false, pack.Data["opt/clova-wifi/voice/cancel.wav"], pack.SHAs["opt/clova-wifi/voice/cancel.wav"]},
				)
				for _, oldWav := range obsoleteDewiDigitWAVs {
					if cp.hasRegFile(oldWav) {
						rmAfter = append(rmAfter, oldWav)
					}
				}
			}
			w1Items = append(w1Items,
				hybridWaveItem{"greet", "opt/xiaozhi/sounds/greet.raw", "0644", false, pack.Data["opt/xiaozhi/sounds/greet.raw"], pack.SHAs["opt/xiaozhi/sounds/greet.raw"]},
				hybridWaveItem{"bye", "opt/xiaozhi/sounds/goodbye.raw", "0644", false, pack.Data["opt/xiaozhi/sounds/goodbye.raw"], pack.SHAs["opt/xiaozhi/sounds/goodbye.raw"]},
			)
			waves = append(waves, hybridWave{Name: "audio-wifi", Items: w1Items, RemoveAfter: rmAfter})
		}

		waves = append(waves, hybridWave{
			Name: "core-runtime",
			Items: []hybridWaveItem{
				{"client", "usr/local/bin/clova-xiaozhi-v2", "0755", true, ov.Data["usr/local/bin/clova-xiaozhi-v2"], ov.SHAs["usr/local/bin/clova-xiaozhi-v2"]},
			},
		})
	}

	// Final Wave (helpers-release): Media/Web/YT/BT helpers + CA bundle + offline Azan + final etc/clova-release
	w3Items := []hybridWaveItem{
		{"yt", "usr/local/bin/clova-yt-rust", "0755", false, ov.Data["usr/local/bin/clova-yt-rust"], ov.SHAs["usr/local/bin/clova-yt-rust"]},
		{"dec", "usr/local/bin/clova-media-dec", "0755", false, ov.Data["usr/local/bin/clova-media-dec"], ov.SHAs["usr/local/bin/clova-media-dec"]},
		{"web", "usr/local/bin/clova-web-rust", "0755", false, ov.Data["usr/local/bin/clova-web-rust"], ov.SHAs["usr/local/bin/clova-web-rust"]},
		{"bteq", "opt/bt/lib/ladspa/clova_bt_eq.so", "0755", false, ov.Data["opt/bt/lib/ladspa/clova_bt_eq.so"], ov.SHAs["opt/bt/lib/ladspa/clova_bt_eq.so"]},
	}
	if b, ok := ov.Data[hybridOptionalCABundleDest]; ok {
		w3Items = append(w3Items, hybridWaveItem{"ca", hybridOptionalCABundleDest, "0644", false, b, ov.SHAs[hybridOptionalCABundleDest]})
	}
	if b, ok := ov.Data[hybridOptionalAzanAudioDest]; ok {
		w3Items = append(w3Items, hybridWaveItem{"azan", hybridOptionalAzanAudioDest, "0644", false, b, ov.SHAs[hybridOptionalAzanAudioDest]})
	}
	w3Items = append(w3Items, hybridWaveItem{"release", "etc/clova-release", "0644", true, ov.Data["etc/clova-release"], ov.SHAs["etc/clova-release"]})
	waves = append(waves, hybridWave{Name: "helpers-release", Items: w3Items})

	budget := hybridWaveBudget{}
	cumulativeDeltaKiB := 0
	minInitial := 0

	for i := range waves {
		w := &waves[i]
		var totalBytes int64
		var replacedBytes int64
		for _, it := range w.Items {
			totalBytes += int64(len(it.Data))
			if cp.hasRegFile(it.Dest) {
				replacedBytes += cp.fileSizes[it.Dest]
			} else if it.Dest == "usr/local/bin/clova-xiaozhi-v2" && len(cp.client) > 0 {
				replacedBytes += int64(len(cp.client))
			} else if it.Dest == "etc/clova-release" && len(cp.release) > 0 {
				replacedBytes += int64(len(cp.release))
			}
		}
		for _, rm := range w.RemoveAfter {
			if cp.hasRegFile(rm) {
				replacedBytes += cp.fileSizes[rm]
			}
		}
		plan, err := calcWaveSpace121(w.Items)
		if err != nil {
			return hybridWaveBudget{}, fmt.Errorf("rencana ruang gelombang %s gagal: %w", w.Name, err)
		}
		w.Plan = plan
		w.AddedLEBKiB = roundUpLEBKiB(totalBytes)
		w.ReclaimKiB = conservativeReclaimKiB(replacedBytes)
		w.NetDeltaKiB = w.AddedLEBKiB - w.ReclaimKiB

		// Require initialFree - cumulativeDeltaKiB > plan.PreStageMinKiB
		needInitial := plan.PreStageMinKiB + cumulativeDeltaKiB
		if needInitial > minInitial {
			minInitial = needInitial
		}
		if plan.StagedDataKiB > budget.MaxWaveStageKiB {
			budget.MaxWaveStageKiB = plan.StagedDataKiB
		}
		if plan.PostStageMinKiB > budget.PostStageMinKiB {
			budget.PostStageMinKiB = plan.PostStageMinKiB
		}
		cumulativeDeltaKiB += w.NetDeltaKiB
	}
	// Also ensure projected final free space after all waves remains > PostStageMinKiB
	finalNeed := budget.PostStageMinKiB + cumulativeDeltaKiB
	if finalNeed > minInitial {
		minInitial = finalNeed
	}
	budget.Waves = waves
	budget.MinInitialFreeKiB = minInitial
	budget.ProjectedFinalKiB = cumulativeDeltaKiB
	return budget, nil
}

func buildWavePrepScript(w hybridWave) string {
	return fmt.Sprintf(`set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd /mnt/sys || fail CD "Masuk volume gagal"
if test -e .update121 || test -L .update121; then fail STALE "Direktori .update121 sudah ada."; fi
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS tidak dikenali";; esac
test "$free" -gt %d || fail SPACE "Gelombang %s butuh > %d KiB (tersedia $free KiB). Update dibatalkan."
echo "UPDATE-WAVECAPACITY wave=%s tersedia=$free KiB perlu=%d KiB sisa_min=%d KiB"
mkdir -m 700 .update121 || fail STAGE "Gagal membuat .update121"
`, w.Plan.PreStageMinKiB, w.Name, w.Plan.PreStageMinKiB, w.Name, w.Plan.PreStageMinKiB, w.Plan.PostStageMinKiB)
}

func buildWavePostStageScript(w hybridWave) string {
	var paths []string
	for _, it := range w.Items {
		paths = append(paths, ".update121/"+it.Key)
	}
	return fmt.Sprintf(`set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd /mnt/sys || fail CD "Masuk volume gagal"
test -d .update121 && test ! -L .update121 || fail STAGE "Direktori .update121 tidak valid"
for p in %s; do
 test ! -L "$p" || fail LINK "Tautan tidak diizinkan: $p"
 test -f "$p" || fail FILE "Berkas staging hilang: $p"
done
sync || fail SYNC "Sync staging gagal"
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS setelah staging"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df setelah staging"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS tidak dikenali";; esac
test "$free" -gt %d || fail POSTSPACE "Sisa $free KiB setelah staging %s (< %d KiB)."
echo "UPDATE-POSTCAPACITY wave=%s tersedia=$free KiB sisa_komit_min=%d KiB"
`, strings.Join(paths, " "), w.Plan.PostStageMinKiB, w.Name, w.Plan.PostStageMinKiB, w.Name, w.Plan.PostStageMinKiB)
}

func buildWaveCommitScript(w hybridWave) string {
	var b strings.Builder
	b.WriteString("set -e\nfail(){ echo \"UPDATE-$1 $2\" >&2; exit 1; }\ncd /mnt/sys || fail CD \"Masuk volume gagal\"\n")
	b.WriteString("sha256sum -c - <<'EOF' || fail HASH \"Checksum staging tidak cocok\"\n")
	for _, it := range w.Items {
		fmt.Fprintf(&b, "%s  .update121/%s\n", it.SHA, it.Key)
	}
	b.WriteString("EOF\nsync || fail SYNC \"Sync pra-commit gagal\"\nM=\"")
	dirSet := map[string]bool{}
	for i, it := range w.Items {
		if i > 0 {
			b.WriteByte(' ')
		}
		req := 0
		if it.Req {
			req = 1
		}
		fmt.Fprintf(&b, "%s:%s:%d", it.Key, it.Dest, req)
		if d := path.Dir(it.Dest); d != "." {
			dirSet[d] = true
		}
	}
	b.WriteString("\"\nR=\"")
	for i, rm := range w.RemoveAfter {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "rm%d:%s", i, rm)
	}
	b.WriteString(`"
for e in $M; do
 k=${e%%:*}; r=${e#*:}; d=${r%:*}; req=${r##*:}
 if test -f "$d" && test ! -L "$d"; then ln "$d" ".update121/old_$k" || fail STAGE "Hardlink $k gagal"
 elif test "$req" = 1; then fail STAGE "Target wajib hilang: $d"; fi
done
for e in $R; do
 k=${e%%:*}; d=${e#*:}
 if test -f "$d" && test ! -L "$d"; then ln "$d" ".update121/old_$k" || fail STAGE "Hardlink $k gagal"; fi
done
rb(){
 rc=0
 for e in $M; do
  k=${e%%:*}; r=${e#*:}; d=${r%:*}; o=".update121/old_$k"
  if test -f "$o"; then
   if test "$o" -ef "$d"; then rm -f "$o" || rc=1; else mv -f "$o" "$d" || rc=1; fi
  else rm -f "$d" || rc=1; fi
 done
 for e in $R; do
  k=${e%%:*}; d=${e#*:}; o=".update121/old_$k"
  if test -f "$o"; then
   if test "$o" -ef "$d"; then rm -f "$o" || rc=1; else mv -f "$o" "$d" || rc=1; fi
  fi
 done
 sync || rc=1; return $rc
}
`)
	var dirs []string
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	if len(dirs) > 0 {
		fmt.Fprintf(&b, "mkdir -p %s || fail STAGE \"Mkdir target gagal\"\n", strings.Join(dirs, " "))
	}
	b.WriteString(`for e in $M; do
 k=${e%%:*}; r=${e#*:}; d=${r%:*}
 mv -f ".update121/$k" "$d" || { rb || fail ROLLBACK "Rollback $k gagal"; fail COMMIT "Commit $k gagal; dipulihkan."; }
done
for e in $R; do
 k=${e%%:*}; d=${e#*:}
 rm -f "$d" || { rb || fail ROLLBACK "Rollback rm $k gagal"; fail COMMIT "Hapus aset lama $k gagal; dipulihkan."; }
done
rm -f .update121/old_* || { sync || true; fail CLEANUP "Hapus backup rollback gagal"; }
sync || fail SYNC "Sync pasca-commit gagal"
`)
	return b.String()
}

const cleanupHybridStage7 = `
set -e
cd /mnt/sys
test -d .update121 && test ! -L .update121 || exit 1
rm -f .update121/*
rmdir .update121
`

// calcHybridUpdateSpace computes the single-wave baseline space plan (retained for diagnostics).
func calcHybridUpdateSpace(ov *loadedHybridOverlay) (updateSpacePlan, error) {
	binBytes := 0
	for _, dest := range hybridRequiredDests {
		if dest == "etc/clova-release" {
			continue
		}
		binBytes += len(ov.Data[dest])
	}
	if caData, ok := ov.Data[hybridOptionalCABundleDest]; ok {
		binBytes += len(caData)
	}
	if azData, ok := ov.Data[hybridOptionalAzanAudioDest]; ok {
		binBytes += len(azData)
	}
	return calcUpdateSpace121(binBytes, len(ov.Data["etc/clova-release"]))
}

// updateHybridStage7 performs an atomic, verified in-place upgrade to Stage 7 Hybrid (Go+Rust+FFmpeg+LADSPA)
// preserving ALL RC7.2 protections: session backup receipt, microWakeWord check, LEB space guard,
// ErrAlreadyUpToDate, SHA-256 staging check, automatic rollback, and untouched /etc/xiaozhi user config.
func (c *Client) updateHybridStage7(fwDir string, ov *loadedHybridOverlay, cp *BackupReceipt, prog ProgressFunc, logFn LogFunc) error {
	if c == nil || cp == nil || cp.owner != c {
		return fmt.Errorf("UPDATE-CHECKPOINT checkpoint harus berasal dari sesi perangkat ini")
	}
	if e := VerifyBackupReceipt(cp, true); e != nil {
		return e
	}
	cpInfo, e := checkpointDetails121(cp.Dir)
	if e != nil {
		return e
	}
	oldHash := digest121(cpInfo.client)
	targetClientSHA := ov.SHAs["usr/local/bin/clova-xiaozhi-v2"]
	targetReleaseSHA := ov.SHAs["etc/clova-release"]
	if oldHash == targetClientSHA && digest121(cpInfo.release) == targetReleaseSHA {
		if cpInfo.hasStaleUpdateDir {
			return fmt.Errorf("UPDATE-STALE ditemukan sisa direktori .update121 pada checkpoint")
		}
		if logFn != nil {
			logFn(fmt.Sprintf("[UPDATE] UPDATE-UPTODATE Stage 7 Hybrid sudah terpasang (sha256=%s...); tidak ada berkas yang ditulis.", oldHash[:12]))
		}
		if prog != nil {
			prog("Stage 7 Hybrid", 100, "Clova Genius Hybrid sudah terbaru - tidak ada perubahan ditulis.")
		}
		return ErrAlreadyUpToDate
	}

	audioPack, e := loadPublicAudioWiFiPack(fwDir)
	if e != nil {
		return e
	}
	budget, e := buildHybridWaves(ov, audioPack, cpInfo)
	if e != nil {
		return e
	}
	if prog != nil {
		prog("Stage 7 Hybrid", 25, "Checkpoint & microWakeWord terverifikasi. Menyiapkan staging multi-gelombang.")
	}
	mounted := true
	defer func() {
		if mounted {
			_, _ = c.Run("sync; umount /mnt/sys && ubidetach -m 1")
		}
	}()

	preflight := fmt.Sprintf(mountHybridStage7,
		budget.MinInitialFreeKiB, budget.MinInitialFreeKiB,
		budget.MinInitialFreeKiB, budget.PostStageMinKiB,
		budget.MaxWaveStageKiB, 2*ubifsLEBKiB, ubifsMinOverheadLEBs*ubifsLEBKiB, ubifsGCReserveLEBs*ubifsLEBKiB, ubifsLEBKiB,
		oldHash,
	)
	out, err := c.Run(preflight)
	if err != nil {
		return fmt.Errorf("pemeriksaan awal Update Stage 7 Hybrid: %w", err)
	}
	if logFn != nil {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "UPDATE-CAPACITY ") {
				logFn(line)
			}
		}
	}

	cleanup := func() error {
		_, cerr := c.Run(cleanupHybridStage7)
		return cerr
	}

	for wi, w := range budget.Waves {
		if prepOut, prepErr := c.Run(buildWavePrepScript(w)); prepErr != nil {
			return fmt.Errorf("persiapan gelombang %s: %w", w.Name, prepErr)
		} else if logFn != nil {
			for _, line := range strings.Split(prepOut, "\n") {
				if strings.HasPrefix(line, "UPDATE-WAVECAPACITY ") {
					logFn(line)
				}
			}
		}
		for ii, it := range w.Items {
			if prog != nil {
				pct := 30 + (wi*20) + (ii*15)/max(1, len(w.Items))
				prog("Stage 7 Hybrid", pct, "Mengunggah "+filepath.Base(it.Dest)+"...")
			}
			if werr := c.writeRemoteFile("/mnt/sys/.update121/"+it.Key, it.Data, it.Mode); werr != nil {
				e = fmt.Errorf("UPDATE-WRITE gagal menulis staging %s (%s): %w", it.Key, w.Name, werr)
				if cerr := cleanup(); cerr != nil {
					return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
				}
				return e
			}
		}
		if postOut, postErr := c.Run(buildWavePostStageScript(w)); postErr != nil {
			e = fmt.Errorf("verifikasi staging gelombang %s: %w", w.Name, postErr)
			if cerr := cleanup(); cerr != nil {
				return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
			}
			return e
		} else if logFn != nil {
			for _, line := range strings.Split(postOut, "\n") {
				if strings.HasPrefix(line, "UPDATE-POSTCAPACITY ") {
					logFn(line)
				}
			}
		}
		if _, e = c.Run(buildWaveCommitScript(w)); e != nil {
			if safeToCleanupAfterCommitErr(e) {
				_ = cleanup()
			}
			return fmt.Errorf("commit gelombang %s: %w", w.Name, e)
		}
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("UPDATE-CLEANUP pembersihan .update121 gelombang %s gagal: %w", w.Name, cerr)
		}
		if logFn != nil {
			logFn(fmt.Sprintf("[UPDATE] Gelombang %s selesai (%d berkas, %d aset lama dibersihkan).", w.Name, len(w.Items), len(w.RemoveAfter)))
		}
	}
	c.ensureHybridWebIntelConfig(logFn)
	_, e = c.Run(unmountRebootScript121)
	if e == nil {
		mounted = false
	}
	return e
}

// ensureWebIntelEnabledInJSON adds "web_intel_enabled": true to an existing
// /etc/xiaozhi/config.json ONLY when the key is absent, preserving every
// existing user field (TLS, pairing, library, playlist, EQ, MCP, etc.) and
// respecting an explicit user choice if already present.
func ensureWebIntelEnabledInJSON(raw []byte) ([]byte, bool, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false, err
	}
	if doc == nil {
		doc = map[string]any{}
	}
	if _, exists := doc["web_intel_enabled"]; exists {
		return raw, false, nil
	}
	doc["web_intel_enabled"] = true
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, false, err
	}
	return append(out, '\n'), true, nil
}

func (c *Client) ensureHybridWebIntelConfig(logFn LogFunc) {
	rawOut, err := c.Run("test -f /mnt/sys/etc/xiaozhi/config.json && test ! -L /mnt/sys/etc/xiaozhi/config.json && cat /mnt/sys/etc/xiaozhi/config.json")
	if err != nil || strings.TrimSpace(rawOut) == "" {
		return
	}
	updated, changed, err := ensureWebIntelEnabledInJSON([]byte(rawOut))
	if err != nil || !changed {
		return
	}
	if werr := c.writeRemoteFile("/mnt/sys/etc/xiaozhi/config.json.new", updated, "0600"); werr != nil {
		return
	}
	if _, merr := c.Run("mv -f /mnt/sys/etc/xiaozhi/config.json.new /mnt/sys/etc/xiaozhi/config.json && sync"); merr == nil && logFn != nil {
		logFn("[UPDATE] Menambahkan web_intel_enabled=true pada /etc/xiaozhi/config.json (seluruh konfigurasi lain dipertahankan).")
	}
}

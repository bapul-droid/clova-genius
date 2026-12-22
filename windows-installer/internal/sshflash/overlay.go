package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	targetSHA       = "a94e89e67ee33a4df721510459b15927c3cfa40b1ebb30f83ba24822b3b07bba"
	targetSHAv10    = "2c3963dec421010f11f5fa7f0348768f03bf68af7caacdb9610cd47584e2bd40"
	releaseSHA      = "86947a79e944ab183ad58e3efe76a6029a2566189073d756306dcde26b517a4e"
	deltaSHA        = "a18c08073bba4d2c8cb2ed7691ecf58ea3daa96c676cf3219e182e15d3538bca"
	clientV10SHA    = "9e7455c7ef61f77299399bf267e5c46ed2858a6fce6b87428644d659e2499a58"
	clientV11SHA    = "b4a6797bad1a627e29ed6ea84bc5b2ed920b89b1cc5b181e03cc660c96d4bdb6"
	clientV12SHA    = "9a1a67c0259a342f7022e1f53bbb80b64fdcce3e019a2fafb783c52fbcee1b4e"
	audioFragSHA    = "77c012645d356dbe0c2f993ebea875050facfe871c1bf6d6d65c5c57f9ae582a"
	audioFragLen    = 1317308
	audioPCMLen     = 708936
	audioWelcomeLen = 608372
	audioSpliceOff  = 9537216
	clientTotalLen  = 10944664
	deltaLen        = clientTotalLen - audioFragLen

	// Rabin-Karp anchor inside audioFrag (offset 81920, 64 B) - zero audio bytes embedded.
	fragAnchorOff  = 81920
	fragAnchorLen  = 64
	fragAnchorBase = uint64(131)
	fragAnchorPow  = uint64(0xd94b03895bc72d2b)
	fragAnchorRK   = uint64(0xb25a0904e2c32c9c)

	maxCheckpointBytes = 256 << 20
	maxCheckpointFiles = 20000
	maxClientBytes     = 16 << 20
	maxToneBytes       = 4 << 20
	maxReleaseBytes    = 64 << 10
)

// ErrAlreadyUpToDate signals that the live client already matches one of the
// two approved v1.2.1 target hashes; no write and no reboot were performed.
var ErrAlreadyUpToDate = errors.New("UPDATE-UPTODATE Klien sudah terbaru (v1.2.1); tidak ada berkas yang ditulis dan perangkat tidak di-reboot.")

var knownClientOffsets = map[string]int{
	clientV12SHA: 7634464,
	clientV11SHA: 7404384,
}

type checkpointInfo121 struct {
	client            []byte
	release           []byte
	legacyTone        []byte
	hasStaleUpdateDir bool
}

func digest121(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func isAllowedTargetSHA(h string) bool {
	return h == targetSHA || h == targetSHAv10
}

func validateClientELF(b []byte) error {
	obj, err := elf.NewFile(bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("klien bukan berkas ELF valid: %w", err)
	}
	if obj.Data != elf.ELFDATA2LSB || (obj.Type != elf.ET_EXEC && obj.Type != elf.ET_DYN) {
		return fmt.Errorf("format ELF klien tidak didukung (harus little-endian ET_EXEC/ET_DYN)")
	}
	isARM64 := obj.Class == elf.ELFCLASS64 && obj.Machine == elf.EM_AARCH64
	isARM32 := obj.Class == elf.ELFCLASS32 && obj.Machine == elf.EM_ARM
	if !isARM64 && !isARM32 {
		return fmt.Errorf("arsitektur ELF klien tidak sesuai Clova ON+ (ditemukan %s)", obj.Machine)
	}
	return nil
}

func validateDelta121(delta []byte) error {
	if len(delta) != deltaLen || digest121(delta) != deltaSHA {
		return fmt.Errorf("basis klien atau paket tidak kompatibel, update dibatalkan")
	}
	return nil
}

// findAudioFragmentOffset returns the exact byte offset of the unmodified
// 1,317,308-byte audio fragment inside a v1.1/v1.2 client binary. Fast-paths
// known hashes and falls back to a Rabin-Karp scan with full SHA-256 check so
// offset shifts remain supported without accepting arbitrary fragments.
func findAudioFragmentOffset(old []byte) (int, error) {
	if len(old) < audioFragLen || len(old) > maxClientBytes {
		return 0, fmt.Errorf("basis klien atau paket tidak kompatibel, update dibatalkan")
	}
	hOld := digest121(old)
	if hOld == clientV10SHA {
		return 0, fmt.Errorf("basis klien v1.0 tidak memuat fragmen audio; gunakan jalur rakit audio unit")
	}
	if off, ok := knownClientOffsets[hOld]; ok {
		if off >= 0 && off+audioFragLen <= len(old) && digest121(old[off:off+audioFragLen]) == audioFragSHA {
			return off, nil
		}
		return 0, fmt.Errorf("fragmen audio tidak cocok pada offset basis klien")
	}
	if len(old) < fragAnchorOff+fragAnchorLen {
		return 0, fmt.Errorf("basis klien atau paket tidak kompatibel, update dibatalkan")
	}
	var rh uint64
	for i := 0; i < fragAnchorLen; i++ {
		rh = rh*fragAnchorBase + uint64(old[i])
	}
	found := -1
	maxPos := len(old) - fragAnchorLen
	for pos := 0; pos <= maxPos; pos++ {
		if rh == fragAnchorRK {
			fragStart := pos - fragAnchorOff
			if fragStart >= 0 && fragStart+audioFragLen <= len(old) {
				if digest121(old[fragStart:fragStart+audioFragLen]) == audioFragSHA {
					if found >= 0 && found != fragStart {
						return 0, fmt.Errorf("offset fragmen audio ambigu pada basis klien")
					}
					found = fragStart
				}
			}
		}
		if pos == maxPos {
			break
		}
		rh = (rh-uint64(old[pos])*fragAnchorPow)*fragAnchorBase + uint64(old[pos+fragAnchorLen])
	}
	if found < 0 {
		return 0, fmt.Errorf("basis klien atau paket tidak kompatibel, update dibatalkan")
	}
	return found, nil
}

func assemble121(old, delta []byte) ([]byte, error) {
	if err := validateDelta121(delta); err != nil {
		return nil, err
	}
	offset, err := findAudioFragmentOffset(old)
	if err != nil {
		return nil, err
	}
	b := append(delta[:audioSpliceOff:audioSpliceOff], old[offset:offset+audioFragLen]...)
	b = append(b, delta[audioSpliceOff:]...)
	if len(b) != clientTotalLen || digest121(b) != targetSHA {
		return nil, fmt.Errorf("SHA256 klien tidak cocok")
	}
	return b, nil
}

// assembleV10 builds the v1.2.1 client for original v1.0 units (which do not
// embed the audio fragment) using the unit's verified legacyTone MP3,
// fresh121.gz (.welcome bound to p.Pack & p.Welcome), and the bound delta,
// matching make121 without modifying fresh.go.
func assembleV10(fwDir string, toneMP3, delta []byte, decode func([]byte) ([]byte, error)) ([]byte, string, error) {
	if err := validateDelta121(delta); err != nil {
		return nil, "", err
	}
	if decode == nil {
		return nil, "", fmt.Errorf("decoder audio tidak tersedia")
	}
	p, err := profile()
	if err != nil {
		return nil, "", err
	}
	if len(toneMP3) == 0 || digest121(toneMP3) != p.Tone {
		return nil, "", fmt.Errorf("audio boot unit (legacyTone) tidak valid atau tidak sesuai profil")
	}
	packBytes, err := os.ReadFile(filepath.Join(fwDir, "fresh121.gz"))
	if err != nil || digest121(packBytes) != p.Pack {
		return nil, "", fmt.Errorf("SHA256 fresh121.gz salah atau berkas hilang untuk migrasi v1.0")
	}
	assets := map[string]string{".welcome": p.Welcome}
	for n, t := range p.F {
		if t.S == "" {
			assets[n] = t.H
		}
	}
	local, err := select121(bytes.NewReader(packBytes), assets, false)
	if err != nil {
		return nil, "", fmt.Errorf("verifikasi fresh121.gz gagal untuk migrasi v1.0: %w", err)
	}
	welcome := local[".welcome"]
	if len(welcome) != audioWelcomeLen || digest121(welcome) != p.Welcome {
		return nil, "", fmt.Errorf("aset .welcome pada fresh121.gz tidak valid")
	}
	pcm, err := decode(toneMP3)
	if err != nil {
		return nil, "", err
	}
	if len(pcm) != audioPCMLen {
		return nil, "", fmt.Errorf("panjang audio hasil dekode tidak sesuai (%d)", len(pcm))
	}
	b := append(delta[:audioSpliceOff:audioSpliceOff], pcm...)
	b = append(b, welcome...)
	b = append(b, delta[audioSpliceOff:]...)
	actualSHA := digest121(b)
	if len(b) != clientTotalLen || !isAllowedTargetSHA(actualSHA) {
		return nil, "", fmt.Errorf("SHA256 hasil rakit v1.0 tidak termasuk target yang diizinkan (%s)", actualSHA[:16])
	}
	return b, actualSHA, nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func hasWindowsDrivePrefix(s string) bool {
	return len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':'
}

func hasUnsafeTrailingDotOrSpace(s string) bool {
	return strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ")
}

func parentDirs(p string) []string {
	var out []string
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		out = append(out, d)
	}
	return out
}

// validateCheckpointEntryPath enforces strict TAR safety rules for checkpoint
// archives while permitting inert regular files under var/ whose POSIX basename
// contains literal backslashes (never extracted or used).
func validateCheckpointEntryPath(rawName string, typeflag byte) (clean, normAlias string, hasBackslash bool, skip bool, err error) {
	if rawName == "" || strings.ContainsAny(rawName, "\r\n\x00") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	if strings.HasPrefix(rawName, "/") || strings.HasPrefix(rawName, "\\") || hasWindowsDrivePrefix(rawName) {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	if rawName == "." || rawName == "./" {
		return "", "", false, true, nil
	}
	n := strings.TrimPrefix(rawName, "./")
	if n == "" || strings.HasPrefix(n, "/") || strings.HasPrefix(n, "\\") || strings.HasPrefix(n, "./") || hasWindowsDrivePrefix(n) {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	hadTrailingSlash := strings.HasSuffix(n, "/")
	n = strings.TrimSuffix(n, "/")
	if n == "" {
		return "", "", false, true, nil
	}
	if hadTrailingSlash && strings.HasSuffix(n, "/") || strings.Contains(n, "//") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	if path.Clean(n) != n || n == "." || n == ".." || strings.HasPrefix(n, "../") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == "" || seg == "." || seg == ".." || hasWindowsDrivePrefix(seg) {
			return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
		}
	}

	if !strings.Contains(n, "\\") {
		return n, n, false, false, nil
	}

	// Only regular files strictly under var/ may carry literal backslashes, and
	// only inside the final POSIX basename component (never in parent dirs).
	if typeflag != tar.TypeReg || hadTrailingSlash || !strings.HasPrefix(n, "var/") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	dir, base := path.Split(n)
	if !strings.HasPrefix(dir, "var/") || strings.Contains(dir, "\\") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	if base == "" || strings.Trim(base, "\\") == "" || strings.HasPrefix(base, "\\") || strings.HasSuffix(base, "\\") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	if strings.Contains(base, ":") || hasUnsafeTrailingDotOrSpace(base) {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}

	parts := strings.Split(base, "\\")
	var normParts []string
	for _, part := range parts {
		// Consecutive literal backslashes produce empty inner parts; reject "." / "..",
		// drive prefixes, and Windows trailing dot/space aliases on every token.
		if part == "" {
			continue
		}
		if part == "." || part == ".." || hasWindowsDrivePrefix(part) || hasUnsafeTrailingDotOrSpace(part) {
			return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
		}
		normParts = append(normParts, part)
	}
	if len(normParts) == 0 {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	normAlias = dir + strings.Join(normParts, "/")
	if path.Clean(normAlias) != normAlias || !strings.HasPrefix(normAlias, "var/") {
		return "", "", false, false, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
	}
	return n, normAlias, true, false, nil
}

// checkpointDetails121 validates the Tier 4 checkpoint archive:
//   - regular non-symlink mtd1-system-backup.tar.gz within safety bounds
//   - rejects path traversal (including after backslash normalization), drive
//     prefixes, unsafe dot entries, duplicate/alias collisions, backslashes on
//     sensitive/non-var paths or directory components, and symlinked/non-dir
//     parents of used or inert backslash paths
//   - permits inert regular files under var/ with literal backslashes in their
//     POSIX basename without reading or extracting them
//   - requires etc/clova-release, etc/init.d/S99xiaozhi, and ELF
//     usr/local/bin/clova-xiaozhi-v2 as regular non-empty non-symlink files
//     (does NOT require the 3 old vendor files)
//   - captures optional regular legacyTone MP3 for v1.0 migration.
func checkpointDetails121(dir string) (checkpointInfo121, error) {
	var info checkpointInfo121
	tarPath := filepath.Join(dir, system121)
	st, err := os.Lstat(tarPath)
	if err != nil || !st.Mode().IsRegular() {
		return info, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint hilang atau bukan berkas biasa")
	}
	f, e := os.Open(tarPath)
	if e != nil {
		return info, e
	}
	defer f.Close()
	z, e := gzip.NewReader(f)
	if e != nil {
		return info, e
	}
	defer z.Close()
	raw := &io.LimitedReader{R: z, N: maxCheckpointBytes}
	t := tar.NewReader(raw)

	const (
		relPath    = "etc/clova-release"
		initPath   = "etc/init.d/S99xiaozhi"
		clientPath = "usr/local/bin/clova-xiaozhi-v2"
	)
	need := map[string]bool{relPath: true, initPath: true}
	seen := map[string]bool{}
	seenNorm := map[string]bool{}
	seenFoldAll := map[string]bool{}
	seenFoldBS := map[string]bool{}
	entryTypes := map[string]byte{}
	entrySizes := map[string]int64{}
	entryModes := map[string]int64{}
	entryLinks := map[string]string{}
	var wakewordJSON, configJSON []byte
	var hasWakewordJSON, hasConfigJSON bool
	var checkParents []string
	var usedTone, hasOptXiaozhi, hasOptMWW bool

	for i := 0; ; i++ {
		h, e := t.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return info, e
		}
		if i > maxCheckpointFiles {
			return info, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint tidak aman")
		}
		n, normAlias, hasBS, skip, perr := validateCheckpointEntryPath(h.Name, h.Typeflag)
		if perr != nil {
			return info, perr
		}
		if skip {
			continue
		}
		if seen[n] {
			if n == clientPath {
				return info, fmt.Errorf("duplikat klien")
			}
			return info, fmt.Errorf("UPDATE-CHECKPOINT duplikat entri checkpoint: %s", n)
		}
		fold := strings.ToLower(normAlias)
		if seenNorm[normAlias] || (hasBS && seenFoldAll[fold]) || seenFoldBS[fold] {
			return info, fmt.Errorf("UPDATE-CHECKPOINT alias entri checkpoint tidak aman")
		}
		seen[n] = true
		seenNorm[normAlias] = true
		seenFoldAll[fold] = true
		if hasBS {
			if h.Size < 0 || h.Size > maxCheckpointBytes {
				return info, fmt.Errorf("UPDATE-CHECKPOINT ukuran entri arsip tidak valid")
			}
			seenFoldBS[fold] = true
			checkParents = append(checkParents, parentDirs(n)...)
			// Inert regular file under var/ is intentionally skipped (never extracted/buffered).
			continue
		}
		if n == ".update121" || strings.HasPrefix(n, ".update121/") {
			info.hasStaleUpdateDir = true
		}
		if strings.HasPrefix(n, "opt/xiaozhi/") {
			hasOptXiaozhi = true
		}
		if strings.HasPrefix(n, "opt/mww/") {
			hasOptMWW = true
		}
		entryTypes[n] = h.Typeflag
		entrySizes[n] = h.Size
		entryModes[n] = h.Mode
		if h.Typeflag == tar.TypeSymlink {
			entryLinks[n] = h.Linkname
		}

		switch n {
		case "etc/xiaozhi/wakeword.json":
			hasWakewordJSON = true
			if h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size <= maxReleaseBytes {
				data, rerr := io.ReadAll(t)
				if rerr != nil {
					return info, rerr
				}
				wakewordJSON = data
			}
		case "etc/xiaozhi/config.json":
			hasConfigJSON = true
			if h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size <= 256<<10 {
				data, rerr := io.ReadAll(t)
				if rerr != nil {
					return info, rerr
				}
				configJSON = data
			}
		case relPath:
			if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxReleaseBytes {
				return info, fmt.Errorf("UPDATE-CHECKPOINT penanda %s bukan berkas reguler non-kosong", n)
			}
			data, rerr := io.ReadAll(t)
			if rerr != nil {
				return info, rerr
			}
			info.release = data
			delete(need, n)
		case initPath:
			if h.Typeflag != tar.TypeReg || h.Size <= 0 {
				return info, fmt.Errorf("UPDATE-CHECKPOINT penanda %s bukan berkas reguler non-kosong", n)
			}
			delete(need, n)
		case clientPath:
			if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxClientBytes {
				return info, fmt.Errorf("UPDATE-CHECKPOINT klien %s bukan berkas reguler valid", n)
			}
			data, rerr := io.ReadAll(t)
			if rerr != nil {
				return info, rerr
			}
			info.client = data
		case legacyTone:
			if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxToneBytes {
				return info, fmt.Errorf("UPDATE-CHECKPOINT audio boot %s bukan berkas reguler valid", n)
			}
			data, rerr := io.ReadAll(t)
			if rerr != nil {
				return info, rerr
			}
			info.legacyTone = data
			usedTone = true
		}
	}
	if _, err := io.Copy(io.Discard, raw); err != nil {
		return info, err
	}
	if raw.N == 0 {
		return info, fmt.Errorf("UPDATE-CHECKPOINT arsip checkpoint terlalu besar")
	}
	// Reject symlinks or non-directory entries on parent directories of used
	// paths and any permitted inert backslash entry under var/.
	requiredParents := append(parentDirs(relPath), parentDirs(initPath)...)
	requiredParents = append(requiredParents, parentDirs(clientPath)...)
	if usedTone {
		requiredParents = append(requiredParents, parentDirs(legacyTone)...)
	}
	requiredParents = append(requiredParents, checkParents...)
	checked := map[string]bool{}
	for _, parent := range requiredParents {
		if checked[parent] {
			continue
		}
		checked[parent] = true
		if tf, exists := entryTypes[parent]; exists && tf != tar.TypeDir {
			return info, fmt.Errorf("UPDATE-CHECKPOINT direktori induk tidak aman: %s", parent)
		}
	}
	if len(need) != 0 || info.client == nil {
		return info, fmt.Errorf("checkpoint belum memenuhi syarat Tier 4")
	}
	if err := validateClientELF(info.client); err != nil {
		return info, fmt.Errorf("checkpoint belum memenuhi syarat Tier 4: %w", err)
	}
	if seen["etc/inittab"] || hasOptXiaozhi || hasOptMWW {
		if err := validateCrossLayoutRuntimeDeps(entryTypes, entrySizes, entryModes, entryLinks, hasWakewordJSON, wakewordJSON, hasConfigJSON, configJSON); err != nil {
			return info, err
		}
	}
	return info, nil
}

// validateCrossLayoutRuntimeDeps verifies the actual runtime dependencies used
// by target v1.2.1 clients across both split-usr (v1.0/v1.1/v1.2) and merged-usr
// (Fresh RC6/RC6.1) layouts without requiring obsolete vendor files or optional
// additions (such as jarvis.tflite or clova-wifi) absent in v1.0.
func validateCrossLayoutRuntimeDeps(
	types map[string]byte,
	sizes map[string]int64,
	modes map[string]int64,
	links map[string]string,
	hasWakewordJSON bool,
	wakewordJSON []byte,
	hasConfigJSON bool,
	configJSON []byte,
) error {
	isRegNonEmpty := func(p string) bool {
		tf, ok := types[p]
		return ok && tf == tar.TypeReg && sizes[p] > 0
	}
	checkParents := func(p string) error {
		for _, parent := range parentDirs(p) {
			if tf, exists := types[parent]; exists && tf != tar.TypeDir {
				return fmt.Errorf("UPDATE-CHECKPOINT direktori induk tidak aman: %s", parent)
			}
		}
		return nil
	}
	checkSymOrReg := func(p string, allowedTargets map[string]string) bool {
		if isRegNonEmpty(p) {
			return true
		}
		if tf, ok := types[p]; ok && tf == tar.TypeSymlink {
			if reqFile, allowed := allowedTargets[links[p]]; allowed {
				return isRegNonEmpty(reqFile)
			}
		}
		return false
	}

	// 1. BusyBox & /bin/sh across split-usr (bin/) and merged-usr (usr/bin/).
	var shellPaths []string
	hasSplitBB := isRegNonEmpty("bin/busybox")
	hasMergedBB := isRegNonEmpty("usr/bin/busybox")
	if !hasSplitBB && !hasMergedBB {
		return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap: busybox")
	}
	if hasSplitBB {
		shellPaths = append(shellPaths, "bin/busybox")
	}
	if hasMergedBB {
		shellPaths = append(shellPaths, "usr/bin/busybox")
	}
	shSplitOK := checkSymOrReg("bin/sh", map[string]string{
		"busybox":          "bin/busybox",
		"./busybox":        "bin/busybox",
		"/bin/busybox":     "bin/busybox",
		"usr/bin/busybox":  "usr/bin/busybox",
		"/usr/bin/busybox": "usr/bin/busybox",
	})
	shMergedOK := checkSymOrReg("usr/bin/sh", map[string]string{
		"busybox":          "usr/bin/busybox",
		"./busybox":        "usr/bin/busybox",
		"/usr/bin/busybox": "usr/bin/busybox",
		"../bin/busybox":   "bin/busybox",
		"/bin/busybox":     "bin/busybox",
	})
	if !shSplitOK && !shMergedOK {
		return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap: shell sh")
	}
	if shSplitOK {
		shellPaths = append(shellPaths, "bin/sh")
	}
	if shMergedOK {
		shellPaths = append(shellPaths, "usr/bin/sh")
	}

	// 2. musl dynamic loader across split-usr (lib/) and merged-usr (usr/lib/).
	hasSplitMusl := isRegNonEmpty("lib/ld-musl-armhf.so.1")
	hasMergedMusl := isRegNonEmpty("usr/lib/ld-musl-armhf.so.1")
	if !hasSplitMusl && !hasMergedMusl {
		return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap: ld-musl-armhf.so.1")
	}
	if hasSplitMusl {
		shellPaths = append(shellPaths, "lib/ld-musl-armhf.so.1")
	}
	if hasMergedMusl {
		shellPaths = append(shellPaths, "usr/lib/ld-musl-armhf.so.1")
	}

	// 3. Regular runtime binaries, models, sounds, and ALSA config shared across v1.0..RC6.1.
	requiredReg := []string{
		"usr/bin/arecord",
		"usr/bin/aplay",
		"usr/bin/pcm2opus",
		"usr/bin/opus2pcm",
		"opt/xiaozhi/bin/aplay",
		"opt/xiaozhi/bin/pcm2opus",
		"opt/xiaozhi/bin/opus2pcm",
		"opt/xiaozhi/lib/libasound.so.2.0.0",
		"opt/xiaozhi/share/alsa/alsa.conf",
		"opt/xiaozhi/sounds/greet.raw",
		"opt/xiaozhi/sounds/goodbye.raw",
		"usr/bin/kws_stdin",
		"opt/mww/bin/kws_stdin",
		"opt/mww/lib/ld-linux-aarch64.so.1",
		"opt/mww/lib/libc.so.6",
		"opt/mww/lib/libdl.so.2",
		"opt/mww/lib/libgcc_s.so.1",
		"opt/mww/lib/libm.so.6",
		"opt/mww/lib/libpthread.so.0",
		"opt/mww/lib/librt.so.1",
		"opt/mww/lib/libstdc++.so.6",
		"opt/mww/lib/libtensorflowlite_c.so",
		"opt/mww/model/alexa.tflite",
		"opt/mww/model/alexa.json",
		"opt/bt/bin/clova-bt-ctl",
		"usr/local/bin/clova-led",
	}
	for _, p := range requiredReg {
		if !isRegNonEmpty(p) {
			if strings.HasPrefix(p, "opt/mww/") || p == "usr/bin/kws_stdin" {
				return fmt.Errorf("UPDATE-CHECKPOINT microWakeWord tidak lengkap atau tidak valid: %s", p)
			}
			return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap atau tidak valid: %s", p)
		}
		shellPaths = append(shellPaths, p)
	}

	// 3b. Executable bits required for microWakeWord & Xiaozhi supervisor.
	for _, p := range []string{
		"opt/mww/bin/kws_stdin",
		"opt/mww/lib/ld-linux-aarch64.so.1",
		"opt/mww/lib/libc.so.6",
		"usr/bin/kws_stdin",
		"etc/init.d/S99xiaozhi",
	} {
		if modes[p]&0o111 == 0 {
			return fmt.Errorf("UPDATE-CHECKPOINT izin eksekusi microWakeWord tidak valid: %s (mode=%#o)", p, modes[p]&0o777)
		}
	}

	// 3c. Optional wakeword.json and config.json validation without echoing sensitive values.
	if hasWakewordJSON {
		if !isRegNonEmpty("etc/xiaozhi/wakeword.json") || len(wakewordJSON) == 0 {
			return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: etc/xiaozhi/wakeword.json")
		}
		var doc struct {
			WakeWord string `json:"wake_word"`
		}
		if err := json.Unmarshal(wakewordJSON, &doc); err != nil {
			return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: format JSON wakeword.json rusak")
		}
		selected, err := NormalizeWakeWord(doc.WakeWord)
		if err != nil {
			return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: model wake word tidak dikenal")
		}
		if selected != "" && selected != DefaultWakeWord {
			for _, ext := range []string{".tflite", ".json"} {
				mp := "opt/mww/model/" + selected + ext
				if !isRegNonEmpty(mp) {
					return fmt.Errorf("UPDATE-CHECKPOINT microWakeWord tidak lengkap atau tidak valid: %s", mp)
				}
				shellPaths = append(shellPaths, mp)
			}
		}
		shellPaths = append(shellPaths, "etc/xiaozhi/wakeword.json")
	}
	if hasConfigJSON {
		if !isRegNonEmpty("etc/xiaozhi/config.json") || len(configJSON) == 0 {
			return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: etc/xiaozhi/config.json")
		}
		var rawCfg map[string]any
		if err := json.Unmarshal(configJSON, &rawCfg); err != nil || rawCfg == nil {
			return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: format JSON config.json rusak")
		}
		if v, ok := rawCfg["wake_cutoff"]; ok && v != nil {
			f, okNum := v.(float64)
			if !okNum || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > 1 {
				return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: nilai wake_cutoff di luar rentang")
			}
		}
		if v, ok := rawCfg["wake_window"]; ok && v != nil {
			f, okNum := v.(float64)
			if !okNum || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 || f > 50 || math.Trunc(f) != f {
				return fmt.Errorf("UPDATE-CHECKPOINT konfigurasi microWakeWord tidak valid: nilai wake_window di luar rentang")
			}
		}
		shellPaths = append(shellPaths, "etc/xiaozhi/config.json")
	}

	// 4. Symlink-or-regular audio entries used by target wrappers.
	if !checkSymOrReg("opt/xiaozhi/bin/arecord", map[string]string{
		"aplay":                 "opt/xiaozhi/bin/aplay",
		"./aplay":               "opt/xiaozhi/bin/aplay",
		"/opt/xiaozhi/bin/aplay": "opt/xiaozhi/bin/aplay",
	}) {
		return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap atau tidak valid: opt/xiaozhi/bin/arecord")
	}
	if !checkSymOrReg("opt/xiaozhi/lib/libasound.so.2", map[string]string{
		"libasound.so.2.0.0":                 "opt/xiaozhi/lib/libasound.so.2.0.0",
		"./libasound.so.2.0.0":               "opt/xiaozhi/lib/libasound.so.2.0.0",
		"/opt/xiaozhi/lib/libasound.so.2.0.0": "opt/xiaozhi/lib/libasound.so.2.0.0",
	}) {
		return fmt.Errorf("UPDATE-CHECKPOINT dependensi runtime tidak lengkap atau tidak valid: opt/xiaozhi/lib/libasound.so.2")
	}
	shellPaths = append(shellPaths, "opt/xiaozhi/bin/arecord", "opt/xiaozhi/lib/libasound.so.2")

	for _, p := range shellPaths {
		if err := checkParents(p); err != nil {
			return err
		}
	}
	return nil
}

func checkpoint121(dir string) ([]byte, error) {
	info, err := checkpointDetails121(dir)
	if err != nil {
		return nil, err
	}
	return info.client, nil
}

const (
	// Clova ON+ mtd1 NAND geometry: 128 KiB PEB minus 4 KiB EC/VID headers = 124 KiB LEB.
	ubifsLEBKiB           = 124
	ubifsLEBBytes         = ubifsLEBKiB * 1024 // 126976 B
	ubifsBlockBytes       = 4096
	ubifsDataNodeHdrBytes = 48   // UBIFS common (24 B) + data node (24 B) header
	ubifsStageMetaBytes   = 2048 // .update121 directory + 2 staged inodes + dentries
	ubifsCommitMetaLEBs   = 2    // hardlink .update121/old + rename/unlink/commit journal
	ubifsMinOverheadLEBs  = 4    // minimum TNC/B-tree index + write-buffer overhead
	ubifsGCReserveLEBs    = 24   // 2976 KiB (~2.9 MiB) GC headroom on mtd1
)

type updateSpacePlan struct {
	LEBKiB          int
	ClientLEBs      int
	ReleaseLEBs     int
	StagedDataKiB   int
	StagedMetaKiB   int
	CommitMetaKiB   int
	OverheadKiB     int
	GCReserveKiB    int
	PreStageMinKiB  int
	PostStageMinKiB int
}

func ceilDivInt(n, d int) int { return (n + d - 1) / d }

// calcUpdateSpace121 calculates UBIFS staging and pre-commit space requirements
// in 124 KiB LEBs for ONLY the newly staged client and release files (never
// double-counting existing live files), plus per-file node headers, metadata,
// UBIFS indexing overhead, and GC reserve.
func calcUpdateSpace121(clientBytes, releaseBytes int) (updateSpacePlan, error) {
	if clientBytes <= 0 || releaseBytes <= 0 {
		return updateSpacePlan{}, fmt.Errorf("UPDATE-STAGE ukuran staging tidak valid (client=%d, release=%d)", clientBytes, releaseBytes)
	}
	clientLEBs := ceilDivInt(clientBytes, ubifsLEBBytes)
	releaseLEBs := ceilDivInt(releaseBytes, ubifsLEBBytes)
	stagedDataLEBs := clientLEBs + releaseLEBs

	dataNodes := ceilDivInt(clientBytes, ubifsBlockBytes) + ceilDivInt(releaseBytes, ubifsBlockBytes)
	stagedMetaLEBs := ceilDivInt(dataNodes*ubifsDataNodeHdrBytes+ubifsStageMetaBytes, ubifsLEBBytes)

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

func updatePreflight121(hash string, clientBytes, releaseBytes int) string {
	plan, err := calcUpdateSpace121(clientBytes, releaseBytes)
	if err != nil {
		return fmt.Sprintf("echo %q >&2; exit 1", err.Error())
	}
	return fmt.Sprintf(mount121,
		plan.PreStageMinKiB, plan.PreStageMinKiB,
		plan.PreStageMinKiB, plan.PostStageMinKiB,
		plan.StagedDataKiB, plan.StagedMetaKiB+plan.CommitMetaKiB,
		plan.OverheadKiB, plan.GCReserveKiB, plan.LEBKiB,
		hash)
}

func postStageCheck121(postStageMinKiB int) string {
	return fmt.Sprintf(postStage121, postStageMinKiB, postStageMinKiB, postStageMinKiB)
}

const mount121 = `
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
umount /mnt/sys 2>/dev/null || true
ubidetach -m 1 2>/dev/null || true
ubiattach -m 1 || fail ATTACH "Gagal menghubungkan UBI mtd1"
mkdir -p /mnt/sys || fail DIR "Tidak dapat membuat titik mount"
mount -t ubifs /dev/ubi0_0 /mnt/sys || fail MOUNT "Gagal memasang UBIFS"
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
for p in usr usr/local usr/local/bin etc usr/local/bin/clova-xiaozhi-v2 etc/clova-release; do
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
`

const postStage121 = `
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
test -d .update121 && test ! -L .update121 || fail STAGE "Direktori kerja .update121 tidak valid"
for p in .update121/client .update121/release; do
 test ! -L "$p" || fail LINK "Tautan tidak diizinkan: $p"
 test -f "$p" || fail FILE "Berkas staging hilang atau bukan berkas biasa: $p"
done
sync || fail SYNC "Gagal sinkronisasi berkas staging sebelum pemeriksaan ruang"
report=$(df -k .) || fail DF "Gagal membaca kapasitas UBIFS setelah staging"
free=$(echo "$report" | awk 'END {if (NF>=5 && $(NF-1) ~ /^[0-9]+%%$/) print $(NF-2)}') || fail DF "Gagal membaca hasil df setelah staging"
case "$free" in ''|*[!0-9]*) fail DF "Format kapasitas UBIFS setelah staging tidak dikenali";; esac
test "$free" -gt %d || fail POSTSPACE "Sisa $free KiB pada mtd1 setelah staging. Perlu lebih dari %d KiB sebelum commit. Update dihentikan sebelum penggantian berkas."
echo "UPDATE-POSTCAPACITY tersedia=$free KiB sisa_komit_min=%d KiB"
`

// commit121 keeps exactly two %s placeholders (actual target client SHA-256, release SHA-256).
const commit121 = `
set -e
fail(){ echo "UPDATE-$1 $2" >&2; exit 1; }
cd /mnt/sys || fail CD "Tidak dapat masuk ke volume"
echo '%s  .update121/client' | sha256sum -c - || fail HASH "Checksum berkas staging client tidak cocok"
echo '%s  .update121/release' | sha256sum -c - || fail HASH "Checksum berkas staging release tidak cocok"
sync || fail SYNC "Gagal sinkronisasi staging sebelum commit"
ln usr/local/bin/clova-xiaozhi-v2 .update121/old || fail STAGE "Gagal membuat tautan rollback klien lama"
if ! mv -f .update121/client usr/local/bin/clova-xiaozhi-v2; then
 if test -f usr/local/bin/clova-xiaozhi-v2 && test ! -L usr/local/bin/clova-xiaozhi-v2; then
  rm -f .update121/old || true
  sync || true
  fail COMMIT "Gagal memindahkan klien baru; klien lama masih utuh."
 fi
 if mv -f .update121/old usr/local/bin/clova-xiaozhi-v2; then
  sync || fail ROLLBACK "Rollback klien berhasil tetapi sync gagal. Pertahankan .update121 dan periksa perangkat."
  fail COMMIT "Gagal memindahkan klien baru; klien lama dipulihkan."
 fi
 fail ROLLBACK "Gagal memindahkan klien baru dan rollback gagal. Pertahankan .update121 dan gunakan Restore Firmware dari Backup."
fi
if ! mv -f .update121/release etc/clova-release; then
 if mv -f .update121/old usr/local/bin/clova-xiaozhi-v2; then
  sync || fail ROLLBACK "Rollback klien berhasil tetapi sync gagal. Pertahankan .update121 dan periksa perangkat."
  fail COMMIT "Gagal memasang metadata release; klien lama dipulihkan."
 fi
 fail ROLLBACK "Gagal memasang metadata release dan rollback klien gagal. Pertahankan .update121 dan gunakan Restore Firmware dari Backup."
fi
rm .update121/old || { sync || true; fail CLEANUP "Update terpasang, tetapi gagal menghapus tautan rollback .update121/old."; }
sync || fail SYNC "Update terpasang, tetapi gagal sinkronisasi UBIFS setelah commit."
`

const cleanupStagingScript121 = `
set -e
cd /mnt/sys
test -d .update121 && test ! -L .update121 || exit 1
test ! -e .update121/old && test ! -L .update121/old || exit 1
rm -f .update121/client .update121/release
rmdir .update121
`

const unmountRebootScript121 = `
set -e
sync || { echo "UPDATE-SYNC Gagal sinkronisasi sebelum melepas mtd1" >&2; exit 1; }
umount /mnt/sys || { echo "UPDATE-UNMOUNT Gagal melepas mount UBIFS /mnt/sys" >&2; exit 1; }
ubidetach -m 1 || { echo "UPDATE-UNMOUNT Gagal melepas UBI mtd1" >&2; exit 1; }
(sleep 1; reboot -f) >/dev/null 2>&1 &
`

func safeToCleanupAfterCommitErr(err error) bool {
	if err == nil {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "UPDATE-HASH ") ||
		strings.Contains(msg, "sebelum commit") ||
		strings.Contains(msg, "UPDATE-STAGE ") ||
		strings.Contains(msg, "UPDATE-COMMIT ")
}

func (c *Client) UpdateFirmware(path string, cp *BackupReceipt, vendor bool, prog ProgressFunc, logFn LogFunc) error {
	return c.UpdateFirmwareWithConfig(path, cp, vendor, UserConfig{}, prog, logFn)
}

func (c *Client) UpdateFirmwareWithConfig(path string, cp *BackupReceipt, vendor bool, cfg UserConfig, prog ProgressFunc, logFn LogFunc) error {
	return c.updateFirmwareWithDecodeAndConfig(path, cp, vendor, cfg, decode121, prog, logFn)
}

func (c *Client) updateFirmwareWithDecode(path string, cp *BackupReceipt, vendor bool, decode func([]byte) ([]byte, error), prog ProgressFunc, logFn LogFunc) error {
	return c.updateFirmwareWithDecodeAndConfig(path, cp, vendor, UserConfig{}, decode, prog, logFn)
}

func (c *Client) updateFirmwareWithDecodeAndConfig(path string, cp *BackupReceipt, vendor bool, cfg UserConfig, decode func([]byte) ([]byte, error), prog ProgressFunc, logFn LogFunc) error {
	if !vendor || filepath.Base(path) != "client-v1.2.1.delta" {
		return fmt.Errorf("wajib Tier 4")
	}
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
	if rc81Ov, rc81Err := loadRC81PublicOverlay(filepath.Dir(path), cfg.WebIntelEnabled); rc81Err != nil {
		return rc81Err
	} else if rc81Ov != nil {
		return c.updateRC81Public(rc81Ov, cpInfo, cfg, prog, logFn)
	}
	oldHash := digest121(cpInfo.client)
	if isAllowedTargetSHA(oldHash) {
		if cpInfo.hasStaleUpdateDir {
			return fmt.Errorf("UPDATE-STALE ditemukan sisa direktori .update121 pada checkpoint; pertahankan checkpoint dan periksa sesi sebelumnya (tidak ada berkas yang ditulis dan tidak ada reboot)")
		}
		if digest121(cpInfo.release) != releaseSHA {
			return fmt.Errorf("UPDATE-METADATA metadata etc/clova-release pada checkpoint belum lengkap atau tidak sesuai rilis v1.2.1; tidak ada berkas yang ditulis dan tidak ada reboot")
		}
		if logFn != nil {
			logFn(fmt.Sprintf("[UPDATE] UPDATE-UPTODATE klien sudah terbaru (sha256=%s...); tidak ada berkas yang ditulis dan perangkat tidak di-reboot.", oldHash[:12]))
		}
		if prog != nil {
			prog("Tier 4", 100, "Klien sudah terbaru (v1.2.1) - tidak ada perubahan ditulis, tidak ada reboot.")
		}
		return ErrAlreadyUpToDate
	}
	d, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	r, e := os.ReadFile(filepath.Join(filepath.Dir(path), "clova-release"))
	if e != nil || digest121(r) != releaseSHA {
		return fmt.Errorf("metadata tidak valid")
	}
	var (
		b               []byte
		actualTargetSHA string
	)
	if oldHash == clientV10SHA {
		b, actualTargetSHA, e = assembleV10(filepath.Dir(path), cpInfo.legacyTone, d, decode)
		if e != nil {
			return e
		}
		if logFn != nil {
			logFn("[UPDATE] Basis klien v1.0 terverifikasi; klien v1.2.1 dirakit memakai audio unit sendiri.")
		}
	} else {
		b, e = assemble121(cpInfo.client, d)
		if e != nil {
			return e
		}
		actualTargetSHA = digest121(b)
	}
	if len(b) != clientTotalLen || !isAllowedTargetSHA(actualTargetSHA) {
		return fmt.Errorf("SHA256 klien target tidak diizinkan")
	}
	plan, e := calcUpdateSpace121(len(b), len(r))
	if e != nil {
		return e
	}
	if prog != nil {
		prog("Tier 4", 25, "Klien terverifikasi. Menyiapkan pembaruan.")
	}
	mounted := true
	defer func() {
		if mounted {
			_, _ = c.Run("sync; umount /mnt/sys && ubidetach -m 1")
		}
	}()
	out, err := c.Run(updatePreflight121(oldHash, len(b), len(r)))
	if err != nil {
		return fmt.Errorf("pemeriksaan awal Update Firmware: %w", err)
	}
	if logFn != nil {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "UPDATE-CAPACITY ") {
				logFn(line)
			}
		}
	}
	cleanup := func() error {
		_, cerr := c.Run(cleanupStagingScript121)
		return cerr
	}
	if werr := c.writeRemoteFile("/mnt/sys/.update121/client", b, "0755"); werr != nil {
		e = fmt.Errorf("UPDATE-WRITE gagal menulis staging client: %w", werr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	if werr := c.writeRemoteFile("/mnt/sys/.update121/release", r, "0644"); werr != nil {
		e = fmt.Errorf("UPDATE-WRITE gagal menulis staging release: %w", werr)
		if cerr := cleanup(); cerr != nil {
			return fmt.Errorf("%w (cleanup staging gagal: %v)", e, cerr)
		}
		return e
	}
	postOut, postErr := c.Run(postStageCheck121(plan.PostStageMinKiB))
	if postErr != nil {
		e = fmt.Errorf("verifikasi staging Update Firmware: %w", postErr)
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
	if _, e = c.Run(fmt.Sprintf(commit121, actualTargetSHA, releaseSHA)); e != nil {
		if safeToCleanupAfterCommitErr(e) {
			if cerr := cleanup(); cerr != nil {
				return fmt.Errorf("commit Update Firmware: %w (cleanup staging gagal: %v)", e, cerr)
			}
			return fmt.Errorf("commit Update Firmware: %w", e)
		}
		if strings.Contains(e.Error(), "UPDATE-ROLLBACK ") {
			return fmt.Errorf("commit Update Firmware (rollback gagal, pertahankan .update121): %w", e)
		}
		if strings.Contains(e.Error(), "UPDATE-CLEANUP ") {
			return fmt.Errorf("finalisasi tautan rollback Update Firmware: %w", e)
		}
		if strings.Contains(e.Error(), "setelah commit") {
			return fmt.Errorf("sinkronisasi akhir Update Firmware: %w", e)
		}
		return fmt.Errorf("commit Update Firmware (status tidak pasti, pertahankan .update121): %w", e)
	}
	if cerr := cleanup(); cerr != nil {
		return fmt.Errorf("UPDATE-CLEANUP pembersihan .update121 gagal setelah commit: %w", cerr)
	}
	_, e = c.Run(unmountRebootScript121)
	if e == nil {
		mounted = false
	}
	return e
}

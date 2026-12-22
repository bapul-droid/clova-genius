package sshflash

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// BackupEntry describes a single backup or checkpoint discovered under a parent
// backup directory so the GUI can display a human-readable Restore picker.
type BackupEntry struct {
	Path            string
	Name            string
	CreatedAt       time.Time
	DateDisplay     string
	FirmwareVersion string
	Kind            string // "Full Backup" or "Checkpoint"
	DeviceIdentity  string
	HasNANDAudit    bool
	IntegrityOK     bool
	IntegrityStatus string
	DisplayLabel    string
}

type backupMetaJSON struct {
	CreatedUTC string `json:"created_utc"`
	Edition    string `json:"edition"`
	Hardware   struct {
		Compatible string `json:"compatible"`
		Model      string `json:"model"`
	} `json:"hardware"`
	FilesSHA256 map[string]string `json:"files_sha256"`
}

var backupFolderTSRe = regexp.MustCompile(`(\d{8})-(\d{6})`)

// ScanBackupEntries scans rootDir (and its direct subdirectories) for Clova
// backups and checkpoints, returning them sorted newest-first.
func ScanBackupEntries(rootDir string) ([]BackupEntry, error) {
	rootDir = strings.TrimSpace(rootDir)
	if rootDir == "" {
		return nil, nil
	}
	info, err := os.Stat(rootDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("bukan direktori: %s", rootDir)
	}

	var candidateDirs []string
	seen := make(map[string]bool)
	addDir := func(d string) {
		clean := filepath.Clean(d)
		if seen[clean] {
			return
		}
		if isRegularFile(filepath.Join(clean, backupManifestName)) && isRegularFile(filepath.Join(clean, system121)) {
			seen[clean] = true
			candidateDirs = append(candidateDirs, clean)
		}
	}

	addDir(rootDir)
	entries, err := os.ReadDir(rootDir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			addDir(filepath.Join(rootDir, e.Name()))
		}
	}

	out := make([]BackupEntry, 0, len(candidateDirs))
	for _, dir := range candidateDirs {
		out = append(out, inspectBackupEntry(dir))
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func inspectBackupEntry(dir string) BackupEntry {
	name := filepath.Base(dir)
	entry := BackupEntry{
		Path:            dir,
		Name:            name,
		FirmwareVersion: "Tidak diketahui",
		Kind:            "Checkpoint",
		DeviceIdentity:  "AXG",
	}

	hasAudit := isRegularFile(filepath.Join(dir, auditReportName))
	hasMTD2 := isRegularFile(filepath.Join(dir, "mtd2-ecc.bin"))
	entry.HasNANDAudit = hasAudit
	if hasMTD2 || hasAudit || strings.HasPrefix(name, "clova-full-backup-") {
		entry.Kind = "Full Backup"
	}

	// 1. Metadata & timestamp
	var meta backupMetaJSON
	if raw, err := os.ReadFile(filepath.Join(dir, "metadata.json")); err == nil {
		if json.Unmarshal(raw, &meta) == nil {
			if meta.CreatedUTC != "" {
				if ts, err := time.Parse(time.RFC3339, meta.CreatedUTC); err == nil {
					entry.CreatedAt = ts.Local()
				}
			}
		}
	}
	if entry.CreatedAt.IsZero() {
		if m := backupFolderTSRe.FindStringSubmatch(name); len(m) == 3 {
			if ts, err := time.ParseInLocation("20060102-150405", m[1]+"-"+m[2], time.Local); err == nil {
				entry.CreatedAt = ts
			}
		}
	}
	if entry.CreatedAt.IsZero() {
		if st, err := os.Stat(filepath.Join(dir, system121)); err == nil {
			entry.CreatedAt = st.ModTime()
		}
	}
	if !entry.CreatedAt.IsZero() {
		entry.DateDisplay = entry.CreatedAt.Format("2006-01-02 15:04")
	} else {
		entry.DateDisplay = "????-??-?? ??:??"
	}

	// 2. Device identity (fast local read: mtd2-ecc.bin 1 MiB or user-config-checkpoint.tar.gz)
	entry.DeviceIdentity = inspectBackupDeviceIdentity(dir, &meta)

	// 3. Firmware version from etc/clova-release inside mtd1-system-backup.tar.gz
	if fwVer := inspectBackupFirmwareVersion(filepath.Join(dir, system121)); fwVer != "" {
		entry.FirmwareVersion = fwVer
	}

	// 4. Fast structural integrity check of SHA256SUMS.txt (every listed file exists & non-empty)
	ok, status := checkBackupManifestStructure(dir, hasAudit)
	entry.IntegrityOK = ok
	entry.IntegrityStatus = status

	entry.DisplayLabel = fmt.Sprintf("%s | %s | %s | %s | %s",
		entry.DateDisplay,
		entry.FirmwareVersion,
		entry.Kind,
		entry.DeviceIdentity,
		entry.IntegrityStatus,
	)
	return entry
}

func inspectBackupDeviceIdentity(dir string, meta *backupMetaJSON) string {
	mtd2Path := filepath.Join(dir, "mtd2-ecc.bin")
	if b, err := os.ReadFile(mtd2Path); err == nil && len(b) > 0 {
		if sn := ExtractMTD2Serial(b); sn != "" {
			if dig := UBIIdentityDigestHex(b); len(dig) >= 8 {
				return fmt.Sprintf("SN:%s (%s)", sn, dig[:8])
			}
			return "SN:" + sn
		}
		if dig := UBIIdentityDigestHex(b); len(dig) >= 8 {
			return "mtd2:" + dig[:8]
		}
	}
	// Fallback for checkpoints without mtd2-ecc.bin: inspect user-config-checkpoint.tar.gz (1-5 KiB)
	cfgTar := filepath.Join(dir, "user-config-checkpoint.tar.gz")
	if cid := readSmallTarFile(cfgTar, "etc/xiaozhi/client-id"); cid != "" {
		cid = strings.TrimSpace(cid)
		if len(cid) > 8 {
			cid = cid[:8]
		}
		return "ID:" + cid
	}
	if meta != nil && strings.Contains(meta.Hardware.Compatible, "a113") {
		return "Clova-A113"
	}
	return "AXG"
}

func inspectBackupFirmwareVersion(tarGzPath string) string {
	raw := readSmallTarFile(tarGzPath, "etc/clova-release")
	if raw == "" {
		return "Stock/Pabrik"
	}
	var ver, edition string
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "CLOVA_VERSION=") {
			ver = strings.Trim(strings.TrimPrefix(line, "CLOVA_VERSION="), `"' `)
		} else if strings.HasPrefix(line, "CLOVA_EDITION=") {
			edition = strings.Trim(strings.TrimPrefix(line, "CLOVA_EDITION="), `"' `)
		}
	}
	if ver != "" {
		return ver
	}
	if edition != "" {
		return edition
	}
	return "Xiaozhi"
}

func readSmallTarFile(tarGzPath, wantRel string) string {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return ""
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	wantRel = strings.TrimPrefix(wantRel, "./")
	for {
		hdr, err := tr.Next()
		if err != nil {
			return ""
		}
		clean := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		clean = strings.TrimPrefix(clean, "/")
		if clean == wantRel && hdr.Typeflag == tar.TypeReg {
			b, err := io.ReadAll(io.LimitReader(tr, 8192))
			if err != nil {
				return ""
			}
			return string(b)
		}
	}
}

func checkBackupManifestStructure(dir string, hasAudit bool) (bool, string) {
	f, err := os.Open(filepath.Join(dir, backupManifestName))
	if err != nil {
		return false, "KORUP (SHA256SUMS hilang)"
	}
	defer f.Close()

	count := 0
	hasSystem := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || len(fields[0]) != 64 {
			return false, "KORUP (format SHA256SUMS)"
		}
		rel := strings.TrimPrefix(fields[1], "*")
		if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
			return false, "KORUP (path tidak aman)"
		}
		st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || st.IsDir() || st.Size() == 0 {
			return false, fmt.Sprintf("TIDAK LENGKAP (%s)", filepath.Base(rel))
		}
		if rel == system121 {
			hasSystem = true
		}
		count++
	}
	if count == 0 || !hasSystem {
		return false, "TIDAK LENGKAP (mtd1-system hilang)"
	}
	if hasAudit {
		return true, fmt.Sprintf("OK (%d berkas +ECC)", count)
	}
	return true, fmt.Sprintf("OK (%d berkas, ECC induk)", count)
}

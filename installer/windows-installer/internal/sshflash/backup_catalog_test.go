package sshflash

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTarGzFile(t *testing.T, dst string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
}

func catalogSHA256Hex(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeSums(t *testing.T, dir string, names []string) {
	t.Helper()
	var sb strings.Builder
	for _, n := range names {
		sb.WriteString(catalogSHA256Hex(t, filepath.Join(dir, n)) + "  " + n + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(sb.String()), 0644); err != nil {
		t.Fatalf("write SHA256SUMS.txt: %v", err)
	}
}

func TestScanBackupEntriesAndCheckpointSiblingHistoricalECC(t *testing.T) {
	root := t.TempDir()

	// Create Full Backup (unit A) with verified nand-audit.txt containing block 414 ECC
	fullDir := filepath.Join(root, "clova-full-backup-20261222-122820")
	if err := os.MkdirAll(fullDir, 0755); err != nil {
		t.Fatal(err)
	}
	mtd2UnitA := append([]byte("UBI#\x01\x00\x00\x00unit-A-serial-12345"), make([]byte, 256)...)
	if err := os.WriteFile(filepath.Join(fullDir, "mtd2-ecc.bin"), mtd2UnitA, 0644); err != nil {
		t.Fatal(err)
	}
	writeTarGzFile(t, filepath.Join(fullDir, "mtd1-system-backup.tar.gz"), map[string]string{
		"etc/clova-release": "CLOVA_VERSION=\"1.4.0-hybrid\"\nCLOVA_EDITION=\"Clova Genius v1.4.0 Hybrid\"\n",
	})
	auditBody := strings.Join([]string{
		"MTD0_BADBLOCK_TOTAL=0",
		"MTD1_BADBLOCK_TOTAL=0",
		"MTD1_EC_ECC_ERR block=414 offset=0x033c0000 r=2048 errno=0 failed_delta=4",
		"MTD1_UBI_SCAN good_ec=895 good_vid=395 empty_ec=0 ec_ecc_err=1 ecc_failed_before=40 ecc_failed_after=44 ecc_corrected_delta=0",
		"MTD2_BADBLOCK_TOTAL=0",
		"MTD3_BADBLOCK_TOTAL=0",
		"NAND_AUDIT_RO_OK",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(fullDir, "nand-audit.txt"), []byte(auditBody), 0644); err != nil {
		t.Fatal(err)
	}
	writeSums(t, fullDir, []string{"mtd1-system-backup.tar.gz", "mtd2-ecc.bin", "nand-audit.txt"})

	// Create Checkpoint (newer, no nand-audit.txt, no mtd2-ecc.bin)
	cpDir := filepath.Join(root, "clova-checkpoint-20261222-124603")
	if err := os.MkdirAll(cpDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTarGzFile(t, filepath.Join(cpDir, "mtd1-system-backup.tar.gz"), map[string]string{
		"etc/clova-release": "CLOVA_VERSION=\"1.2.1-rc8.1\"\n",
	})
	writeSums(t, cpDir, []string{"mtd1-system-backup.tar.gz"})

	// 1. ScanBackupEntries should find both, sorted newest-first, with metadata & OK integrity
	entries, err := ScanBackupEntries(root)
	if err != nil {
		t.Fatalf("ScanBackupEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Name != "clova-checkpoint-20261222-124603" || entries[0].Kind != "Checkpoint" || !entries[0].IntegrityOK {
		t.Fatalf("unexpected newest entry: %+v", entries[0])
	}
	if !strings.Contains(entries[0].FirmwareVersion, "1.2.1-rc8.1") {
		t.Fatalf("expected checkpoint firmware version 1.2.1-rc8.1, got %q", entries[0].FirmwareVersion)
	}
	if entries[1].Name != "clova-full-backup-20261222-122820" || entries[1].Kind != "Full Backup" || !entries[1].IntegrityOK || !entries[1].HasNANDAudit {
		t.Fatalf("unexpected full backup entry: %+v", entries[1])
	}
	if !strings.Contains(entries[1].FirmwareVersion, "1.4.0-hybrid") {
		t.Fatalf("expected full backup firmware version 1.4.0-hybrid, got %q", entries[1].FirmwareVersion)
	}

	// 2. Historical ECC lookup starting ONLY from cpDir must discover sibling fullDir
	cands := historicalBackupCandidates(cpDir)
	foundSibling := false
	for _, c := range cands {
		if c == fullDir {
			foundSibling = true
		}
	}
	if !foundSibling {
		t.Fatalf("expected sibling full backup %s in historicalBackupCandidates(%s), got %v", fullDir, cpDir, cands)
	}

	// 3. Verify sibling fullDir passes SHA256SUMS, block-by-block ECC match, and unit identity check
	prev, err := readNANDAudit(auditBody)
	if err != nil {
		t.Fatalf("readNANDAudit: %v", err)
	}
	if diff := damageDifference(prev, prev); diff != "" {
		t.Fatalf("expected identical ECC damage to match, got diff=%q", diff)
	}
	// New ECC block 500 must NOT match (zero ECC bypass)
	newAuditBody := strings.Replace(auditBody,
		"MTD1_UBI_SCAN good_ec=895 good_vid=395 empty_ec=0 ec_ecc_err=1 ecc_failed_before=40 ecc_failed_after=44 ecc_corrected_delta=0",
		"MTD1_EC_ECC_ERR block=500 offset=0x03e80000 r=2048 errno=0 failed_delta=1\nMTD1_UBI_SCAN good_ec=894 good_vid=395 empty_ec=0 ec_ecc_err=2 ecc_failed_before=40 ecc_failed_after=45 ecc_corrected_delta=0", 1)
	newAudit, err := readNANDAudit(newAuditBody)
	if err != nil {
		t.Fatalf("readNANDAudit newAudit: %v", err)
	}
	if diff := damageDifference(prev, newAudit); diff == "" {
		t.Fatalf("expected new ECC block 500 to be rejected by damageDifference")
	}
	verified, err := VerifySHA256SumsFile(fullDir, backupManifestName)
	if err != nil {
		t.Fatalf("VerifySHA256SumsFile(%s): %v", fullDir, err)
	}
	if _, ok := verified["mtd2-ecc.bin"]; !ok {
		t.Fatalf("expected mtd2-ecc.bin in verified SHA256SUMS")
	}
	// Unit identity mismatch must NOT match (zero ECC bypass)
	mtd2UnitB := append([]byte("UBI#\x01\x00\x00\x00unit-B-serial-99999"), make([]byte, 256)...)
	idA := ubiIdentityDigest(mtd2UnitA)
	idB := ubiIdentityDigest(mtd2UnitB)
	if idA == idB {
		t.Fatalf("expected distinct mtd2 units to produce distinct identity digests")
	}
}

func TestScanRealHybridGoldenBackups(t *testing.T) {
	realDir := strings.TrimSpace(os.Getenv("CG_REAL_BACKUPS"))
	if realDir == "" {
		t.Skip("CG_REAL_BACKUPS not set")
	}
	entries, err := ScanBackupEntries(realDir)
	if err != nil {
		t.Fatalf("ScanBackupEntries(%s): %v", realDir, err)
	}
	if len(entries) < 1 {
		t.Fatalf("expected >=1 real backup in %s", realDir)
	}
	foundGolden := false
	for _, e := range entries {
		t.Logf("ENTRY: %s", e.DisplayLabel)
		if e.Name == "clova-full-backup-20261222-122820" {
			foundGolden = true
			if e.Kind != "Full Backup" || !e.IntegrityOK || !e.HasNANDAudit {
				t.Fatalf("golden backup invalid: %+v", e)
			}
			if !strings.Contains(e.FirmwareVersion, "1.4.0-hybrid") {
				t.Fatalf("golden backup firmware version unexpected: %q", e.FirmwareVersion)
			}
		}
	}
	if !foundGolden {
		t.Fatalf("golden backup clova-full-backup-20261222-122820 not found in %s", realDir)
	}
}

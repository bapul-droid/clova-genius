package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func buildMinimalGeniusTar(t *testing.T, includeXiaozhiDir bool, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, link := range [][2]string{{"bin", "usr/bin"}, {"lib", "usr/lib"}, {"sbin", "usr/sbin"}} {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + link[0], Typeflag: tar.TypeSymlink, Linkname: link[1], Mode: 0o777}); err != nil {
			t.Fatal(err)
		}
	}
	dirs := []string{"etc", "etc/init.d", "usr", "usr/bin", "usr/lib", "usr/local", "usr/local/bin", "usr/sbin"}
	if includeXiaozhiDir {
		dirs = append(dirs, "etc/xiaozhi")
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + dir + "/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := files[k]
		if err := tw.WriteHeader(&tar.Header{Name: "./" + k, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(v))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(v); err != nil {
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

func TestHotfixFreshInstallAllLegacyBaselines(t *testing.T) {
	arm64Client := makeSyntheticELF64WithLoad(183, true) // EM_AARCH64 + PT_LOAD + Clova markers
	foreignARM64 := makeSyntheticELF64WithLoad(183, false) // Foreign AArch64 ELF64 (no Clova markers)
	headerOnlyARM64 := makeMinimalELFHeader(true, 183) // 64-byte header-only stub
	arm32Client := makeMinimalELFHeader(false, 40) // EM_ARM
	sup := []byte("#!/bin/sh\n/usr/local/bin/clova-xiaozhi-v2\n")

	base, err := profile()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify all legitimate Stage 7 / Hybrid / RC8+ baselines pass isValidGeniusHybridClient
	//    and clear the boot-audio gate on Stage 7 Fresh Install (proceeding to glibc checks).
	validBaselines := []struct {
		name    string
		release string
	}{
		{
			name:    "RC8.1 Public (1.2.1-rc8.1, no CLOVA_STAGE)",
			release: "CLOVA_EDITION=\"Clova Xiaozhi Edition\"\nCLOVA_VERSION=\"1.2.1-rc8.1\"\n",
		},
		{
			name:    "RC8 Public (1.2.1-rc8, no CLOVA_STAGE)",
			release: "CLOVA_EDITION=\"Clova Xiaozhi Edition\"\nCLOVA_VERSION=\"1.2.1-rc8\"\n",
		},
		{
			name:    "v1.3.0-hybrid-stage7 (no CLOVA_STAGE)",
			release: "CLOVA_EDITION=\"Clova Genius Hybrid Edition\"\nCLOVA_VERSION=\"1.3.0-hybrid-stage7\"\n",
		},
		{
			name:    "v1.3.0-hybrid (no CLOVA_STAGE)",
			release: "CLOVA_EDITION=\"Clova Genius v1.3.0 Hybrid\"\nCLOVA_VERSION=\"1.3.0-hybrid\"\n",
		},
		{
			name:    "v1.3.1-hybrid",
			release: "CLOVA_EDITION=\"Clova Genius v1.3.1 Hybrid\"\nCLOVA_VERSION=\"1.3.1-hybrid\"\nCLOVA_STAGE=\"hybrid\"\n",
		},
		{
			name:    "v1.4.0-hybrid",
			release: "CLOVA_EDITION=\"Clova Genius v1.4.0 Hybrid\"\nCLOVA_VERSION=\"1.4.0-hybrid\"\nCLOVA_STAGE=\"hybrid\"\n",
		},
		{
			name:    "v1.5.0-hybrid",
			release: "CLOVA_EDITION=\"Clova Genius v1.5.0 Hybrid\"\nCLOVA_VERSION=\"1.5.0-hybrid\"\nCLOVA_STAGE=\"hybrid\"\n",
		},
		{
			name:    "v1.5.1-public (Rev4)",
			release: "CLOVA_EDITION=\"Clova Genius v1.5.1 Public Edition\"\nCLOVA_VERSION=\"1.5.1-public\"\nCLOVA_STAGE=\"hybrid\"\n",
		},
		{
			name:    "v1.5.1-fola",
			release: "CLOVA_EDITION=\"Clova Genius v1.5.1 New Year Edition\"\nCLOVA_VERSION=\"1.5.1-fola\"\nCLOVA_STAGE=\"hybrid\"\n",
		},
	}

	for _, tc := range validBaselines {
		t.Run(tc.name, func(t *testing.T) {
			rel := []byte(tc.release)
			if !isValidGeniusHybridClient(rel, arm64Client) {
				t.Fatalf("expected %s + AArch64 ELF64 to pass isValidGeniusHybridClient", tc.name)
			}
			if isValidGeniusHybridClient(rel, arm32Client) {
				t.Fatalf("expected %s + ARM32 ELF32 to be rejected", tc.name)
			}
			tarBytes := buildMinimalGeniusTar(t, true, map[string][]byte{
				"etc/clova-release":              rel,
				"usr/local/bin/clova-xiaozhi-v2": arm64Client,
				"etc/init.d/S99xiaozhi":          sup,
			})
			// Legacy delta package (allowHybridGeniusNoBootAudio=false) must STILL reject missing boot audio
			if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(tarBytes), base, false); err == nil || !strings.Contains(err.Error(), "fragmen audio klien Genius tidak valid") {
				t.Fatalf("%s on legacy package must still fail BUKTI-GENIUS, got: %v", tc.name, err)
			}
			// Stage 7 / Fola package (allowHybridGeniusNoBootAudio=true) must clear BUKTI-GENIUS and proceed to glibc check
			if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(tarBytes), base, true); err == nil ||
				strings.Contains(err.Error(), "fragmen audio klien Genius") ||
				strings.Contains(err.Error(), "audio boot tidak ditemukan") {
				t.Fatalf("%s on Stage 7 package must clear BUKTI-GENIUS gate, got: %v", tc.name, err)
			}
		})
	}

	// 2. Negative security guards: forged / incomplete archives MUST STILL BE REJECTED.
	rejectCases := []struct {
		name    string
		release string
		client  []byte
	}{
		{
			name:    "forged legacy 1.2.1 with dummy AArch64 ELF",
			release: "CLOVA_VERSION=\"1.2.1\"\n",
			client:  arm64Client,
		},
		{
			name:    "RC8.1 without CLOVA_EDITION",
			release: "CLOVA_VERSION=\"1.2.1-rc8.1\"\n",
			client:  arm64Client,
		},
		{
			name:    "v1.3.0-hybrid with ARM32 client",
			release: "CLOVA_EDITION=\"Clova Genius v1.3.0 Hybrid\"\nCLOVA_VERSION=\"1.3.0-hybrid\"\n",
			client:  arm32Client,
		},
		{
			name:    "missing CLOVA_VERSION",
			release: "CLOVA_EDITION=\"Clova Genius Hybrid Edition\"\nCLOVA_STAGE=\"hybrid\"\n",
			client:  arm64Client,
		},
		{
			name:    "non-ELF client with hybrid metadata",
			release: "CLOVA_VERSION=\"1.3.0-hybrid\"\nCLOVA_STAGE=\"hybrid\"\n",
			client:  []byte("not-an-elf"),
		},
		{
			name:    "foreign ARM64 ELF spoofing CLOVA_STAGE=hybrid",
			release: "CLOVA_EDITION=\"Clova Genius v1.5.1 Public Edition\"\nCLOVA_VERSION=\"1.5.1-public\"\nCLOVA_STAGE=\"hybrid\"\n",
			client:  foreignARM64,
		},
		{
			name:    "foreign ARM64 ELF spoofing RC8.1 metadata",
			release: "CLOVA_EDITION=\"Clova Xiaozhi Edition\"\nCLOVA_VERSION=\"1.2.1-rc8.1\"\n",
			client:  foreignARM64,
		},
		{
			name:    "header-only 64B ELF spoofing CLOVA_STAGE=hybrid",
			release: "CLOVA_VERSION=\"1.5.1-public\"\nCLOVA_STAGE=\"hybrid\"\n",
			client:  headerOnlyARM64,
		},
		{
			name:    "RC8.1 with non-Clova CLOVA_EDITION",
			release: "CLOVA_EDITION=\"Foreign Speaker OS\"\nCLOVA_VERSION=\"1.2.1-rc8.1\"\n",
			client:  arm64Client,
		},
	}
	for _, tc := range rejectCases {
		t.Run("Reject_"+tc.name, func(t *testing.T) {
			if isValidGeniusHybridClient([]byte(tc.release), tc.client) {
				t.Fatalf("expected %s to be rejected by isValidGeniusHybridClient", tc.name)
			}
		})
	}

	// 3. MNIROY without b_bootUp.mp3 MUST STILL FAIL (no global validation bypass).
	mniroyNoBoot := buildMinimalGeniusTar(t, true, map[string][]byte{
		"usr/bin/xiaozhi-clova": arm64Client,
		"etc/init.d/S99xiaozhi": []byte("#!/bin/sh\n/usr/bin/xiaozhi-clova\n"),
	})
	if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(mniroyNoBoot), base, true); err == nil || !strings.Contains(err.Error(), "audio boot tidak ditemukan") {
		t.Fatalf("MNIROY without b_bootUp.mp3 must still be rejected, got: %v", err)
	}

	// 4. Real legacy v1.2.1 client test (if client-v1.2.1.delta + legacy .welcome are present in lab workspace)
	//    Reproduces the exact user report: Public/Fola base.Welcome (6df5d9d4...) vs legacy v1.2.1 .welcome (92887f5c...).
	labRoot := os.Getenv("CLOVA_LAB_ROOT")
	if labRoot != "" {
	deltaPath := filepath.Join(labRoot, "clova-stage7-hybrid-lab", "installer", "firmware", "client-v1.2.1.delta")
	legacyFreshPath := filepath.Join(labRoot, "clova-stage7-hybrid-lab", "installer", "firmware", "fresh121.gz")
	if deltaBytes, err := os.ReadFile(deltaPath); err == nil {
		if freshGz, err2 := os.ReadFile(legacyFreshPath); err2 == nil {
			gzr, err3 := gzip.NewReader(bytes.NewReader(freshGz))
			if err3 != nil {
				t.Fatalf("failed to open legacy fresh121.gz: %v", err3)
			}
			tr := tar.NewReader(gzr)
			var legacyWelcome []byte
			for {
				h, errH := tr.Next()
				if errH != nil {
					break
				}
				if strings.TrimPrefix(h.Name, "./") == ".welcome" {
					var wb bytes.Buffer
					_, _ = wb.ReadFrom(tr)
					legacyWelcome = wb.Bytes()
					break
				}
			}
			_ = gzr.Close()
			if len(legacyWelcome) != audioWelcomeLen || digest121(legacyWelcome) != legacyWelcomeSHA {
				t.Fatalf("unexpected legacy .welcome len=%d sha=%s", len(legacyWelcome), digest121(legacyWelcome))
			}
			local := map[string][]byte{".welcome": legacyWelcome}
			pcm := make([]byte, audioPCMLen)
			for i := 0; i+1 < len(pcm); i += 2 {
				binary.LittleEndian.PutUint16(pcm[i:], uint16(5000))
			}
			v121Client := make([]byte, 0, clientTotalLen)
			v121Client = append(v121Client, deltaBytes[:audioSpliceOff]...)
			v121Client = append(v121Client, pcm...)
			v121Client = append(v121Client, local[".welcome"]...)
			v121Client = append(v121Client, deltaBytes[audioSpliceOff:]...)

			// Verify extractGeniusBootPCM succeeds against Public/Fola base.Welcome (6df5d9d4...)
			gotPCM, err4 := extractGeniusBootPCM(v121Client, base.Welcome)
			if err4 != nil {
				t.Fatalf("legacy v1.2.1 client with legacy .welcome must pass extractGeniusBootPCM against Public/Fola base.Welcome, got: %v", err4)
			}
			if len(gotPCM) != audioPCMLen {
				t.Fatalf("unexpected extracted PCM len: %d", len(gotPCM))
			}

			// Verify loadUniversalFactory clears BUKTI-GENIUS for real v1.2.1 tar without b_bootUp.mp3
			v121Tar := buildMinimalGeniusTar(t, true, map[string][]byte{
				"etc/clova-release":              []byte("CLOVA_EDITION=\"Clova Xiaozhi Edition\"\nCLOVA_VERSION=\"1.2.1\"\n"),
				"usr/local/bin/clova-xiaozhi-v2": v121Client,
				"etc/init.d/S99xiaozhi":          sup,
			})
			if _, _, _, _, err5 := loadUniversalFactory(bytes.NewReader(v121Tar), base, true); err5 == nil ||
				strings.Contains(err5.Error(), "fragmen audio") ||
				strings.Contains(err5.Error(), "audio boot tidak ditemukan") {
				t.Fatalf("real legacy v1.2.1 archive must clear BUKTI-GENIUS on Stage 7 Fresh Install, got: %v", err5)
			}

			// Corrupt 1 byte of .welcome -> MUST STILL FAIL "fragmen audio welcome klien tidak cocok"
			badClient := append([]byte(nil), v121Client...)
			badClient[audioSpliceOff+audioPCMLen] ^= 0xff
			if _, err6 := extractGeniusBootPCM(badClient, base.Welcome); err6 == nil || !strings.Contains(err6.Error(), "fragmen audio welcome klien tidak cocok") {
				t.Fatalf("corrupted .welcome must still fail welcome check, got: %v", err6)
			}
			t.Logf("Verified real legacy v1.2.1 client (%d B, legacy .welcome %s) against Public/Fola base.Welcome (%s)", len(v121Client), legacyWelcomeSHA[:12], base.Welcome[:12])
		}
	}

	// 5. Real RC8.1 client binary verification (if present in lab workspace)
	rc81BinPath := filepath.Join(labRoot, "clova-rc81-public-lab", "windows-installer", "firmware", "rc81-public", "clova-xiaozhi-v2")
	rc81RelPath := filepath.Join(labRoot, "clova-rc81-public-lab", "windows-installer", "firmware", "rc81-public", "clova-release-rc81")
	if rc81Bin, err := os.ReadFile(rc81BinPath); err == nil {
		if rc81Rel, err2 := os.ReadFile(rc81RelPath); err2 == nil {
			if !isValidGeniusHybridClient(rc81Rel, rc81Bin) {
				t.Fatalf("real RC8.1 Public client (%d B) must pass isValidGeniusHybridClient", len(rc81Bin))
			}
			t.Logf("Verified real RC8.1 Public client (%d B, sha256=%s)", len(rc81Bin), digest121(rc81Bin)[:12])
		}
	}
}
}

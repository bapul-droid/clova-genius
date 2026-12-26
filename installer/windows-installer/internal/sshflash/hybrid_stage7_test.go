package sshflash

import (
	"archive/tar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHybridStage7OverlayVerificationAndCapacity(t *testing.T) {
	hybFW := os.Getenv("CG_HYBRID_FW")
	if hybFW == "" {
		t.Skip("set CG_HYBRID_FW to Stage 7 firmware dir")
	}
	ov, err := loadHybridStage7Overlay(hybFW)
	if err != nil || ov == nil {
		t.Fatalf("loadHybridStage7Overlay(%s) failed: ov=%v err=%v", hybFW, ov, err)
	}
	if ov.Manifest.Version != "1.5.1-fola" || len(ov.Data) != 25 || !ov.hasFolaWiFiVoicePack() {
		t.Fatalf("unexpected Fola hybrid manifest: ver=%s files=%d hasFolaWiFi=%v", ov.Manifest.Version, len(ov.Data), ov.hasFolaWiFiVoicePack())
	}
	if caData, ok := ov.Data[hybridOptionalCABundleDest]; !ok {
		t.Fatalf("expected CA bundle %s in v1.5.1-fola overlay", hybridOptionalCABundleDest)
	} else if _, err := ValidateCABundlePEM(caData, time.Now()); err != nil {
		t.Fatalf("CA bundle validation failed: %v", err)
	}
	if azData, ok := ov.Data[hybridOptionalAzanAudioDest]; !ok || len(azData) < 1024 {
		t.Fatalf("expected offline Azan audio %s in v1.5.1-fola overlay", hybridOptionalAzanAudioDest)
	}

	audioPack, aerr := loadPublicAudioWiFiPack(hybFW)
	if aerr != nil || audioPack == nil {
		t.Fatalf("loadPublicAudioWiFiPack(%s) failed: pack=%v err=%v", hybFW, audioPack, aerr)
	}
	minFloorKiB := (ubifsGCReserveLEBs + ubifsMinOverheadLEBs + ubifsCommitMetaLEBs) * ubifsLEBKiB // 30 LEBs = 3720 KiB

	// 1) Public Rev4 (1.5.1-public) — actual Clova #2 NAND has 60,664 KiB free
	cpPublicRev4 := checkpointInfo121{
		client:    make([]byte, 7602328),
		release:   []byte("CLOVA_VERSION=\"1.5.1-public\"\n"),
		fileTypes: map[string]byte{"opt/clova-wifi/bin/clova-wifi": tar.TypeReg, "opt/xiaozhi/sounds/greet.raw": tar.TypeReg, "opt/xiaozhi/sounds/goodbye.raw": tar.TypeReg},
		fileSizes: map[string]int64{"opt/clova-wifi/bin/clova-wifi": 7340184, "opt/xiaozhi/sounds/greet.raw": 59528, "opt/xiaozhi/sounds/goodbye.raw": 898112},
	}
	for _, h := range []struct {
		p string
		s int64
	}{
		{"usr/local/bin/clova-yt-rust", 1424040},
		{"usr/local/bin/clova-media-dec", 2371840},
		{"usr/local/bin/clova-web-rust", 1515440},
		{"opt/bt/lib/ladspa/clova_bt_eq.so", 10056},
		{hybridOptionalCABundleDest, 178791},
		{hybridOptionalAzanAudioDest, 583987},
	} {
		cpPublicRev4.fileTypes[h.p] = tar.TypeReg
		cpPublicRev4.fileSizes[h.p] = h.s
	}
	for _, w := range []string{"start.wav", "retry.wav", "testing.wav", "saved.wav", "timeout.wav", "cancel.wav"} {
		cpPublicRev4.fileTypes["opt/clova-wifi/voice/"+w] = tar.TypeReg
		cpPublicRev4.fileSizes["opt/clova-wifi/voice/"+w] = 250000
	}
	budgetPub, err := buildHybridWaves(ov, audioPack, cpPublicRev4)
	if err != nil {
		t.Fatalf("buildHybridWaves(public-rev4) failed: %v", err)
	}
	t.Logf("Multi-Wave Budget (Public Rev4 -> Fola): Waves=%d MinInitialFree=%d KiB, MaxWaveStage=%d KiB, PostStageMin=%d KiB, ProjectedDelta=%+d KiB",
		len(budgetPub.Waves), budgetPub.MinInitialFreeKiB, budgetPub.MaxWaveStageKiB, budgetPub.PostStageMinKiB, budgetPub.ProjectedFinalKiB)
	if len(budgetPub.Waves) != 4 {
		t.Fatalf("expected 4 waves for Fola with clova-wifi, got %d", len(budgetPub.Waves))
	}
	if budgetPub.MinInitialFreeKiB >= 60664 {
		t.Fatalf("Public Rev4 -> Fola must fit well inside Clova #2 60664 KiB free, got %d KiB", budgetPub.MinInitialFreeKiB)
	}

	// 2) Old Dewi v1.2.1/RC7.2/v1.5.0 device
	cpDewi := checkpointInfo121{
		client:    make([]byte, 10944664),
		release:   []byte("CLOVA_VERSION=\"1.2.1\"\n"),
		fileTypes: map[string]byte{"opt/clova-wifi/bin/clova-wifi": tar.TypeReg, "opt/xiaozhi/sounds/greet.raw": tar.TypeReg, "opt/xiaozhi/sounds/goodbye.raw": tar.TypeReg},
		fileSizes: map[string]int64{"opt/clova-wifi/bin/clova-wifi": 7340184, "opt/xiaozhi/sounds/greet.raw": 59528, "opt/xiaozhi/sounds/goodbye.raw": 898112},
	}
	for _, w := range []string{"start.wav", "retry.wav", "testing.wav", "saved.wav", "timeout.wav", "cancel.wav"} {
		cpDewi.fileTypes["opt/clova-wifi/voice/"+w] = tar.TypeReg
		cpDewi.fileSizes["opt/clova-wifi/voice/"+w] = 1100000
	}
	for _, d := range obsoleteDewiDigitWAVs {
		cpDewi.fileTypes[d] = tar.TypeReg
		cpDewi.fileSizes[d] = 170000
	}
	budgetDewi, err := buildHybridWaves(ov, audioPack, cpDewi)
	if err != nil {
		t.Fatalf("buildHybridWaves(dewi) failed: %v", err)
	}
	t.Logf("Multi-Wave Budget (Dewi v1.2.1 -> Fola): Waves=%d MinInitialFree=%d KiB, MaxWaveStage=%d KiB, PostStageMin=%d KiB, ProjectedDelta=%+d KiB",
		len(budgetDewi.Waves), budgetDewi.MinInitialFreeKiB, budgetDewi.MaxWaveStageKiB, budgetDewi.PostStageMinKiB, budgetDewi.ProjectedFinalKiB)
	if budgetDewi.PostStageMinKiB < minFloorKiB {
		t.Fatalf("PostStageMinKiB guard MUST remain >= %d KiB (30 LEBs), got %d", minFloorKiB, budgetDewi.PostStageMinKiB)
	}
	if budgetDewi.MaxWaveStageKiB > 12000 {
		t.Fatalf("optimized 4-wave staging must cap MaxWaveStageKiB <= 12000 KiB, got %d KiB", budgetDewi.MaxWaveStageKiB)
	}
	if budgetDewi.MinInitialFreeKiB <= 11000 {
		t.Fatalf("fail-closed guard unexpectedly weak: MinInitialFree=%d KiB <= 11000 KiB", budgetDewi.MinInitialFreeKiB)
	}

	// 3) Ultra-old v1.0 without clova-wifi and without prior helpers
	cpV10 := checkpointInfo121{
		client:    make([]byte, 10944664),
		release:   []byte("CLOVA_VERSION=\"1.0.0\"\n"),
		fileTypes: map[string]byte{"opt/xiaozhi/sounds/greet.raw": tar.TypeReg, "opt/xiaozhi/sounds/goodbye.raw": tar.TypeReg},
		fileSizes: map[string]int64{"opt/xiaozhi/sounds/greet.raw": 59528, "opt/xiaozhi/sounds/goodbye.raw": 898112},
	}
	budgetV10, err := buildHybridWaves(ov, audioPack, cpV10)
	if err != nil {
		t.Fatalf("buildHybridWaves(v1.0) failed: %v", err)
	}
	t.Logf("Multi-Wave Budget (v1.0 no-wifi -> Fola): Waves=%d MinInitialFree=%d KiB, PostStageMin=%d KiB, ProjectedDelta=%+d KiB",
		len(budgetV10.Waves), budgetV10.MinInitialFreeKiB, budgetV10.PostStageMinKiB, budgetV10.ProjectedFinalKiB)
	if len(budgetV10.Waves) != 3 {
		t.Fatalf("expected 3 waves for v1.0 without clova-wifi, got %d", len(budgetV10.Waves))
	}
	if budgetV10.PostStageMinKiB < minFloorKiB {
		t.Fatalf("v1.0 PostStageMinKiB guard MUST remain >= %d KiB, got %d", minFloorKiB, budgetV10.PostStageMinKiB)
	}

	// Verify ALL SSH scripts across ALL waves fit strictly under MaxSSHExecBytes and never touch /etc/xiaozhi
	scripts := map[string]string{
		"mount":   strings.TrimSpace(mountHybridStage7),
		"cleanup": strings.TrimSpace(cleanupHybridStage7),
	}
	for _, w := range budgetDewi.Waves {
		scripts["prep_"+w.Name] = strings.TrimSpace(buildWavePrepScript(w))
		scripts["post_"+w.Name] = strings.TrimSpace(buildWavePostStageScript(w))
		scripts["commit_"+w.Name] = strings.TrimSpace(buildWaveCommitScript(w))
	}
	for name, sc := range scripts {
		if len(sc) >= MaxSSHExecBytes {
			t.Fatalf("Stage 7 %s script exceeds MaxSSHExecBytes (%d): %d", name, MaxSSHExecBytes, len(sc))
		}
		for _, forbidden := range []string{"etc/xiaozhi", "authorized_keys", "wpa_clova.conf", "wifi-profiles.json", "api-auth.json", "local-api-tls"} {
			if strings.Contains(sc, forbidden) {
				t.Fatalf("Stage 7 %s script must not touch %s", name, forbidden)
			}
		}
	}

	// Negative check: tampered binary MUST fail checksum validation
	tmpFW := t.TempDir()
	tmpHyb := filepath.Join(tmpFW, hybridStage7Subdir)
	if err := os.MkdirAll(tmpHyb, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range ov.Manifest.Files {
		b := append([]byte(nil), ov.Data[f.Dest]...)
		if f.Src == "clova-yt-rust" {
			b[0] ^= 0xFF
		}
		if err := os.WriteFile(filepath.Join(tmpHyb, f.Src), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rawMan, _ := os.ReadFile(filepath.Join(hybFW, hybridStage7Subdir, "hybrid-manifest.json"))
	_ = os.WriteFile(filepath.Join(tmpHyb, "hybrid-manifest.json"), rawMan, 0o644)
	if _, err := loadHybridStage7Overlay(tmpFW); err == nil || !strings.Contains(err.Error(), "HYBRID-HASH") {
		t.Fatalf("expected HYBRID-HASH error on tampered binary, got: %v", err)
	}
}

func TestHybridStage7FreshInstallCrossBaseAssembly(t *testing.T) {
	hybFW := os.Getenv("CG_HYBRID_FW")
	if hybFW == "" {
		t.Skip("set CG_HYBRID_FW to Stage 7 firmware dir")
	}
	wavPath := os.Getenv("CG_WAV")
	if wavPath == "" {
		t.Skip("set CG_WAV to decoded tone wav")
	}
	wavBytes, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	fakeDecode := func([]byte) ([]byte, error) {
		return wav121(wavBytes)
	}
	cfg := UserConfig{
		WiFiSSID:     "ClovaTestWiFi",
		WiFiPassword: "TestPassword123",
		WakeWord:     "alexa",
	}

	ov, err := loadHybridStage7Overlay(hybFW)
	if err != nil || ov == nil {
		t.Fatalf("loadHybridStage7Overlay failed: %v", err)
	}

	bases := []struct {
		name string
		env  string
	}{
		{"factory_1.2040.70", "CG_STOCK_40"},
		{"mniroy_2.0.2", "CG_MNIROY_202"},
		{"genius_v1.2.1", "CG_GENIUS_121"},
	}
	tested := 0
	for _, tc := range bases {
		tarPath := os.Getenv(tc.env)
		if tarPath == "" {
			continue
		}
		tested++
		t.Run(tc.name, func(t *testing.T) {
			bkDir := t.TempDir()
			if err := os.Symlink(tarPath, filepath.Join(bkDir, system121)); err != nil {
				t.Fatal(err)
			}
			img, err := make121(hybFW, bkDir, cfg, fakeDecode)
			if err != nil {
				t.Fatalf("make121(%s) with Stage 7 Hybrid failed: %v", tc.name, err)
			}
			for _, dest := range hybridRequiredDests {
				got, ok := img.files[dest]
				if !ok {
					t.Fatalf("%s missing Stage 7 file %s in assembled Fresh Install image", tc.name, dest)
				}
				if digest121(got) != ov.SHAs[dest] {
					t.Fatalf("%s SHA mismatch for %s", tc.name, dest)
				}
			}
			// Verify preparation script fits SSH exec limit
			prep := img.preparation()
			if len(prep) >= MaxSSHExecBytes {
				t.Fatalf("%s preparation script too large: %d >= %d", tc.name, len(prep), MaxSSHExecBytes)
			}
			t.Logf("PASS %s -> Stage 7 Hybrid Fresh Install assembled cleanly (payload=%d KiB, files=%d)",
				tc.name, img.payload()/1024, len(img.files))
		})
	}
	if tested == 0 {
		t.Skip("no base backup env vars set")
	}
}

func TestEnsureWebIntelEnabledInJSONPreservesUserConfig(t *testing.T) {
	orig := []byte(`{"ota_url":"https://api.tenclass.net/xiaozhi/ota/","device_name":"Clova Unit B","custom_key":"keep-me"}`)
	out, changed, err := ensureWebIntelEnabledInJSON(orig)
	if err != nil || !changed {
		t.Fatalf("expected changed=true err=nil, got changed=%v err=%v", changed, err)
	}
	if !strings.Contains(string(out), `"web_intel_enabled": true`) || !strings.Contains(string(out), `"custom_key": "keep-me"`) {
		t.Fatalf("unexpected updated json: %s", out)
	}

	explicitFalse := []byte(`{"ota_url":"https://api.tenclass.net/xiaozhi/ota/","web_intel_enabled":false}`)
	_, changed2, err2 := ensureWebIntelEnabledInJSON(explicitFalse)
	if err2 != nil || changed2 {
		t.Fatalf("explicit false must be preserved untouched: changed=%v err=%v", changed2, err2)
	}
}

func TestHybridStage7UpdateTransactionAndRollbackShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell simulation runs on linux")
	}
	ov := &loadedHybridOverlay{
		Data: map[string][]byte{
			"usr/local/bin/clova-xiaozhi-v2":    []byte("new-client"),
			"usr/local/bin/clova-yt-rust":       []byte("new-yt"),
			"usr/local/bin/clova-media-dec":     []byte("new-dec"),
			"usr/local/bin/clova-web-rust":      []byte("new-web"),
			"opt/bt/lib/ladspa/clova_bt_eq.so":  []byte("new-bteq"),
			"etc/clova-release":                 []byte("CLOVA_VERSION=\"1.5.1-public\"\n"),
			hybridOptionalCABundleDest:          []byte("new-ca-bundle"),
			hybridOptionalAzanAudioDest:         []byte("OggS-new-azan"),
		},
		SHAs: map[string]string{},
	}
	for k, v := range ov.Data {
		ov.SHAs[k] = digest121(v)
	}
	pack := &publicAudioWiFiPack{
		Data: map[string][]byte{
			"opt/clova-wifi/bin/clova-wifi":   []byte("new-clova-wifi"),
			"opt/clova-wifi/voice/start.wav":  []byte("chime-start"),
			"opt/clova-wifi/voice/retry.wav":  []byte("chime-retry"),
			"opt/clova-wifi/voice/testing.wav": []byte("chime-test"),
			"opt/clova-wifi/voice/saved.wav":  []byte("chime-saved"),
			"opt/clova-wifi/voice/timeout.wav": []byte("chime-timeout"),
			"opt/clova-wifi/voice/cancel.wav": []byte("chime-cancel"),
			"opt/xiaozhi/sounds/greet.raw":    []byte("chime-greet"),
			"opt/xiaozhi/sounds/goodbye.raw":  []byte("chime-bye"),
		},
		SHAs:  map[string]string{},
		Modes: map[string]string{},
	}
	for k, v := range pack.Data {
		pack.SHAs[k] = digest121(v)
		pack.Modes[k] = "0644"
	}
	pack.Modes["opt/clova-wifi/bin/clova-wifi"] = "0755"

	for _, tc := range []struct {
		name      string
		hasPrior  bool
		failWave  string // "" = success, "audio-wifi" = fail on rm 0.wav, "helpers-release" = fail on mv release
	}{
		{"ok_from_v10_old", false, ""},
		{"rollback_from_v10_old", false, "helpers-release"},
		{"ok_from_v150_dewi_hybrid", true, ""},
		{"rollback_audio_wifi_from_v150_dewi", true, "audio-wifi"},
		{"rollback_helpers_from_v150_dewi", true, "helpers-release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range []string{"usr/local/bin", "etc", "etc/ssl/certs", "etc/xiaozhi", "opt/bt/lib/ladspa", "opt/clova-wifi/bin", "opt/clova-wifi/voice", "opt/xiaozhi/sounds", "usr/local/share/clova"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
					t.Fatal(err)
				}
			}
			write := func(rel string, b []byte) {
				if err := os.WriteFile(filepath.Join(root, rel), b, 0644); err != nil {
					t.Fatal(err)
				}
			}
			cp := checkpointInfo121{
				client:    []byte("old-client"),
				release:   []byte("CLOVA_VERSION=\"1.0.0\"\n"),
				fileTypes: map[string]byte{"opt/xiaozhi/sounds/greet.raw": tar.TypeReg, "opt/xiaozhi/sounds/goodbye.raw": tar.TypeReg},
				fileSizes: map[string]int64{"opt/xiaozhi/sounds/greet.raw": 10, "opt/xiaozhi/sounds/goodbye.raw": 10},
			}
			write("usr/local/bin/clova-xiaozhi-v2", cp.client)
			write("etc/clova-release", cp.release)
			write("etc/xiaozhi/config.json", []byte(`{"keep":"user-secret"}`))
			write("opt/xiaozhi/sounds/greet.raw", []byte("old-greet"))
			write("opt/xiaozhi/sounds/goodbye.raw", []byte("old-bye"))
			if tc.hasPrior {
				write("usr/local/bin/clova-yt-rust", []byte("old-yt"))
				write("usr/local/bin/clova-media-dec", []byte("old-dec"))
				write("usr/local/bin/clova-web-rust", []byte("old-web"))
				write("opt/bt/lib/ladspa/clova_bt_eq.so", []byte("old-bteq"))
				write(hybridOptionalCABundleDest, []byte("old-ca"))
				write(hybridOptionalAzanAudioDest, []byte("old-azan"))
				write("opt/clova-wifi/bin/clova-wifi", []byte("old-clova-wifi"))
				cp.fileTypes["opt/clova-wifi/bin/clova-wifi"] = tar.TypeReg
				cp.fileSizes["opt/clova-wifi/bin/clova-wifi"] = 14
				for _, w := range []string{"start.wav", "retry.wav", "testing.wav", "saved.wav", "timeout.wav", "cancel.wav"} {
					write("opt/clova-wifi/voice/"+w, []byte("old-dewi-"+w))
					cp.fileTypes["opt/clova-wifi/voice/"+w] = tar.TypeReg
					cp.fileSizes["opt/clova-wifi/voice/"+w] = 16
				}
				for _, d := range obsoleteDewiDigitWAVs {
					write(d, []byte("old-dewi-digit"))
					cp.fileTypes[d] = tar.TypeReg
					cp.fileSizes[d] = 14
				}
			}

			budget, err := buildHybridWaves(ov, pack, cp)
			if err != nil {
				t.Fatalf("buildHybridWaves failed: %v", err)
			}

			for _, w := range budget.Waves {
				// 1. Wave prep low-space check MUST fail closed with UPDATE-SPACE
				lowPrep := "df(){ echo 'vol 30000 28000 1000 95% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePrepScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", lowPrep).CombinedOutput(); err == nil || !strings.Contains(string(out), "UPDATE-SPACE") {
					t.Fatalf("wave %s low-space prep must fail UPDATE-SPACE, got err=%v out=%s", w.Name, err, out)
				}
				// 2. Healthy wave prep creates .update121
				okPrep := "df(){ echo 'vol 60000 10000 50000 17% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePrepScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", okPrep).CombinedOutput(); err != nil {
					t.Fatalf("wave %s prep failed: %v\n%s", w.Name, err, out)
				}
				// Stage items
				for _, it := range w.Items {
					write(".update121/"+it.Key, it.Data)
				}
				// 3. Post-stage low-space MUST fail closed with UPDATE-POSTSPACE
				lowPost := "sync(){ :; }\ndf(){ echo 'vol 30000 28000 1000 95% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePostStageScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", lowPost).CombinedOutput(); err == nil || !strings.Contains(string(out), "UPDATE-POSTSPACE") {
					t.Fatalf("wave %s low-space post-stage must fail UPDATE-POSTSPACE, got err=%v out=%s", w.Name, err, out)
				}
				okPost := "sync(){ :; }\ndf(){ echo 'vol 60000 10000 50000 17% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePostStageScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", okPost).CombinedOutput(); err != nil {
					t.Fatalf("wave %s post-stage failed: %v\n%s", w.Name, err, out)
				}

				// 4. Commit (or inject mid-commit failure on tc.failWave)
				prefix := "sync(){ :; }\n"
				injectFail := tc.failWave == w.Name
				if injectFail {
					if w.Name == "audio-wifi" {
						prefix += "rm(){ if [ \"$2\" = \"opt/clova-wifi/voice/5.wav\" ]; then return 1; fi; command rm \"$@\"; }\n"
					} else {
						prefix += "mv(){ if [ \"$2\" = \".update121/release\" ]; then return 1; fi; command mv \"$@\"; }\n"
					}
				}
				commitSh := prefix + strings.ReplaceAll(buildWaveCommitScript(w), "/mnt/sys", root)
				out, err := exec.Command("sh", "-c", commitSh).CombinedOutput()
				if injectFail {
					if err == nil || !strings.Contains(string(out), "UPDATE-COMMIT ") {
						t.Fatalf("wave %s expected UPDATE-COMMIT rollback, got err=%v out=%s", w.Name, err, out)
					}
					if w.Name == "audio-wifi" {
						// Verify ALL old Dewi WAVs & old clova-wifi were restored 100%
						if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/bin/clova-wifi")); string(got) != "old-clova-wifi" {
							t.Fatalf("clova-wifi not rolled back: %q", string(got))
						}
						if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/voice/0.wav")); string(got) != "old-dewi-digit" {
							t.Fatalf("0.wav not rolled back: %q", string(got))
						}
						if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/voice/start.wav")); string(got) != "old-dewi-start.wav" {
							t.Fatalf("start.wav not rolled back: %q", string(got))
						}
					} else {
						// Verify helpers-release rollback
						if got, _ := os.ReadFile(filepath.Join(root, "etc/clova-release")); string(got) != "CLOVA_VERSION=\"1.0.0\"\n" {
							t.Fatalf("release not rolled back: %q", string(got))
						}
						for _, optDst := range []struct{ p, old string }{
							{"usr/local/bin/clova-yt-rust", "old-yt"},
							{"usr/local/bin/clova-media-dec", "old-dec"},
							{"usr/local/bin/clova-web-rust", "old-web"},
							{"opt/bt/lib/ladspa/clova_bt_eq.so", "old-bteq"},
							{hybridOptionalCABundleDest, "old-ca"},
							{hybridOptionalAzanAudioDest, "old-azan"},
						} {
							got, rerr := os.ReadFile(filepath.Join(root, optDst.p))
							if tc.hasPrior {
								if rerr != nil || string(got) != optDst.old {
									t.Fatalf("prior file %s not rolled back: err=%v got=%q", optDst.p, rerr, string(got))
								}
							} else if !os.IsNotExist(rerr) {
								t.Fatalf("newly-added file %s left behind after rollback!", optDst.p)
							}
						}
					}
					break
				}
				if err != nil {
					t.Fatalf("wave %s commit failed: %v\n%s", w.Name, err, out)
				}
				// 5. Cleanup wave .update121
				cleanSh := strings.ReplaceAll(cleanupHybridStage7, "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", cleanSh).CombinedOutput(); err != nil {
					t.Fatalf("wave %s cleanup failed: %v\n%s", w.Name, err, out)
				}
			}

			if tc.failWave == "" {
				// Verify ALL overlay files + Genius Chimes audio installed, and obsolete Dewi 0..9.wav removed
				for dst, want := range ov.Data {
					if got, rerr := os.ReadFile(filepath.Join(root, dst)); rerr != nil || string(got) != string(want) {
						t.Fatalf("committed file %s mismatch: err=%v", dst, rerr)
					}
				}
				if got, _ := os.ReadFile(filepath.Join(root, "opt/xiaozhi/sounds/greet.raw")); string(got) != "chime-greet" {
					t.Fatalf("greet.raw not updated: %q", string(got))
				}
				if tc.hasPrior {
					if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/bin/clova-wifi")); string(got) != "new-clova-wifi" {
						t.Fatalf("clova-wifi not updated: %q", string(got))
					}
					if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/voice/start.wav")); string(got) != "chime-start" {
						t.Fatalf("start.wav not updated to Genius Chime: %q", string(got))
					}
					for _, d := range obsoleteDewiDigitWAVs {
						if _, rerr := os.Stat(filepath.Join(root, d)); !os.IsNotExist(rerr) {
							t.Fatalf("obsolete Dewi %s should have been removed after commit", d)
						}
					}
				}
			}
			// User config under /etc/xiaozhi MUST always remain untouched
			if got, _ := os.ReadFile(filepath.Join(root, "etc/xiaozhi/config.json")); string(got) != `{"keep":"user-secret"}` {
				t.Fatalf("user config mutated: %q", string(got))
			}
		})
	}
}

func TestUniversalUpdateCompatibilityOldVersionsAndMNIROY(t *testing.T) {
	// 1. Old Genius v1.0 / v1.2 / v1.5.0 / v1.5.1-public checkpoints MUST pass validation for Universal Update
	for _, ver := range []string{"1.0.0", "1.2.1", "1.5.0-hybrid-private", "1.5.1-public"} {
		dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
			bs["./etc/clova-release"] = []byte("CLOVA_VERSION=\"" + ver + "\"\n")
			return hs, bs
		})
		if _, err := checkpointDetails121(dir); err != nil {
			t.Fatalf("Universal Update checkpoint for Genius %s must pass: %v", ver, err)
		}
	}

	// 2. MNIROY checkpoint (lacks opt/mww & clova-xiaozhi-v2) MUST be safely rejected
	// so MNIROY users are directed to Fresh Install (preventing broken half-upgrades).
	mniroyDir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
		var filtered []tar.Header
		for _, h := range hs {
			if strings.HasPrefix(h.Name, "./opt/mww/") || h.Name == "./usr/bin/kws_stdin" {
				delete(bs, h.Name)
				continue
			}
			filtered = append(filtered, h)
		}
		return filtered, bs
	})
	if _, err := checkpointDetails121(mniroyDir); err == nil || !strings.Contains(err.Error(), "UPDATE-CHECKPOINT") {
		t.Fatalf("MNIROY checkpoint without microWakeWord must be rejected safely, got: %v", err)
	}
}

func TestHybridStage7Fola4WaveTransactionAndRollbackShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell simulation runs on linux")
	}
	ov := &loadedHybridOverlay{
		Data: map[string][]byte{
			"usr/local/bin/clova-xiaozhi-v2":   []byte("fola-client"),
			"usr/local/bin/clova-yt-rust":      []byte("fola-yt"),
			"usr/local/bin/clova-media-dec":    []byte("fola-dec"),
			"usr/local/bin/clova-web-rust":     []byte("fola-web"),
			"opt/bt/lib/ladspa/clova_bt_eq.so": []byte("fola-bteq"),
			"etc/clova-release":                []byte("CLOVA_VERSION=\"1.5.1-fola\"\n"),
			hybridOptionalCABundleDest:         []byte("fola-ca"),
			hybridOptionalAzanAudioDest:        []byte("OggS-fola-azan"),
			hybridOptionalClovaWiFiDest:        []byte("fola-clova-wifi"),
		},
		SHAs: map[string]string{},
	}
	for _, w := range hybridFolaWiFiVoiceDests {
		ov.Data[w.Dest] = []byte("RIFF0000WAVEfola-" + w.Key)
	}
	for k, v := range ov.Data {
		ov.SHAs[k] = digest121(v)
	}
	pack := &publicAudioWiFiPack{
		Data: map[string][]byte{
			"opt/xiaozhi/sounds/greet.raw":   []byte("chime-greet"),
			"opt/xiaozhi/sounds/goodbye.raw": []byte("chime-bye"),
		},
		SHAs:  map[string]string{},
		Modes: map[string]string{},
	}
	for k, v := range pack.Data {
		pack.SHAs[k] = digest121(v)
		pack.Modes[k] = "0644"
	}

	for _, tc := range []struct {
		name     string
		failWave string
	}{
		{"ok_public_rev4_to_fola", ""},
		{"rollback_wifi_voice", "wifi-voice"},
		{"rollback_helpers_release", "helpers-release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range []string{"usr/local/bin", "etc", "etc/ssl/certs", "etc/xiaozhi", "opt/bt/lib/ladspa", "opt/clova-wifi/bin", "opt/clova-wifi/voice", "opt/xiaozhi/sounds", "usr/local/share/clova"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
					t.Fatal(err)
				}
			}
			write := func(rel string, b []byte) {
				if err := os.WriteFile(filepath.Join(root, rel), b, 0644); err != nil {
					t.Fatal(err)
				}
			}
			cp := checkpointInfo121{
				client:    []byte("old-public-client"),
				release:   []byte("CLOVA_VERSION=\"1.5.1-public\"\n"),
				fileTypes: map[string]byte{hybridOptionalClovaWiFiDest: tar.TypeReg, "opt/xiaozhi/sounds/greet.raw": tar.TypeReg, "opt/xiaozhi/sounds/goodbye.raw": tar.TypeReg},
				fileSizes: map[string]int64{hybridOptionalClovaWiFiDest: 15, "opt/xiaozhi/sounds/greet.raw": 10, "opt/xiaozhi/sounds/goodbye.raw": 10},
			}
			write("usr/local/bin/clova-xiaozhi-v2", cp.client)
			write("etc/clova-release", cp.release)
			write(hybridOptionalClovaWiFiDest, []byte("old-clova-wifi"))
			write("opt/clova-wifi/voice/start.wav", []byte("old-chime-start"))
			write("opt/xiaozhi/sounds/greet.raw", []byte("old-greet"))
			write("opt/xiaozhi/sounds/goodbye.raw", []byte("old-bye"))
			// User config & state that MUST remain 100% untouched
			userFiles := map[string]string{
				"etc/xiaozhi/config.json":        `{"keep":"user-config"}`,
				"etc/xiaozhi/api-auth.json":      `{"paired_clients":1}`,
				"etc/xiaozhi/wifi-profiles.json": `{"ssid":"HomeWiFi"}`,
				"etc/xiaozhi/local-api-tls.pem":  "CERT-DATA",
				"etc/xiaozhi/playlists.json":     `{"items":["radio1"]}`,
				"etc/xiaozhi/volume":             "20\n",
			}
			for rel, content := range userFiles {
				write(rel, []byte(content))
			}

			budget, err := buildHybridWaves(ov, pack, cp)
			if err != nil {
				t.Fatalf("buildHybridWaves failed: %v", err)
			}
			if len(budget.Waves) != 4 {
				t.Fatalf("expected 4 Fola waves, got %d", len(budget.Waves))
			}
			for _, w := range budget.Waves {
				okPrep := "df(){ echo 'vol 60000 10000 50000 17% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePrepScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", okPrep).CombinedOutput(); err != nil {
					t.Fatalf("wave %s prep failed: %v\n%s", w.Name, err, out)
				}
				for _, it := range w.Items {
					write(".update121/"+it.Key, it.Data)
				}
				okPost := "sync(){ :; }\ndf(){ echo 'vol 60000 10000 50000 17% /mnt/sys'; }\n" +
					strings.ReplaceAll(buildWavePostStageScript(w), "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", okPost).CombinedOutput(); err != nil {
					t.Fatalf("wave %s post-stage failed: %v\n%s", w.Name, err, out)
				}
				prefix := "sync(){ :; }\n"
				injectFail := tc.failWave == w.Name
				if injectFail {
					if w.Name == "wifi-voice" {
						prefix += "mv(){ if [ \"$2\" = \".update121/vd5\" ]; then return 1; fi; command mv \"$@\"; }\n"
					} else {
						prefix += "mv(){ if [ \"$2\" = \".update121/release\" ]; then return 1; fi; command mv \"$@\"; }\n"
					}
				}
				commitSh := prefix + strings.ReplaceAll(buildWaveCommitScript(w), "/mnt/sys", root)
				out, err := exec.Command("sh", "-c", commitSh).CombinedOutput()
				if injectFail {
					if err == nil || !strings.Contains(string(out), "UPDATE-COMMIT ") {
						t.Fatalf("wave %s expected UPDATE-COMMIT rollback, got err=%v out=%s", w.Name, err, out)
					}
					if w.Name == "wifi-voice" {
						if got, _ := os.ReadFile(filepath.Join(root, "opt/clova-wifi/voice/start.wav")); string(got) != "old-chime-start" {
							t.Fatalf("start.wav not rolled back: %q", string(got))
						}
						if _, rerr := os.Stat(filepath.Join(root, "opt/clova-wifi/voice/0.wav")); !os.IsNotExist(rerr) {
							t.Fatalf("newly-added 0.wav left behind after wifi-voice rollback")
						}
					}
					break
				}
				if err != nil {
					t.Fatalf("wave %s commit failed: %v\n%s", w.Name, err, out)
				}
				cleanSh := strings.ReplaceAll(cleanupHybridStage7, "/mnt/sys", root)
				if out, err := exec.Command("sh", "-c", cleanSh).CombinedOutput(); err != nil {
					t.Fatalf("wave %s cleanup failed: %v\n%s", w.Name, err, out)
				}
			}

			if tc.failWave == "" {
				for dst, want := range ov.Data {
					if got, rerr := os.ReadFile(filepath.Join(root, dst)); rerr != nil || string(got) != string(want) {
						t.Fatalf("committed Fola file %s mismatch: err=%v", dst, rerr)
					}
				}
			}
			for rel, want := range userFiles {
				if got, rerr := os.ReadFile(filepath.Join(root, rel)); rerr != nil || string(got) != want {
					t.Fatalf("user file %s mutated: err=%v got=%q", rel, rerr, string(got))
				}
			}
		})
	}
}

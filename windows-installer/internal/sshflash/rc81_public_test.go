package sshflash

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func rc81TestFirmwareDir(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("CG_RC81_FW")); env != "" {
		return env
	}
	cand := filepath.Join("..", "..", "firmware")
	if _, err := os.Stat(filepath.Join(cand, rc81PublicDirName, rc81ManifestName)); err == nil {
		return cand
	}
	t.Skip("firmware/rc81-public not present; set CG_RC81_FW to run RC8.1 offline simulation")
	return ""
}

func sha256FileHex(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func extractTarToDir(t *testing.T, tarBytes []byte, dst string) {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(tarBytes))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		target := filepath.Join(dst, filepath.FromSlash(hdr.Name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatalf("mkdir %s: %v", target, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatalf("mkdir parent %s: %v", target, err)
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatalf("read tar entry %s: %v", hdr.Name, err)
			}
			if err := os.WriteFile(target, data, os.FileMode(hdr.Mode&0777)); err != nil {
				t.Fatalf("write %s: %v", target, err)
			}
		}
	}
}

func simulateFreshInstallOffline(t *testing.T, fwDir string, webIntel bool) (rootDir string, clientSHA, releaseSHA, webSHA string) {
	t.Helper()
	m := &image121{
		files: map[string][]byte{
			rc81ClientDest:  []byte("legacy-v121-client-placeholder"),
			rc81ReleaseDest: []byte("CLOVA_VERSION=1.2.1\n"),
		},
		modes: map[string]int64{
			rc81ClientDest:  0755,
			rc81ReleaseDest: 0644,
		},
	}
	cfg := UserConfig{
		WiFiSSID:        "TestWiFi",
		WiFiPassword:    "TestPass1234",
		DeviceName:      "Clova-RC81-Sim",
		OTAURL:          "https://ota.example.invalid/v1",
		MCPEndpoint:     "wss://mcp.example.invalid/ws",
		WebIntelEnabled: webIntel,
	}
	cfgJSON, err := BuildConfigJSON(cfg)
	if err != nil {
		t.Fatalf("BuildConfigJSON: %v", err)
	}
	m.add(rc81ConfigDest, cfgJSON, 0600)

	if err := applyRC81PublicToImage(fwDir, m, webIntel); err != nil {
		t.Fatalf("applyRC81PublicToImage(webIntel=%v): %v", webIntel, err)
	}
	var tarBuf bytes.Buffer
	if err := m.stream(&tarBuf); err != nil {
		t.Fatalf("image121.stream: %v", err)
	}
	rootDir = t.TempDir()
	extractTarToDir(t, tarBuf.Bytes(), rootDir)

	clientSHA = sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ClientDest)))
	releaseSHA = sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ReleaseDest)))
	webPath := filepath.Join(rootDir, filepath.FromSlash(rc81WebIntelDest))
	if _, err := os.Stat(webPath); err == nil {
		webSHA = sha256FileHex(t, webPath)
	}
	return rootDir, clientSHA, releaseSHA, webSHA
}

func simulateUniversalUpdateOffline(t *testing.T, fwDir string, webIntel bool, preExistingWebIntel bool) (rootDir string, clientSHA, releaseSHA, webSHA string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell simulation requires POSIX sh")
	}
	rootDir = t.TempDir()
	for _, d := range []string{"usr/local/bin", "etc/xiaozhi", ".update121"} {
		if err := os.MkdirAll(filepath.Join(rootDir, filepath.FromSlash(d)), 0755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	// Seed pre-existing RC8 / v1.2.1 rootfs + custom user config.json.
	if err := os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81ClientDest)), []byte("old-rc8-client-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81ReleaseDest)), []byte("CLOVA_VERSION=1.2.1-rc8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	existingCfg := []byte("{\n  \"ota_url\": \"https://custom-user-ota.local/v1\",\n  \"device_name\": \"RuangTamu-Clova\",\n  \"mcp_endpoint\": \"wss://custom-mcp.local/ws\",\n  \"custom_user_key\": \"keep-me\"\n}\n")
	if err := os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81ConfigDest)), existingCfg, 0600); err != nil {
		t.Fatal(err)
	}
	if preExistingWebIntel {
		if err := os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81WebIntelDest)), []byte("stale-web-intel-binary"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	ov, err := loadRC81PublicOverlay(fwDir, webIntel)
	if err != nil || ov == nil {
		t.Fatalf("loadRC81PublicOverlay(webIntel=%v): ov=%v err=%v", webIntel, ov, err)
	}
	mergedCfg, err := mergeRC81WebIntelConfigJSON(existingCfg, webIntel)
	if err != nil {
		t.Fatalf("mergeRC81WebIntelConfigJSON: %v", err)
	}
	cfgSHA := digest121(mergedCfg)

	if err := os.WriteFile(filepath.Join(rootDir, ".update121", "client"), ov.Client.Data, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, ".update121", "release"), ov.Release.Data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, ".update121", "config.json"), mergedCfg, 0600); err != nil {
		t.Fatal(err)
	}
	webStageSHA := ""
	if webIntel && ov.WebIntel != nil {
		webStageSHA = ov.WebIntel.SHA256
		if err := os.WriteFile(filepath.Join(rootDir, ".update121", "webintel"), ov.WebIntel.Data, 0755); err != nil {
			t.Fatal(err)
		}
	}

	script := rc81CommitScript(rootDir, ov.Client.SHA256, ov.Release.SHA256, cfgSHA, webStageSHA, webIntel)
	cmd := exec.Command("sh", "-c", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rc81CommitScript failed: %v\noutput:\n%s", err, string(out))
	}

	clientSHA = sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ClientDest)))
	releaseSHA = sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ReleaseDest)))
	webPath := filepath.Join(rootDir, filepath.FromSlash(rc81WebIntelDest))
	if _, err := os.Stat(webPath); err == nil {
		webSHA = sha256FileHex(t, webPath)
	}
	return rootDir, clientSHA, releaseSHA, webSHA
}

func assertConfigWebIntel(t *testing.T, rootDir string, wantEnabled bool, wantCustomKey string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(rc81ConfigDest)))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	got, ok := doc["web_intel_enabled"].(bool)
	if !ok || got != wantEnabled {
		t.Fatalf("web_intel_enabled=%v (ok=%v), want %v", doc["web_intel_enabled"], ok, wantEnabled)
	}
	if wantCustomKey != "" {
		if doc["custom_user_key"] != wantCustomKey {
			t.Fatalf("custom_user_key=%v, want %q (user config lost!)", doc["custom_user_key"], wantCustomKey)
		}
		if doc["device_name"] != "RuangTamu-Clova" {
			t.Fatalf("device_name=%v, want RuangTamu-Clova", doc["device_name"])
		}
	}
}

func TestRC81FourOfflineSimulationScenarios(t *testing.T) {
	fwDir := rc81TestFirmwareDir(t)

	// 1. Fresh Install OFF (default)
	fOffRoot, fOffClient, fOffRel, fOffWeb := simulateFreshInstallOffline(t, fwDir, false)
	if fOffClient != RC81ClientSHA256 || fOffRel != RC81ReleaseSHA256 || fOffWeb != "" {
		t.Fatalf("Fresh OFF mismatch: client=%s rel=%s web=%q", fOffClient, fOffRel, fOffWeb)
	}
	assertConfigWebIntel(t, fOffRoot, false, "")
	t.Logf("[SIM 1/4 PASS] Fresh Install OFF: client=%s release=%s web_intel=ABSENT config=false", fOffClient, fOffRel)

	// 2. Fresh Install ON (opt-in)
	fOnRoot, fOnClient, fOnRel, fOnWeb := simulateFreshInstallOffline(t, fwDir, true)
	if fOnClient != RC81ClientSHA256 || fOnRel != RC81ReleaseSHA256 || fOnWeb != RC81WebIntelSHA256 {
		t.Fatalf("Fresh ON mismatch: client=%s rel=%s web=%q", fOnClient, fOnRel, fOnWeb)
	}
	assertConfigWebIntel(t, fOnRoot, true, "")
	t.Logf("[SIM 2/4 PASS] Fresh Install ON : client=%s release=%s web_intel=%s config=true", fOnClient, fOnRel, fOnWeb)

	// 3. Universal Update OFF (also cleans up any stale clova-web-rust and preserves user config)
	uOffRoot, uOffClient, uOffRel, uOffWeb := simulateUniversalUpdateOffline(t, fwDir, false, true)
	if uOffClient != RC81ClientSHA256 || uOffRel != RC81ReleaseSHA256 || uOffWeb != "" {
		t.Fatalf("Update OFF mismatch: client=%s rel=%s web=%q", uOffClient, uOffRel, uOffWeb)
	}
	assertConfigWebIntel(t, uOffRoot, false, "keep-me")
	t.Logf("[SIM 3/4 PASS] Univ Update OFF  : client=%s release=%s web_intel=ABSENT config=false (user keys preserved)", uOffClient, uOffRel)

	// 4. Universal Update ON (installs clova-web-rust and preserves user config)
	uOnRoot, uOnClient, uOnRel, uOnWeb := simulateUniversalUpdateOffline(t, fwDir, true, false)
	if uOnClient != RC81ClientSHA256 || uOnRel != RC81ReleaseSHA256 || uOnWeb != RC81WebIntelSHA256 {
		t.Fatalf("Update ON mismatch: client=%s rel=%s web=%q", uOnClient, uOnRel, uOnWeb)
	}
	assertConfigWebIntel(t, uOnRoot, true, "keep-me")
	t.Logf("[SIM 4/4 PASS] Univ Update ON   : client=%s release=%s web_intel=%s config=true (user keys preserved)", uOnClient, uOnRel, uOnWeb)

	// Cross-scenario byte-for-byte identity assertions: Fresh Install == Universal Update
	if fOffClient != uOffClient || fOnClient != uOnClient || fOffClient != fOnClient {
		t.Fatalf("client binary differs between Fresh Install and Universal Update")
	}
	if fOffRel != uOffRel || fOnRel != uOnRel || fOffRel != fOnRel {
		t.Fatalf("clova-release differs between Fresh Install and Universal Update")
	}
	if fOnWeb != uOnWeb {
		t.Fatalf("clova-web-rust differs between Fresh Install ON and Universal Update ON")
	}
	t.Logf("[IDENTITY PASS] Fresh Install and Universal Update produce byte-for-byte identical RC8.1 runtime binaries")
}

func TestRC81UpdateSpacePlan(t *testing.T) {
	fwDir := rc81TestFirmwareDir(t)
	ovOff, err := loadRC81PublicOverlay(fwDir, false)
	if err != nil {
		t.Fatal(err)
	}
	ovOn, err := loadRC81PublicOverlay(fwDir, true)
	if err != nil {
		t.Fatal(err)
	}
	planOff, err := calcRC81UpdateSpace(ovOff, 256)
	if err != nil {
		t.Fatal(err)
	}
	planOn, err := calcRC81UpdateSpace(ovOn, 256)
	if err != nil {
		t.Fatal(err)
	}
	if planOn.PreStageMinKiB <= planOff.PreStageMinKiB {
		t.Fatalf("expected Web Intel ON PreStageMinKiB (%d) > OFF (%d)", planOn.PreStageMinKiB, planOff.PreStageMinKiB)
	}
	t.Logf("[NAND SPACE PASS] OFF pre_min=%d KiB (post=%d KiB) | ON pre_min=%d KiB (post=%d KiB)",
		planOff.PreStageMinKiB, planOff.PostStageMinKiB, planOn.PreStageMinKiB, planOn.PostStageMinKiB)
}

func TestRC81TamperedBinaryRejected(t *testing.T) {
	fwDir := rc81TestFirmwareDir(t)
	tmpFw := t.TempDir()
	dstOv := filepath.Join(tmpFw, rc81PublicDirName)
	if err := os.MkdirAll(dstOv, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clova-xiaozhi-v2", "clova-release-rc81", "clova-web-rust", rc81ManifestName} {
		b, err := os.ReadFile(filepath.Join(fwDir, rc81PublicDirName, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstOv, name), b, 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Tamper clova-web-rust: OFF must still succeed (optional), ON must fail with RC81-HASH.
	webP := filepath.Join(dstOv, "clova-web-rust")
	wb, _ := os.ReadFile(webP)
	wb[len(wb)-1] ^= 0xFF
	_ = os.WriteFile(webP, wb, 0644)

	if _, err := loadRC81PublicOverlay(tmpFw, false); err != nil {
		t.Fatalf("OFF should ignore optional clova-web-rust, got err: %v", err)
	}
	if _, err := loadRC81PublicOverlay(tmpFw, true); err == nil || !strings.Contains(err.Error(), "RC81-HASH") {
		t.Fatalf("ON should reject tampered clova-web-rust with RC81-HASH, got: %v", err)
	}

	// Tamper clova-xiaozhi-v2: OFF must fail with RC81-HASH.
	cliP := filepath.Join(dstOv, "clova-xiaozhi-v2")
	cb, _ := os.ReadFile(cliP)
	cb[len(cb)-1] ^= 0xFF
	_ = os.WriteFile(cliP, cb, 0644)
	if _, err := loadRC81PublicOverlay(tmpFw, false); err == nil || !strings.Contains(err.Error(), "RC81-HASH") {
		t.Fatalf("OFF should reject tampered clova-xiaozhi-v2 with RC81-HASH, got: %v", err)
	}
}

func TestRC81CommitRollbackOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell simulation requires POSIX sh")
	}
	fwDir := rc81TestFirmwareDir(t)
	ov, err := loadRC81PublicOverlay(fwDir, true)
	if err != nil {
		t.Fatal(err)
	}

	rootDir := t.TempDir()
	for _, d := range []string{"usr/local/bin", "etc/xiaozhi", ".update121"} {
		_ = os.MkdirAll(filepath.Join(rootDir, filepath.FromSlash(d)), 0755)
	}
	origClient := []byte("original-rc8-client-must-survive")
	origRel := []byte("CLOVA_VERSION=1.2.1-rc8-orig\n")
	origClientSHA := digest121(origClient)
	origRelSHA := digest121(origRel)

	_ = os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81ClientDest)), origClient, 0755)
	_ = os.WriteFile(filepath.Join(rootDir, filepath.FromSlash(rc81ReleaseDest)), origRel, 0644)
	// Force mv -f .update121/config.json etc/xiaozhi/config.json to fail by making config.json a non-empty directory.
	_ = os.MkdirAll(filepath.Join(rootDir, filepath.FromSlash(rc81ConfigDest), "blocker"), 0755)

	cfgBytes := []byte("{\"web_intel_enabled\":true}\n")
	_ = os.WriteFile(filepath.Join(rootDir, ".update121", "client"), ov.Client.Data, 0755)
	_ = os.WriteFile(filepath.Join(rootDir, ".update121", "release"), ov.Release.Data, 0644)
	_ = os.WriteFile(filepath.Join(rootDir, ".update121", "webintel"), ov.WebIntel.Data, 0755)
	_ = os.WriteFile(filepath.Join(rootDir, ".update121", "config.json"), cfgBytes, 0600)

	script := rc81CommitScript(rootDir, ov.Client.SHA256, ov.Release.SHA256, digest121(cfgBytes), ov.WebIntel.SHA256, true)
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	if err == nil {
		t.Fatalf("expected commit to fail and trigger rollback, but succeeded")
	}
	if !strings.Contains(string(out), "UPDATE-COMMIT") || !strings.Contains(string(out), "dipulihkan") {
		t.Fatalf("expected UPDATE-COMMIT rollback message, got: %s", string(out))
	}
	if got := sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ClientDest))); got != origClientSHA {
		t.Fatalf("rollback failed to restore client: got=%s want=%s", got, origClientSHA)
	}
	if got := sha256FileHex(t, filepath.Join(rootDir, filepath.FromSlash(rc81ReleaseDest))); got != origRelSHA {
		t.Fatalf("rollback failed to restore release: got=%s want=%s", got, origRelSHA)
	}
	if _, err := os.Stat(filepath.Join(rootDir, filepath.FromSlash(rc81WebIntelDest))); !os.IsNotExist(err) {
		t.Fatalf("rollback failed to remove newly staged clova-web-rust")
	}
	t.Logf("[ROLLBACK PASS] Mid-commit failure cleanly restored original client, release, and removed staged webintel")
}

func TestRC81NoHybridPrivateFeatures(t *testing.T) {
	fwDir := rc81TestFirmwareDir(t)
	ov, err := loadRC81PublicOverlay(fwDir, true)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{
		"Hybrid v1.4",
		"hybrid-v1.4",
		"ClovaGenius-Hybrid",
		"/api/local/media",
		"standalone_media",
		"android_local_api",
	}
	for _, needle := range forbidden {
		if bytes.Contains(ov.Client.Data, []byte(needle)) {
			t.Fatalf("forbidden Hybrid Private string %q found in RC8.1 client binary", needle)
		}
		if bytes.Contains(ov.Release.Data, []byte(needle)) {
			t.Fatalf("forbidden Hybrid Private string %q found in RC8.1 clova-release", needle)
		}
		if bytes.Contains(ov.WebIntel.Data, []byte(needle)) {
			t.Fatalf("forbidden Hybrid Private string %q found in clova-web-rust", needle)
		}
	}
	t.Logf("[HYGIENE PASS] Zero Hybrid Private markers in RC8.1 client, release, and clova-web-rust")
}

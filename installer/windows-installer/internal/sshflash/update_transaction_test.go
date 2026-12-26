package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestUpdateSpacePlanInvalidAndExecBudgets(t *testing.T) {
	if _, err := calcUpdateSpace121(0, 286); err == nil || !strings.Contains(err.Error(), "UPDATE-STAGE") {
		t.Fatalf("expected UPDATE-STAGE for zero client size, got %v", err)
	}
	if _, err := calcUpdateSpace121(10944664, 0); err == nil || !strings.Contains(err.Error(), "UPDATE-STAGE") {
		t.Fatalf("expected UPDATE-STAGE for zero release size, got %v", err)
	}
	plan, err := calcUpdateSpace121(10944664, 286)
	if err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{
		"preflight": updatePreflight121(targetSHA, 10944664, 286),
		"postStage": postStageCheck121(plan.PostStageMinKiB),
		"commit":    fmt.Sprintf(commit121, targetSHA, releaseSHA),
		"cleanup":   cleanupStagingScript121,
		"unmount":   unmountRebootScript121,
	} {
		if len(script) > MaxSSHExecBytes {
			t.Fatalf("%s script exceeds MaxSSHExecBytes: %d > %d", name, len(script), MaxSSHExecBytes)
		}
		for _, forbidden := range []string{"authorized_keys", "enable_ssh", "root/.ssh", "etc/xiaozhi", "wpa_clova.conf", "wifi-profiles.json"} {
			if strings.Contains(script, forbidden) {
				t.Fatalf("%s script references forbidden path %q", name, forbidden)
			}
		}
	}
}

func TestPostStageAndCommitFailuresShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("offline shell simulation")
	}
	plan, err := calcUpdateSpace121(10944664, 286)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, code, dfFree string
		syncFail           bool
	}{
		{"ok-after-15476", "", "4316", false},
		{"limit-exact", "POSTSPACE", strconv.Itoa(plan.PostStageMinKiB), false},
		{"too-low", "POSTSPACE", "3000", false},
		{"sync-fail", "SYNC", "4316", true},
		{"df-fail", "DF", "4316", false},
		{"link-client", "LINK", "4316", false},
		{"missing-release", "FILE", "4316", false},
	} {
		t.Run("poststage_"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, ".update121"), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.name == "link-client" {
				if err := os.Symlink("other", filepath.Join(root, ".update121/client")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(root, ".update121/client"), []byte("new"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name != "missing-release" {
				if err := os.WriteFile(filepath.Join(root, ".update121/release"), []byte("rel"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			dfCmd := fmt.Sprintf("echo 'vol 30000 25684 %s 85%% /mnt/sys'", tc.dfFree)
			if tc.name == "df-fail" {
				dfCmd = "return 1"
			}
			syncCmd := ":"
			if tc.syncFail {
				syncCmd = "return 1"
			}
			prefix := "sync(){ " + syncCmd + "; }\ndf(){ " + dfCmd + "; }\n"
			script := prefix + strings.ReplaceAll(postStageCheck121(plan.PostStageMinKiB), "/mnt/sys", root)
			out, e := exec.Command("sh", "-c", script).CombinedOutput()
			if (e == nil) != (tc.code == "") || (tc.code != "" && !strings.Contains(string(out), "UPDATE-"+tc.code+" ")) {
				t.Fatalf("got err=%v out=%s", e, out)
			}
			if tc.code == "" && !strings.Contains(string(out), "UPDATE-POSTCAPACITY tersedia="+tc.dfFree+" KiB") {
				t.Fatalf("missing UPDATE-POSTCAPACITY: %s", out)
			}
		})
	}

	for _, tc := range []struct {
		name           string
		wantCode       string
		wantLive       string
		wantRel        string
		wantOldPresent bool
	}{
		{"ok", "", "new-client", "new-rel", false},
		{"bad-client-hash", "HASH", "old-client", "old-rel", false},
		{"bad-release-hash", "HASH", "old-client", "old-rel", false},
		{"presync-fail", "SYNC", "old-client", "old-rel", false},
		{"ln-fail", "STAGE", "old-client", "old-rel", false},
		{"mv-client-fail-intact", "COMMIT", "old-client", "old-rel", false},
		{"mv-release-rollback-ok", "COMMIT", "old-client", "old-rel", false},
		{"mv-release-rollback-fail", "ROLLBACK", "new-client", "old-rel", true},
		{"mv-release-rollback-sync-fail", "ROLLBACK", "old-client", "old-rel", false},
		{"rm-old-fail", "CLEANUP", "new-client", "new-rel", true},
		{"postsync-fail", "SYNC", "new-client", "new-rel", false},
	} {
		t.Run("commit_"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range []string{"usr/local/bin", "etc", ".update121"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0700); err != nil {
					t.Fatal(err)
				}
			}
			oldC, oldR := []byte("old-client"), []byte("old-rel")
			newC, newR := []byte("new-client"), []byte("new-rel")
			mustWrite := func(rel string, v []byte) {
				if err := os.WriteFile(filepath.Join(root, rel), v, 0700); err != nil {
					t.Fatal(err)
				}
			}
			mustWrite("usr/local/bin/clova-xiaozhi-v2", oldC)
			mustWrite("etc/clova-release", oldR)
			mustWrite(".update121/client", newC)
			mustWrite(".update121/release", newR)

			cHash, rHash := digest121(newC), digest121(newR)
			if tc.name == "bad-client-hash" {
				cHash = digest121(nil)
			}
			if tc.name == "bad-release-hash" {
				rHash = digest121(nil)
			}
			prefix := `
SYNC_N=0
sync(){
  SYNC_N=$((SYNC_N+1))
  if [ "$MODE" = "presync-fail" ] && [ "$SYNC_N" -eq 1 ]; then return 1; fi
  if [ "$MODE" = "mv-release-rollback-sync-fail" ] && [ "$SYNC_N" -eq 2 ]; then return 1; fi
  if [ "$MODE" = "postsync-fail" ] && [ "$SYNC_N" -eq 2 ]; then return 1; fi
  return 0
}
ln(){
  if [ "$MODE" = "ln-fail" ]; then return 1; fi
  command ln "$@"
}
mv(){
  if [ "$MODE" = "mv-client-fail-intact" ] && [ "$2" = ".update121/client" ]; then return 1; fi
  if [ "$MODE" = "mv-release-rollback-ok" ] && [ "$2" = ".update121/release" ]; then return 1; fi
  if [ "$MODE" = "mv-release-rollback-sync-fail" ] && [ "$2" = ".update121/release" ]; then return 1; fi
  if [ "$MODE" = "mv-release-rollback-fail" ]; then
    if [ "$2" = ".update121/release" ] || [ "$2" = ".update121/old" ]; then return 1; fi
  fi
  command mv "$@"
}
rm(){
  if [ "$MODE" = "rm-old-fail" ] && [ "$1" = ".update121/old" ]; then return 1; fi
  command rm "$@"
}
`
			script := prefix + strings.ReplaceAll(fmt.Sprintf(commit121, cHash, rHash), "/mnt/sys", root)
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = append(os.Environ(), "MODE="+tc.name)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (tc.wantCode == "") || (tc.wantCode != "" && !strings.Contains(string(out), "UPDATE-"+tc.wantCode+" ")) {
				t.Fatalf("mode=%s err=%v out=%s", tc.name, err, out)
			}
			liveB, _ := os.ReadFile(filepath.Join(root, "usr/local/bin/clova-xiaozhi-v2"))
			relB, _ := os.ReadFile(filepath.Join(root, "etc/clova-release"))
			if string(liveB) != tc.wantLive || string(relB) != tc.wantRel {
				t.Fatalf("mode=%s state mismatch: live=%q (want %q), rel=%q (want %q)", tc.name, liveB, tc.wantLive, relB, tc.wantRel)
			}
			_, oldErr := os.Stat(filepath.Join(root, ".update121/old"))
			if (oldErr == nil) != tc.wantOldPresent {
				t.Fatalf("mode=%s .update121/old present=%v want=%v", tc.name, oldErr == nil, tc.wantOldPresent)
			}
		})
	}

	t.Run("cleanup_refuses_old_and_symlink", func(t *testing.T) {
		rootOld := t.TempDir()
		_ = os.MkdirAll(filepath.Join(rootOld, ".update121"), 0700)
		_ = os.WriteFile(filepath.Join(rootOld, ".update121/old"), []byte("keep"), 0600)
		_ = os.WriteFile(filepath.Join(rootOld, ".update121/client"), []byte("c"), 0600)
		if err := exec.Command("sh", "-c", strings.ReplaceAll(cleanupStagingScript121, "/mnt/sys", rootOld)).Run(); err == nil {
			t.Fatal("cleanup must refuse when .update121/old exists")
		}
		if _, err := os.Stat(filepath.Join(rootOld, ".update121/old")); err != nil {
			t.Fatal("cleanup deleted rollback link old")
		}
		if _, err := os.Stat(filepath.Join(rootOld, ".update121/client")); err != nil {
			t.Fatal("cleanup deleted staged client while old existed")
		}

		rootSym := t.TempDir()
		target := filepath.Join(rootSym, "real")
		_ = os.MkdirAll(target, 0700)
		_ = os.WriteFile(filepath.Join(target, "client"), []byte("keep"), 0600)
		_ = os.Symlink(target, filepath.Join(rootSym, ".update121"))
		if err := exec.Command("sh", "-c", strings.ReplaceAll(cleanupStagingScript121, "/mnt/sys", rootSym)).Run(); err == nil {
			t.Fatal("cleanup must refuse symlinked .update121")
		}
		if _, err := os.Stat(filepath.Join(target, "client")); err != nil {
			t.Fatal("cleanup followed symlinked .update121")
		}
	})
}

func makeSyntheticTier4Checkpoint(t *testing.T, owner *Client, oldClient []byte) *BackupReceipt {
	t.Helper()
	dir := t.TempDir()
	writeTarGz := func(fname string, entries map[string][]byte) string {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for name, body := range entries {
			h := &tar.Header{Name: "./" + name, Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, fname)
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return digest121(buf.Bytes())
	}
	sysHash := writeTarGz("mtd1-system-backup.tar.gz", map[string][]byte{
		"system/workdir/evn_amlogic.sh":     []byte("#!/bin/sh\n"),
		"system/workdir/misc/config":        []byte("cfg"),
		"system/workdir/lib/alsa/alsa.conf": []byte("alsa"),
		"etc/clova-release":                 []byte("old"),
		"etc/init.d/S99xiaozhi":             []byte("#!/bin/sh\n"),
		"usr/local/bin/clova-xiaozhi-v2":    oldClient,
	})
	cfgHash := writeTarGz("user-config-checkpoint.tar.gz", map[string][]byte{
		"etc/xiaozhi/config.json": []byte("{}"),
	})
	sums := fmt.Sprintf("%s  mtd1-system-backup.tar.gz\n%s  user-config-checkpoint.tar.gz\n", sysHash, cfgHash)
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(sums), 0600); err != nil {
		t.Fatal(err)
	}
	return &BackupReceipt{owner: owner, Dir: dir, Verified: true, HasConfigCheckpoint: true}
}

func TestUpdateFirmwareOrchestrationMock(t *testing.T) {
	fx := os.Getenv("CLOVA_FIXTURES")
	if fx == "" {
		t.Skip("set CLOVA_FIXTURES to run UpdateFirmware mock orchestration")
	}
	oldClient, err := os.ReadFile(filepath.Join(fx, "v11"))
	if err != nil {
		t.Fatal(err)
	}
	deltaPath := filepath.Join(fx, "client-v1.2.1.delta")
	dummyOwner := &Client{}
	cp := makeSyntheticTier4Checkpoint(t, dummyOwner, oldClient)

	cases := []struct {
		name        string
		failStage   string
		failErr     error
		wantErrPart string
		wantCleanup bool
		wantReboot  bool
	}{
		{"ok_15476", "", nil, "", true, true},
		{"preflight_stale_no_cleanup", "preflight", errors.New("UPDATE-STALE sudah ada"), "UPDATE-STALE", false, false},
		{"write_client_fail", "write_client", errors.New("disk full"), "UPDATE-WRITE", true, false},
		{"write_release_fail", "write_release", errors.New("io error"), "UPDATE-WRITE", true, false},
		{"poststage_space_fail", "poststage", errors.New("UPDATE-POSTSPACE Sisa 3000 KiB"), "UPDATE-POSTSPACE", true, false},
		{"commit_rollback_ok", "commit", errors.New("UPDATE-COMMIT klien lama dipulihkan"), "UPDATE-COMMIT", true, false},
		{"commit_rollback_fail_preserves_staging", "commit", errors.New("UPDATE-ROLLBACK gagal"), "UPDATE-ROLLBACK", false, false},
		{"commit_ambiguous_eof_preserves_staging", "commit", errors.New("EOF"), "status tidak pasti", false, false},
		{"commit_cleanup_fail_preserves_staging", "commit", errors.New("UPDATE-CLEANUP gagal"), "UPDATE-CLEANUP", false, false},
		{"commit_postsync_fail_preserves_staging", "commit", errors.New("UPDATE-SYNC Update terpasang, tetapi gagal sinkronisasi UBIFS setelah commit."), "sinkronisasi akhir", false, false},
		{"unmount_fail_no_reboot", "unmount", errors.New("UPDATE-UNMOUNT gagal"), "UPDATE-UNMOUNT", true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ranCleanup, ranCommit, ranPostStage, ranUnmount bool
			var logs []string
			c := &Client{
				runStdinHook: func(cmd string, stdin []byte) ([]byte, []byte, int, error) {
					if strings.Contains(cmd, ".update121/client") {
						if tc.failStage == "write_client" {
							return nil, []byte("err"), 1, tc.failErr
						}
						if len(stdin) != 10944664 {
							t.Fatalf("unexpected client size: %d", len(stdin))
						}
						return nil, nil, 0, nil
					}
					if strings.Contains(cmd, ".update121/release") {
						if tc.failStage == "write_release" {
							return nil, []byte("err"), 1, tc.failErr
						}
						return nil, nil, 0, nil
					}
					return nil, nil, 0, fmt.Errorf("unexpected stdin cmd: %s", cmd)
				},
				runHook: func(cmd string) (string, error) {
					switch {
					case strings.Contains(cmd, "UPDATE-CAPACITY "):
						if !strings.Contains(cmd, "perlu_awal=15004 KiB") {
							t.Fatalf("preflight missing expected 15004 KiB threshold: %s", cmd)
						}
						if tc.failStage == "preflight" {
							return "", tc.failErr
						}
						return "UPDATE-CAPACITY tersedia=15476 KiB perlu_awal=15004 KiB sisa_komit_min=3844 KiB", nil
					case strings.Contains(cmd, "UPDATE-POSTCAPACITY "):
						ranPostStage = true
						if !strings.Contains(cmd, "3844") {
							t.Fatalf("post-stage missing expected 3844 KiB threshold: %s", cmd)
						}
						if tc.failStage == "poststage" {
							return "", tc.failErr
						}
						return "UPDATE-POSTCAPACITY tersedia=4316 KiB sisa_komit_min=3844 KiB", nil
					case strings.Contains(cmd, "sha256sum -c - || fail HASH \"Checksum"):
						if !ranPostStage {
							t.Fatal("commit ran before post-stage space verification")
						}
						ranCommit = true
						if tc.failStage == "commit" {
							return "", tc.failErr
						}
						return "", nil
					case strings.Contains(cmd, "rmdir .update121"):
						ranCleanup = true
						return "", nil
					case strings.Contains(cmd, "reboot -f"):
						ranUnmount = true
						if tc.failStage == "unmount" {
							return "", tc.failErr
						}
						return "", nil
					case cmd == "sync; umount /mnt/sys && ubidetach -m 1":
						return "", nil
					default:
						return "", fmt.Errorf("unexpected command: %s", cmd)
					}
				},
			}
			cp.owner = c
			err := c.UpdateFirmware(deltaPath, cp, true, nil, func(s string) { logs = append(logs, s) })
			if (err == nil) != (tc.wantErrPart == "") {
				t.Fatalf("err=%v wantPart=%q", err, tc.wantErrPart)
			}
			if tc.wantErrPart != "" && !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("err=%q missing %q", err.Error(), tc.wantErrPart)
			}
			if ranCleanup != tc.wantCleanup {
				t.Fatalf("ranCleanup=%v want=%v (err=%v)", ranCleanup, tc.wantCleanup, err)
			}
			if tc.failStage == "poststage" || tc.failStage == "write_client" || tc.failStage == "write_release" || tc.failStage == "preflight" {
				if ranCommit {
					t.Fatal("commit must not run after earlier failure")
				}
			}
			if tc.wantReboot && (!ranUnmount || !ranPostStage || !ranCommit) {
				t.Fatalf("expected full success sequence: post=%v commit=%v reboot=%v", ranPostStage, ranCommit, ranUnmount)
			}
			if tc.name == "ok_15476" && len(logs) < 2 {
				t.Fatalf("expected both pre- and post-stage capacity logs, got %v", logs)
			}
		})
	}
}

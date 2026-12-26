package sshflash

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestUpdatePreflight121(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("offline shell simulation")
	}
	plan, err := calcUpdateSpace121(10944664, 286)
	if err != nil {
		t.Fatal(err)
	}
	// Exact LEB-124 geometry check for 10944664 B client + 286 B release:
	//   client=87 LEB (10788 KiB), release=1 LEB (124 KiB) => staged=88 LEB (10912 KiB)
	//   meta=2 LEB (248 KiB), commit=2 LEB (248 KiB), overhead=5 LEB (620 KiB), gc=24 LEB (2976 KiB)
	//   pre=121 LEB (15004 KiB), post=31 LEB (3844 KiB)
	if plan.ClientLEBs != 87 || plan.ReleaseLEBs != 1 || plan.StagedDataKiB != 10912 ||
		plan.PreStageMinKiB != 15004 || plan.PostStageMinKiB != 3844 {
		t.Fatalf("unexpected space plan: %+v", plan)
	}
	if 15476 <= plan.PreStageMinKiB {
		t.Fatalf("real case 15476 KiB must pass pre-stage limit %d KiB", plan.PreStageMinKiB)
	}
	if plan.PreStageMinKiB > 16384 {
		t.Fatalf("plan %d KiB appears to double-count live files or inflate floor", plan.PreStageMinKiB)
	}

	limitStr := strconv.Itoa(plan.PreStageMinKiB)
	passStr := strconv.Itoa(plan.PreStageMinKiB + 1)

	for _, tc := range []struct {
		name, code, dfFree string
		size               int
	}{
		{"real-15476", "", "15476", 10944664},
		{"normal", "", passStr, 10944664},
		{"wrapped", "", passStr, 10944664},
		{"limit", "SPACE", limitStr, 10944664},
		{"missing", "FILE", "15476", 10944664},
		{"link", "LINK", "15476", 10944664},
		{"stale", "STALE", "15476", 10944664},
		{"bad-hash", "HASH", "15476", 10944664},
		{"invalid", "DF", "xx", 10944664},
		{"df", "DF", "15476", 10944664},
		{"attach", "ATTACH", "15476", 10944664},
		{"mount", "MOUNT", "15476", 10944664},
		{"larger", "SPACE", "16385", 15 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			must := func(e error) {
				if e != nil {
					t.Fatal(e)
				}
			}
			for _, p := range []string{"usr/local/bin", "etc"} {
				must(os.MkdirAll(filepath.Join(root, p), 0700))
			}
			old := []byte("client")
			live := filepath.Join(root, "usr/local/bin/clova-xiaozhi-v2")
			must(os.WriteFile(live, old, 0600))
			rel := filepath.Join(root, "etc/clova-release")
			hash := digest121(old)
			df := fmt.Sprintf("echo 'vol 30000 13615 %s 45%% /mnt/sys'", tc.dfFree)
			switch tc.name {
			case "wrapped":
				df = fmt.Sprintf("echo vol; echo '30000 13615 %s 45%% /mnt/sys'", tc.dfFree)
			case "df":
				df = "return 1"
			case "bad-hash":
				hash = digest121(nil)
			case "link":
				must(os.Symlink("other", rel))
			case "stale":
				must(os.Mkdir(filepath.Join(root, ".update121"), 0700))
			}
			if tc.name != "missing" && tc.name != "link" {
				must(os.WriteFile(rel, old, 0600))
			}
			script := updatePreflight121(hash, tc.size, 286)
			if len(script) > MaxSSHExecBytes {
				t.Fatalf("exec budget exceeded: %d > %d", len(script), MaxSSHExecBytes)
			}
			prefix := `umount(){ :; }; ubidetach(){ :; }
ubiattach(){ echo 'available 0 LEBs'; test "$MODE" != attach; }
mount(){ test "$MODE" != mount; }
df(){ ` + df + `; }
`
			cmd := exec.Command("sh", "-c", prefix+strings.ReplaceAll(script, "/mnt/sys", "."))
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "MODE="+tc.name)
			out, e := cmd.CombinedOutput()
			if (e == nil) != (tc.code == "") || (tc.code != "" && !strings.Contains(string(out), "UPDATE-"+tc.code+" ")) {
				t.Fatalf("mode=%s err=%v out=%s", tc.name, e, out)
			}
			if tc.code == "" && !strings.Contains(string(out), "UPDATE-CAPACITY tersedia="+tc.dfFree+" KiB") {
				t.Fatalf("missing capacity line: %s", out)
			}
			if tc.name == "limit" && !strings.Contains(string(out), "Tersedia "+limitStr+" KiB pada mtd1. Perlu lebih dari "+limitStr+" KiB.") {
				t.Fatalf("unexpected UPDATE-SPACE format: %s", out)
			}
			_, err := os.Stat(filepath.Join(root, ".update121"))
			if (err == nil) != (tc.code == "" || tc.name == "stale") {
				t.Fatal("unexpected staging state")
			}
			b, err := os.ReadFile(live)
			must(err)
			if digest121(b) != digest121(old) {
				t.Fatal("changed live client")
			}
		})
	}
}

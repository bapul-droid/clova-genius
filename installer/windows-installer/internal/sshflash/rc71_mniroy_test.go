package sshflash

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMNIROYFreshInstallPublicRootfs(t *testing.T) {
	qaDir := os.Getenv("CG_MNIROY_DIR")
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	if qaDir == "" || fw == "" || wavPath == "" || runtime.GOOS == "windows" {
		t.Skip("set CG_MNIROY_DIR, CG_FW, CG_WAV")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	for _, ver := range []string{"1.0.0", "2.0.2"} {
		t.Run("public_"+ver, func(t *testing.T) {
			dir := filepath.Join(qaDir, ver)
			tarPath := filepath.Join(dir, system121)
			if _, err := os.Stat(tarPath); err != nil {
				t.Fatalf("missing %s: %v", tarPath, err)
			}
			// Must NEVER be classified as reusable factory stock.
			if isVerifiedStockArchive(tarPath) {
				t.Fatalf("MNIROY %s was misclassified as reusable factory stock", ver)
			}
			m, err := make121(fw, dir, UserConfig{WiFiSSID: "lab-mniroy"}, decode)
			if err != nil {
				t.Fatalf("make121 failed on MNIROY %s: %v", ver, err)
			}
			if m.meta == nil || !m.meta.isMNIROY || !strings.HasPrefix(m.rev, "MNIROY / ") {
				t.Fatalf("unexpected MNIROY meta/rev: rev=%q meta=%+v", m.rev, m.meta)
			}
			if err := verifyAssembledImageABI(m, m.meta); err != nil {
				t.Fatalf("assembled ABI check failed for %s: %v", ver, err)
			}
			prep := m.preparation()
			if len(prep) > MaxSSHExecBytes {
				t.Fatalf("preparation exceeds MaxSSHExecBytes: %d", len(prep))
			}
			preWipe := strings.Split(prep, "rm -rf")[0]
			for _, want := range []string{
				"test ! -e etc/clova-release; test ! -L etc/clova-release",
				"test ! -e usr/local/bin/clova-xiaozhi-v2; test ! -L usr/local/bin/clova-xiaozhi-v2",
				"usr/bin/xiaozhi-clova",
				"etc/init.d/S99xiaozhi",
				"sha256sum -c -",
			} {
				if !strings.Contains(preWipe, want) {
					t.Fatalf("MNIROY live guard missing %q", want)
				}
			}
			// Must not retain third-party client or dhcpcd lease with backslashes in output image.
			if _, exists := m.files["usr/bin/xiaozhi-clova"]; exists {
				t.Fatal("third-party client must not be copied into output image")
			}
			for n := range m.files {
				if strings.Contains(n, "\\") {
					t.Fatalf("inert backslash file leaked into output image")
				}
			}
			t.Logf("MNIROY %s -> accepted as %q (%d files, prep=%d B)", ver, m.rev, len(m.files), len(prep))
		})
	}
}

func TestMNIROYNegativeGuards(t *testing.T) {
	qaDir := os.Getenv("CG_MNIROY_DIR")
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	if qaDir == "" || fw == "" || wavPath == "" || runtime.GOOS == "windows" {
		t.Skip("set CG_MNIROY_DIR, CG_FW, CG_WAV")
	}
	srcTar := filepath.Join(qaDir, "1.0.0", system121)
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	mutateAndRun := func(t *testing.T, edit func(name string, h *tar.Header, body []byte) (bool, string, *tar.Header, []byte), extra []tar.Header, extraBody map[string][]byte) error {
		t.Helper()
		f, err := os.Open(srcTar)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		gzr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		defer gzr.Close()
		tr := tar.NewReader(gzr)

		dir := t.TempDir()
		out, err := os.Create(filepath.Join(dir, system121))
		if err != nil {
			t.Fatal(err)
		}
		gzw, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
		tw := tar.NewWriter(gzw)
		for {
			h, e := tr.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				t.Fatal(e)
			}
			var body []byte
			if h.Typeflag == tar.TypeReg {
				body, e = io.ReadAll(tr)
				if e != nil {
					t.Fatal(e)
				}
			}
			nh := *h
			clean := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
			keep, nn, mh, nb := true, h.Name, &nh, body
			if edit != nil {
				keep, nn, mh, nb = edit(clean, &nh, body)
			}
			if !keep {
				continue
			}
			mh.Name = nn
			if mh.Typeflag == tar.TypeReg {
				mh.Size = int64(len(nb))
			} else {
				mh.Size = 0
			}
			if err := tw.WriteHeader(mh); err != nil {
				t.Fatal(err)
			}
			if mh.Typeflag == tar.TypeReg && len(nb) > 0 {
				if _, err := tw.Write(nb); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, eh := range extra {
			eb := extraBody[eh.Name]
			if eh.Typeflag == tar.TypeReg {
				eh.Size = int64(len(eb))
			}
			if eh.Mode == 0 {
				eh.Mode = 0o755
			}
			if err := tw.WriteHeader(&eh); err != nil {
				t.Fatal(err)
			}
			if eh.Typeflag == tar.TypeReg && len(eb) > 0 {
				if _, err := tw.Write(eb); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gzw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		_, merr := make121(fw, dir, UserConfig{WiFiSSID: "lab-mniroy"}, decode)
		return merr
	}

	t.Run("without_inert_file", func(t *testing.T) {
		removed := false
		err := mutateAndRun(t, func(n string, h *tar.Header, b []byte) (bool, string, *tar.Header, []byte) {
			if strings.HasPrefix(n, "var/") && strings.Contains(n, "\\") {
				removed = true
				return false, h.Name, h, b
			}
			return true, h.Name, h, b
		}, nil, nil)
		if !removed || err != nil {
			t.Fatalf("fallback without inert file: removed=%v err=%v", removed, err)
		}
	})
	for _, mode := range []string{"linked_local", "alias_parent", "client_only", "comment_only", "implicit_config"} {
		t.Run(mode, func(t *testing.T) {
			var extra []tar.Header
			if mode == "linked_local" {
				extra = []tar.Header{{Name: "usr/local", Typeflag: tar.TypeSymlink, Linkname: "other"}}
			}
			if mode == "alias_parent" {
				extra = []tar.Header{{Name: "var/qa", Typeflag: tar.TypeSymlink, Linkname: "other"}, {Name: "var/qa\\file", Typeflag: tar.TypeReg}}
			}
			if mode == "implicit_config" {
				extra = []tar.Header{{Name: "etc/xiaozhi/offline-test", Typeflag: tar.TypeReg}}
			}
			err := mutateAndRun(t, func(n string, h *tar.Header, b []byte) (bool, string, *tar.Header, []byte) {
				if mode == "linked_local" && n == "usr/local" || mode == "client_only" && (n == "etc/init.d/S99xiaozhi" || n == "etc/xiaozhi" || strings.HasPrefix(n, "etc/xiaozhi/")) || mode == "implicit_config" && n == "etc/xiaozhi" {
					return false, h.Name, h, b
				}
				if mode == "comment_only" && n == "etc/init.d/S99xiaozhi" {
					b = []byte("#!/bin/sh\n# /usr/bin/xiaozhi-clova\n")
				}
				return true, h.Name, h, b
			}, extra, nil)
			if mode == "implicit_config" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("unsafe combination accepted")
			}
		})
	}
	t.Run("genius_clova_release_not_bypassed", func(t *testing.T) {
		err := mutateAndRun(t, nil,
			[]tar.Header{{Name: "./etc/clova-release", Typeflag: tar.TypeReg}},
			map[string][]byte{"./etc/clova-release": []byte("CLOVA_VERSION=1.1.0\n")},
		)
		if err == nil || !strings.Contains(err.Error(), "penanda Xiaozhi") {
			t.Fatalf("Genius etc/clova-release must NOT be bypassed: got %v", err)
		}
	})

	t.Run("genius_client_not_bypassed", func(t *testing.T) {
		err := mutateAndRun(t, nil,
			[]tar.Header{{Name: "./usr/local/bin/clova-xiaozhi-v2", Typeflag: tar.TypeReg}},
			map[string][]byte{"./usr/local/bin/clova-xiaozhi-v2": []byte("genius")},
		)
		if err == nil || !strings.Contains(err.Error(), "penanda Xiaozhi") {
			t.Fatalf("Genius client marker must NOT be bypassed: got %v", err)
		}
	})

	t.Run("non_elf_xiaozhi_clova_rejected", func(t *testing.T) {
		err := mutateAndRun(t, func(name string, h *tar.Header, body []byte) (bool, string, *tar.Header, []byte) {
			if name == "usr/bin/xiaozhi-clova" {
				return true, h.Name, h, []byte("not-an-elf-binary")
			}
			return true, h.Name, h, body
		}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "penanda Xiaozhi") {
			t.Fatalf("non-ELF xiaozhi-clova must be rejected: got %v", err)
		}
	})

	t.Run("bad_supervisor_rejected", func(t *testing.T) {
		err := mutateAndRun(t, func(name string, h *tar.Header, body []byte) (bool, string, *tar.Header, []byte) {
			if name == "etc/init.d/S99xiaozhi" {
				return true, h.Name, h, []byte("#!/bin/sh\necho unrelated\n")
			}
			return true, h.Name, h, body
		}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "penanda Xiaozhi") {
			t.Fatalf("unrelated S99xiaozhi must be rejected: got %v", err)
		}
	})

	t.Run("backslash_outside_var_rejected", func(t *testing.T) {
		err := mutateAndRun(t, nil,
			[]tar.Header{{Name: "./etc/bad\\name", Typeflag: tar.TypeReg}},
			map[string][]byte{"./etc/bad\\name": []byte("x")},
		)
		if err == nil || !strings.Contains(err.Error(), "tidak aman") {
			t.Fatalf("backslash outside var/ must be rejected: got %v", err)
		}
	})

	t.Run("traversal_after_backslash_norm_rejected", func(t *testing.T) {
		err := mutateAndRun(t, nil,
			[]tar.Header{{Name: "./var/db/..\\etc\\passwd", Typeflag: tar.TypeReg}},
			map[string][]byte{"./var/db/..\\etc\\passwd": []byte("x")},
		)
		if err == nil || !strings.Contains(err.Error(), "tidak aman") {
			t.Fatalf("traversal after backslash norm must be rejected: got %v", err)
		}
	})
}

func TestMNIROYLiveGuardBeforeWipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell simulation")
	}
	qaDir := os.Getenv("CG_MNIROY_DIR")
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	if qaDir == "" || fw == "" || wavPath == "" {
		t.Skip("set CG_MNIROY_DIR, CG_FW, CG_WAV")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }
	m, err := make121(fw, filepath.Join(qaDir, "1.0.0"), UserConfig{WiFiSSID: "lab-mniroy"}, decode)
	if err != nil {
		t.Fatal(err)
	}
	prep := m.preparation()
	if len(prep) > MaxSSHExecBytes {
		t.Fatalf("MNIROY preparation exceeds MaxSSHExecBytes: %d > %d", len(prep), MaxSSHExecBytes)
	}
	preWipe := strings.Split(prep, "rm -rf /mnt/sys/root")[0]

	setupTree := func(t *testing.T, mutate func(root string)) string {
		t.Helper()
		root := t.TempDir()
		for _, d := range []string{"bin", "lib", "sbin", "etc", "etc/init.d", "etc/xiaozhi", "usr", "usr/bin", "usr/local/bin", "root", "opt", "var", "dev", "proc", "sys", "tmp", "run", "system", "system/workdir"} {
			if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range []string{"lib/ld-2.23.so", "lib/libc-2.23.so", "system/workdir/lib/alsa/alsa.conf"} {
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, p), []byte("ok"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		binDir := filepath.Join(root, ".bin")
		_ = os.MkdirAll(binDir, 0o755)
		_ = os.WriteFile(filepath.Join(binDir, "sha256sum"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
		_ = os.WriteFile(filepath.Join(binDir, "df"), []byte("#!/bin/sh\necho 'vol 200000 50000 150000 25% .'\n"), 0o755)
		_ = os.WriteFile(filepath.Join(root, "usr/bin/xiaozhi-clova"), []byte("cli"), 0o755)
		_ = os.WriteFile(filepath.Join(root, "etc/init.d/S99xiaozhi"), []byte("sup"), 0o755)
		_ = os.WriteFile(filepath.Join(root, "etc/sentinel"), []byte("keep"), 0o600)
		if mutate != nil {
			mutate(root)
		}
		return root
	}

	runGuard := func(t *testing.T, root string, failSha bool) error {
		t.Helper()
		_, body, ok := strings.Cut(preWipe, "cd /mnt/sys\n")
		if !ok || strings.Contains(body, "rm -rf") {
			t.Fatal("unsafe test boundary")
		}
		script := "set -e\n" + body
		if failSha {
			_ = os.WriteFile(filepath.Join(root, ".bin/sha256sum"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
		}
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(root, ".bin")+":"+os.Getenv("PATH"))
		return cmd.Run()
	}

	if err := runGuard(t, setupTree(t, nil), false); err != nil {
		t.Fatalf("valid MNIROY live guard rejected: %v", err)
	}
	for name, mut := range map[string]func(string){
		"symlink_usr_bin": func(r string) {
			_ = os.RemoveAll(filepath.Join(r, "usr/bin"))
			_ = os.Symlink("/tmp", filepath.Join(r, "usr/bin"))
		},
		"symlink_etc_initd": func(r string) {
			_ = os.RemoveAll(filepath.Join(r, "etc/init.d"))
			_ = os.Symlink("/tmp", filepath.Join(r, "etc/init.d"))
		},
		"genius_release_present": func(r string) {
			_ = os.WriteFile(filepath.Join(r, "etc/clova-release"), []byte("x"), 0o600)
		},
		"genius_client_present": func(r string) {
			_ = os.WriteFile(filepath.Join(r, "usr/local/bin/clova-xiaozhi-v2"), []byte("x"), 0o600)
		},
		"etc_xiaozhi_is_symlink": func(r string) {
			_ = os.RemoveAll(filepath.Join(r, "etc/xiaozhi"))
			_ = os.Symlink("/tmp", filepath.Join(r, "etc/xiaozhi"))
		},
	} {
		t.Run("neg_"+name, func(t *testing.T) {
			if err := runGuard(t, setupTree(t, mut), false); err == nil {
				t.Fatalf("expected live guard failure for %s", name)
			}
		})
	}
	t.Run("neg_sha_mismatch", func(t *testing.T) {
		if err := runGuard(t, setupTree(t, nil), true); err == nil {
			t.Fatal("expected live guard failure on SHA mismatch")
		}
	})
}

package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// packImageAsBackupTar serializes an assembled image121 into a synthetic
// mtd1-system-backup.tar.gz matching what BackupFullNANDComplete captures on
// a booted merged-usr Clova Genius unit, plus optional extra runtime entries
// (such as stale .update121 or user leftovers) to verify clean reinstall.
func packImageAsBackupTar(t *testing.T, m *image121, extraFiles map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	dirs := map[string]bool{
		"etc": true, "usr": true, "opt": true, "var": true, "root": true,
		"dev": true, "proc": true, "sys": true, "tmp": true, "run": true,
		"bkupgrade": true, "etc/init.d": true, "etc/xiaozhi": true,
		"usr/bin": true, "usr/lib": true, "usr/sbin": true,
		"usr/local": true, "usr/local/bin": true,
	}
	files := make(map[string][]byte, len(m.files)+len(extraFiles))
	modes := make(map[string]int64, len(m.files)+len(extraFiles))
	for k, v := range m.files {
		files[k] = v
		if mode := m.modes[k]; mode != 0 {
			modes[k] = mode
		} else {
			modes[k] = 0o644
		}
		for _, p := range parentDirs(k) {
			dirs[p] = true
		}
	}
	for k, v := range extraFiles {
		files[k] = v
		modes[k] = 0o600
		for _, p := range parentDirs(k) {
			dirs[p] = true
		}
	}
	links := make(map[string]string, len(m.links)+3)
	for k, v := range m.links {
		links[k] = v
		for _, p := range parentDirs(k) {
			dirs[p] = true
		}
	}
	links["bin"] = "usr/bin"
	links["lib"] = "usr/lib"
	links["sbin"] = "usr/sbin"

	dirList := make([]string, 0, len(dirs))
	for d := range dirs {
		if d == "" || d == "." {
			continue
		}
		if _, isLink := links[d]; isLink {
			continue
		}
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	for _, d := range dirList {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + d + "/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
	}

	linkList := make([]string, 0, len(links))
	for l := range links {
		linkList = append(linkList, l)
	}
	sort.Strings(linkList)
	for _, l := range linkList {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + l, Typeflag: tar.TypeSymlink, Linkname: links[l], Mode: 0o777}); err != nil {
			t.Fatal(err)
		}
	}

	fileList := make([]string, 0, len(files))
	for f := range files {
		fileList = append(fileList, f)
	}
	sort.Strings(fileList)
	for _, f := range fileList {
		b := files[f]
		if err := tw.WriteHeader(&tar.Header{Name: "./" + f, Typeflag: tar.TypeReg, Mode: modes[f], Size: int64(len(b))}); err != nil {
			t.Fatal(err)
		}
		if len(b) > 0 {
			if _, err := tw.Write(b); err != nil {
				t.Fatal(err)
			}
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

func stageArchiveDir(t *testing.T, srcPath string) string {
	t.Helper()
	dir := t.TempDir()
	dst := filepath.Join(dir, system121)
	if err := os.Symlink(srcPath, dst); err != nil {
		b, rerr := os.ReadFile(srcPath)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(dst, b, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	return dir
}

func TestRC72FreshInstallCrossBase(t *testing.T) {
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	if fw == "" || wavPath == "" || runtime.GOOS == "windows" {
		t.Skip("set CG_FW, CG_WAV and CG_* archive env vars")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	type baseCase struct {
		name      string
		env       string
		wantStock bool
		wantKind  string // "stock", "mniroy", "genius"
	}
	cases := []baseCase{
		{"factory_1.2040.70", "CG_STOCK_40", true, "stock"},
		{"factory_1.2019.62", "CG_STOCK_19", true, "stock"},
		{"factory_split_2.23", "CG_SPLIT_TAR", true, "stock"},
		{"mniroy_1.0.0", "CG_MNIROY_100", false, "mniroy"},
		{"mniroy_2.0.2", "CG_MNIROY_202", false, "mniroy"},
		{"genius_v1.0_split", "CG_GENIUS_10", false, "genius"},
		{"genius_v1.2_split", "CG_GENIUS_12", false, "genius"},
		{"genius_v1.2.1_tier1_split", "CG_GENIUS_121", false, "genius"},
	}

	var mergedGeniusSrc *image121
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			p := os.Getenv(tc.env)
			if p == "" {
				t.Skipf("env %s not set", tc.env)
			}
			dir := stageArchiveDir(t, p)
			gotStock := isVerifiedStockArchive(filepath.Join(dir, system121))
			if gotStock != tc.wantStock {
				t.Fatalf("isVerifiedStockArchive=%v want %v", gotStock, tc.wantStock)
			}
			m, err := make121(fw, dir, UserConfig{WiFiSSID: "lab-rc72"}, decode)
			if err != nil {
				t.Fatalf("make121 failed: %v", err)
			}
			if m.meta != nil {
				if err := verifyAssembledImageABI(m, m.meta); err != nil {
					t.Fatalf("verifyAssembledImageABI failed: %v", err)
				}
			}
			switch tc.wantKind {
			case "mniroy":
				if m.meta == nil || !m.meta.isMNIROY || m.meta.isGenius {
					t.Fatalf("expected MNIROY meta, got %+v", m.meta)
				}
			case "genius":
				if m.meta == nil || !m.meta.isGenius || m.meta.isMNIROY || !strings.HasPrefix(m.rev, "Clova Genius / ") {
					t.Fatalf("expected Genius meta/rev, got rev=%q meta=%+v", m.rev, m.meta)
				}
			case "stock":
				if m.meta != nil && (m.meta.isMNIROY || m.meta.isGenius) {
					t.Fatalf("stock misclassified: %+v", m.meta)
				}
			}
			prep := m.preparation()
			if len(prep) > MaxSSHExecBytes {
				t.Fatalf("preparation exceeds MaxSSHExecBytes: %d > %d", len(prep), MaxSSHExecBytes)
			}
			preWipe := strings.Split(prep, "rm -rf")[0]
			if tc.wantKind == "genius" {
				for _, want := range []string{
					"test -f etc/clova-release; test ! -L etc/clova-release",
					"test -f usr/local/bin/clova-xiaozhi-v2; test ! -L usr/local/bin/clova-xiaozhi-v2",
					"sha256sum -c -",
				} {
					if !strings.Contains(preWipe, want) {
						t.Fatalf("Genius pre-wipe guard missing %q", want)
					}
				}
			}
			if _, exists := m.files["usr/bin/xiaozhi-clova"]; exists {
				t.Fatal("MNIROY binary leaked into output image")
			}
			for n := range m.files {
				if strings.HasPrefix(n, ".update121") || strings.Contains(n, "\\") {
					t.Fatalf("unexpected leftover in output image: %s", n)
				}
			}
			if tc.name == "factory_1.2040.70" {
				mergedGeniusSrc = m
			}
			t.Logf("%s -> rev=%q files=%d prep=%dB", tc.name, m.rev, len(m.files), len(prep))
		})
	}

	t.Run("genius_v1.2.1_fresh_merged", func(t *testing.T) {
		if mergedGeniusSrc == nil {
			t.Skip("factory_1.2040.70 not run")
		}
		raw := packImageAsBackupTar(t, mergedGeniusSrc, map[string][]byte{
			".update121/stale":         []byte("stale"),
			"etc/xiaozhi/old_secret":   []byte("secret"),
			"var/lib/bluetooth/old_bt": []byte("bt"),
		})
		dir := t.TempDir()
		tarPath := filepath.Join(dir, system121)
		if err := os.WriteFile(tarPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if isVerifiedStockArchive(tarPath) {
			t.Fatal("merged-usr Clova Genius misclassified as reusable stock")
		}
		decodeCalled := false
		m, err := make121(fw, dir, UserConfig{WiFiSSID: "lab-rc72"}, func(b []byte) ([]byte, error) {
			decodeCalled = true
			return wav121(wav)
		})
		if err != nil {
			t.Fatalf("reinstall from merged-usr Genius failed: %v", err)
		}
		if decodeCalled {
			t.Fatal("expected verified embedded boot PCM reuse on merged-usr Genius reinstall")
		}
		if m.meta == nil || !m.meta.isGenius || m.meta.splitRoot {
			t.Fatalf("unexpected meta for merged-usr Genius: %+v", m.meta)
		}
		if err := verifyAssembledImageABI(m, m.meta); err != nil {
			t.Fatalf("ABI check failed: %v", err)
		}
		for _, forbidden := range []string{".update121/stale", "etc/xiaozhi/old_secret", "var/lib/bluetooth/old_bt"} {
			if _, ok := m.files[forbidden]; ok {
				t.Fatalf("inherited leftover %s leaked into clean reinstall", forbidden)
			}
		}
		prep := m.preparation()
		if len(prep) > MaxSSHExecBytes || !strings.Contains(prep, "/mnt/sys/.update121") {
			t.Fatalf("preparation invalid (len=%d)", len(prep))
		}
	})
}

func TestRC72FreshInstallRepeatedCycles(t *testing.T) {
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	if fw == "" || wavPath == "" || runtime.GOOS == "windows" {
		t.Skip("set CG_FW, CG_WAV and CG_* archive env vars")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	seeds := []struct {
		name string
		env  string
	}{
		{"from_factory_1.2040.70", "CG_STOCK_40"},
		{"from_mniroy_2.0.2", "CG_MNIROY_202"},
		{"from_genius_v1.2", "CG_GENIUS_12"},
	}
	for _, seed := range seeds {
		seed := seed
		t.Run(seed.name, func(t *testing.T) {
			src := os.Getenv(seed.env)
			if src == "" {
				t.Skipf("env %s not set", seed.env)
			}
			// Cycle 1: install from seed archive
			c1, err := make121(fw, stageArchiveDir(t, src), UserConfig{WiFiSSID: "lab-rc72"}, decode)
			if err != nil {
				t.Fatalf("cycle 1 failed: %v", err)
			}
			// Cycle 2: pack Cycle 1 output with runtime leftovers and reinstall
			dir2 := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir2, system121), packImageAsBackupTar(t, c1, map[string][]byte{
				"etc/xiaozhi/cycle1.secret": []byte("c1"),
				".update121/leftover":       []byte("x"),
			}), 0o600); err != nil {
				t.Fatal(err)
			}
			c2, err := make121(fw, dir2, UserConfig{WiFiSSID: "lab-rc72"}, decode)
			if err != nil {
				t.Fatalf("cycle 2 reinstall failed: %v", err)
			}
			if c2.meta == nil || !c2.meta.isGenius || c2.meta.splitRoot {
				t.Fatalf("cycle 2 meta unexpected: %+v", c2.meta)
			}
			if err := verifyAssembledImageABI(c2, c2.meta); err != nil {
				t.Fatalf("cycle 2 ABI failed: %v", err)
			}
			// Cycle 3: pack Cycle 2 output and reinstall again
			dir3 := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir3, system121), packImageAsBackupTar(t, c2, map[string][]byte{
				"etc/xiaozhi/cycle2.secret": []byte("c2"),
			}), 0o600); err != nil {
				t.Fatal(err)
			}
			c3, err := make121(fw, dir3, UserConfig{WiFiSSID: "lab-rc72"}, decode)
			if err != nil {
				t.Fatalf("cycle 3 reinstall failed: %v", err)
			}
			if err := verifyAssembledImageABI(c3, c3.meta); err != nil {
				t.Fatalf("cycle 3 ABI failed: %v", err)
			}
			for _, key := range []string{
				"usr/local/bin/clova-xiaozhi-v2",
				"etc/clova-release",
				"etc/init.d/S99xiaozhi",
				"usr/lib/libasound.so.2.0.0",
				"opt/mww/bin/kws_stdin",
			} {
				if digest121(c2.files[key]) != digest121(c3.files[key]) {
					t.Fatalf("cycle 2 vs 3 hash drift on %s", key)
				}
				if c2.modes[key] != c3.modes[key] {
					t.Fatalf("cycle 2 vs 3 mode drift on %s: %o vs %o", key, c2.modes[key], c3.modes[key])
				}
			}
			for _, leak := range []string{"etc/xiaozhi/cycle1.secret", "etc/xiaozhi/cycle2.secret", ".update121/leftover"} {
				if _, ok := c3.files[leak]; ok {
					t.Fatalf("leftover %s leaked into cycle 3", leak)
				}
			}
			if len(c3.preparation()) > MaxSSHExecBytes {
				t.Fatalf("cycle 3 preparation too large: %d", len(c3.preparation()))
			}
		})
	}
}

func TestRC72FreshInstallGeniusNegativeGuards(t *testing.T) {
	fw := os.Getenv("CG_FW")
	wavPath := os.Getenv("CG_WAV")
	srcTar := os.Getenv("CG_GENIUS_12")
	if fw == "" || wavPath == "" || srcTar == "" || runtime.GOOS == "windows" {
		t.Skip("set CG_FW, CG_WAV, CG_GENIUS_12")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	mutateGenius := func(t *testing.T, edit func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte), extra []tar.Header, extraBody map[string][]byte) error {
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
			keep, mh, nb := true, &nh, body
			if edit != nil {
				keep, mh, nb = edit(clean, &nh, body)
			}
			if !keep {
				continue
			}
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
		_, merr := make121(fw, dir, UserConfig{WiFiSSID: "lab-rc72"}, decode)
		return merr
	}

	t.Run("only_release_no_client", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "usr/local/bin/clova-xiaozhi-v2" {
				return false, h, body
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection when clova-xiaozhi-v2 is missing")
		}
	})

	t.Run("non_elf_client", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "usr/local/bin/clova-xiaozhi-v2" {
				return true, h, []byte("not-an-elf")
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection for non-ELF clova-xiaozhi-v2")
		}
	})

	t.Run("bad_release_metadata", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "etc/clova-release" {
				return true, h, []byte("garbage-no-version\n")
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection for invalid etc/clova-release")
		}
	})

	t.Run("supervisor_not_sh", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "etc/init.d/S99xiaozhi" {
				return true, h, []byte("echo no-shebang\n")
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection when S99xiaozhi lacks #!/bin/sh")
		}
	})

	for _, symParent := range []string{"etc", "usr/local/bin", "etc/init.d"} {
		symParent := symParent
		t.Run("parent_symlink_"+strings.ReplaceAll(symParent, "/", "_"), func(t *testing.T) {
			err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
				if clean == symParent {
					h.Typeflag = tar.TypeSymlink
					h.Linkname = "/tmp/other"
					return true, h, nil
				}
				return true, h, body
			}, nil, nil)
			if err == nil {
				t.Fatalf("expected rejection when parent %s is symlink", symParent)
			}
		})
	}

	t.Run("etc_xiaozhi_is_symlink", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "etc/xiaozhi" {
				h.Typeflag = tar.TypeSymlink
				h.Linkname = "/tmp/x"
				return true, h, nil
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection when etc/xiaozhi is symlink")
		}
	})

	t.Run("mixed_genius_and_mniroy_supervisor_rejected", func(t *testing.T) {
		err := mutateGenius(t, func(clean string, h *tar.Header, body []byte) (bool, *tar.Header, []byte) {
			if clean == "etc/init.d/S99xiaozhi" {
				return true, h, []byte("#!/bin/sh\n/usr/bin/xiaozhi-clova &\n")
			}
			return true, h, body
		}, nil, nil)
		if err == nil {
			t.Fatal("expected rejection when Genius markers are mixed with MNIROY supervisor")
		}
	})

	t.Run("live_guard_before_wipe", func(t *testing.T) {
		m, err := make121(fw, stageArchiveDir(t, srcTar), UserConfig{WiFiSSID: "lab-rc72"}, decode)
		if err != nil {
			t.Fatal(err)
		}
		preWipe := strings.Split(m.preparation(), "rm -rf /mnt/sys/root")[0]
		_, body, ok := strings.Cut(preWipe, "cd /mnt/sys\n")
		if !ok || strings.Contains(body, "rm -rf") {
			t.Fatal("unsafe live guard boundary")
		}
		setupTree := func(t *testing.T, mutate func(string), failSha bool) error {
			t.Helper()
			root := t.TempDir()
			for _, d := range []string{"bin", "lib", "sbin", "etc", "etc/init.d", "etc/xiaozhi", "usr", "usr/bin", "usr/local", "usr/local/bin", "root", "opt", "var", "dev", "proc", "sys", "tmp", "run", "system", "system/workdir"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, p := range []string{m.meta.ldSource, m.meta.libcSource, m.meta.alsaConfSource, "etc/clova-release", "usr/local/bin/clova-xiaozhi-v2", "etc/init.d/S99xiaozhi"} {
				if err := os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, p), []byte("ok"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			binDir := filepath.Join(root, ".bin")
			_ = os.MkdirAll(binDir, 0o755)
			shaExit := "0"
			if failSha {
				shaExit = "1"
			}
			_ = os.WriteFile(filepath.Join(binDir, "sha256sum"), []byte("#!/bin/sh\nexit "+shaExit+"\n"), 0o755)
			_ = os.WriteFile(filepath.Join(binDir, "df"), []byte("#!/bin/sh\necho 'vol 200000 50000 150000 25% .'\n"), 0o755)
			if mutate != nil {
				mutate(root)
			}
			cmd := exec.Command("sh", "-c", "set -e\n"+body)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
			return cmd.Run()
		}
		if err := setupTree(t, nil, false); err != nil {
			t.Fatalf("valid Genius live guard failed: %v", err)
		}
		if err := setupTree(t, nil, true); err == nil {
			t.Fatal("expected live guard failure on SHA mismatch")
		}
		if err := setupTree(t, func(r string) {
			_ = os.RemoveAll(filepath.Join(r, "usr/local/bin"))
			_ = os.Symlink("/tmp", filepath.Join(r, "usr/local/bin"))
		}, false); err == nil {
			t.Fatal("expected live guard failure on symlinked usr/local/bin")
		}
	})

	t.Run("ecc_fail_still_blocks", func(t *testing.T) {
		a := nandAudit{goodHeaders: 894, eccBlocks: 1, failedDelta: 4, errorLocations: []string{"block=414 offset=0x033c0000 r=2048 errno=0 failed_delta=4"}}
		if a.eccError() == nil {
			t.Fatal("ECC protection must still block writes on new ECC-FAIL")
		}
	})
}

func makeMinimalELFHeader(class64 bool, machine uint16) []byte {
	if class64 {
		b := make([]byte, 64)
		copy(b[0:4], []byte{0x7f, 'E', 'L', 'F'})
		b[4] = 2 // ELFCLASS64
		b[5] = 1 // ELFDATA2LSB
		b[6] = 1 // EV_CURRENT
		b[16] = 2 // ET_EXEC
		b[18] = byte(machine & 0xff)
		b[19] = byte(machine >> 8)
		b[20] = 1 // EV_CURRENT
		return b
	}
	b := make([]byte, 52)
	copy(b[0:4], []byte{0x7f, 'E', 'L', 'F'})
	b[4] = 1 // ELFCLASS32
	b[5] = 1 // ELFDATA2LSB
	b[6] = 1 // EV_CURRENT
	b[16] = 2 // ET_EXEC
	b[18] = byte(machine & 0xff)
	b[19] = byte(machine >> 8)
	b[20] = 1 // EV_CURRENT
	return b
}

func makeSyntheticELF64WithLoad(machine uint16, withClovaMarkers bool) []byte {
	size := 262144
	b := make([]byte, size)
	copy(b[0:4], []byte{0x7f, 'E', 'L', 'F'})
	b[4] = 2 // ELFCLASS64
	b[5] = 1 // ELFDATA2LSB
	b[6] = 1 // EV_CURRENT
	// e_type = ET_EXEC (2), e_machine = machine, e_version = 1
	b[16] = 2
	b[18] = byte(machine & 0xff)
	b[19] = byte(machine >> 8)
	b[20] = 1
	// e_phoff = 64, e_ehsize = 64, e_phentsize = 56, e_phnum = 1
	b[32] = 64
	b[52] = 64
	b[54] = 56
	b[56] = 1
	// Elf64_Phdr at offset 64: p_type = PT_LOAD (1), p_flags = PF_R|PF_X (5), p_offset = 0, p_filesz = 4096, p_memsz = 4096
	b[64] = 1
	b[68] = 5
	b[64+32] = 0x00
	b[64+33] = 0x10 // 4096
	b[64+40] = 0x00
	b[64+41] = 0x10 // 4096
	if withClovaMarkers {
		copy(b[4096:], []byte("Go build\x00clova-xiaozhi\x00/etc/xiaozhi/config.json\x00/etc/xiaozhi/client-id\x00"))
	} else {
		copy(b[4096:], []byte("BusyBox v1.37.0 foreign-firmware-binary\x00"))
	}
	return b
}

func TestPublicHybridGeniusFreshReinstallGuard(t *testing.T) {
	arm64Client := makeSyntheticELF64WithLoad(183, true) // EM_AARCH64 with PT_LOAD + Clova markers
	arm32Client := makeMinimalELFHeader(false, 40) // EM_ARM
	publicRel := []byte("CLOVA_EDITION=\"Clova Genius v1.5.1 Public Edition\"\nCLOVA_VERSION=\"1.5.1-public\"\nCLOVA_STAGE=\"hybrid\"\n")
	legacyRel := []byte("CLOVA_VERSION=\"1.2.1\"\n")
	badRel := []byte("CLOVA_STAGE=\"hybrid\"\n") // missing CLOVA_VERSION

	if !isValidGeniusHybridClient(publicRel, arm64Client) {
		t.Fatal("expected valid Public/Hybrid Genius release + AArch64 ELF64 to pass isValidGeniusHybridClient")
	}
	if isValidGeniusHybridClient(legacyRel, arm64Client) {
		t.Fatal("legacy Genius without CLOVA_STAGE=hybrid must be rejected")
	}
	if isValidGeniusHybridClient(badRel, arm64Client) {
		t.Fatal("release without CLOVA_VERSION must be rejected")
	}
	if isValidGeniusHybridClient(publicRel, arm32Client) {
		t.Fatal("ARM32 client must not satisfy Hybrid AArch64 Genius identity guard")
	}
	if isValidGeniusHybridClient(publicRel, []byte("not-an-elf")) {
		t.Fatal("non-ELF client must be rejected")
	}

	buildTar := func(includeXiaozhiDir bool, files map[string][]byte) []byte {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, link := range [][2]string{{"bin", "usr/bin"}, {"lib", "usr/lib"}, {"sbin", "usr/sbin"}} {
			_ = tw.WriteHeader(&tar.Header{Name: "./" + link[0], Typeflag: tar.TypeSymlink, Linkname: link[1], Mode: 0o777})
		}
		dirs := []string{"etc", "etc/init.d", "usr", "usr/bin", "usr/lib", "usr/local", "usr/local/bin", "usr/sbin"}
		if includeXiaozhiDir {
			dirs = append(dirs, "etc/xiaozhi")
		}
		sort.Strings(dirs)
		for _, dir := range dirs {
			_ = tw.WriteHeader(&tar.Header{Name: "./" + dir + "/", Typeflag: tar.TypeDir, Mode: 0o755})
		}
		keys := make([]string, 0, len(files))
		for k := range files {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := files[k]
			_ = tw.WriteHeader(&tar.Header{Name: "./" + k, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(v))})
			_, _ = tw.Write(v)
		}
		_ = tw.Close()
		_ = gz.Close()
		return buf.Bytes()
	}

	base, err := profile()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Public/Hybrid Genius without b_bootUp.mp3:
	//    - With allowHybridGeniusNoBootAudio=false (legacy delta package): MUST fail with fragmen audio klien Genius.
	//    - With allowHybridGeniusNoBootAudio=true (Stage 7 package): passes boot-audio check (proceeds to glibc/component checks).
	pubTar := buildTar(true, map[string][]byte{
		"etc/clova-release":              publicRel,
		"usr/local/bin/clova-xiaozhi-v2": arm64Client,
		"etc/init.d/S99xiaozhi":          []byte("#!/bin/sh\n/usr/local/bin/clova-xiaozhi-v2\n"),
	})
	if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(pubTar), base, false); err == nil || !strings.Contains(err.Error(), "fragmen audio klien Genius tidak valid") {
		t.Fatalf("legacy package must still reject missing boot audio on Genius, got: %v", err)
	}
	if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(pubTar), base, true); err == nil || strings.Contains(err.Error(), "fragmen audio klien Genius") || strings.Contains(err.Error(), "audio boot tidak ditemukan") {
		t.Fatalf("Stage 7 package should clear boot-audio gate for valid Hybrid/Public Genius and proceed to glibc checks, got: %v", err)
	}

	// 2. Non-hybrid legacy Genius without b_bootUp.mp3 and without valid embedded PCM: MUST STILL FAIL BUKTI-GENIUS even on Stage 7.
	legacyTar := buildTar(true, map[string][]byte{
		"etc/clova-release":              legacyRel,
		"usr/local/bin/clova-xiaozhi-v2": arm64Client,
		"etc/init.d/S99xiaozhi":          []byte("#!/bin/sh\n/usr/local/bin/clova-xiaozhi-v2\n"),
	})
	if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(legacyTar), base, true); err == nil || !strings.Contains(err.Error(), "fragmen audio klien Genius tidak valid") {
		t.Fatalf("non-hybrid Genius without valid audio fragment must still fail BUKTI-GENIUS, got: %v", err)
	}

	// 3. Stock archive without b_bootUp.mp3: MUST STILL FAIL even on Stage 7.
	stockNoBootTar := buildTar(false, map[string][]byte{
		"etc/fstab": []byte("proc /proc proc defaults 0 0\n"),
	})
	if _, _, _, _, err := loadUniversalFactory(bytes.NewReader(stockNoBootTar), base, true); err == nil || !strings.Contains(err.Error(), "audio boot tidak ditemukan") {
		t.Fatalf("stock archive without b_bootUp.mp3 must still be rejected, got: %v", err)
	}
}

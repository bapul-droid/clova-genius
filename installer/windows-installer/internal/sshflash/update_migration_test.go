package sshflash

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointStrictValidation(t *testing.T) {
	elfClient := minimalARM64ELF()
	makeRaw := func(headers []tar.Header, bodies map[string][]byte) string {
		dir := t.TempDir()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, h := range headers {
			body := bodies[h.Name]
			if h.Typeflag == tar.TypeReg {
				h.Size = int64(len(body))
			} else {
				h.Size = 0
			}
			if h.Mode == 0 {
				h.Mode = 0o755
			}
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if h.Size > 0 {
				if _, err := tw.Write(body); err != nil {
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
		if err := os.WriteFile(filepath.Join(dir, system121), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	baseH := []tar.Header{
		{Name: "./etc/clova-release", Typeflag: tar.TypeReg},
		{Name: "./etc/init.d/S99xiaozhi", Typeflag: tar.TypeReg},
		{Name: "./usr/local/bin/clova-xiaozhi-v2", Typeflag: tar.TypeReg},
	}
	baseB := map[string][]byte{
		"./etc/clova-release":            []byte("CLOVA_VERSION=1.2.1\n"),
		"./etc/init.d/S99xiaozhi":        []byte("#!/bin/sh\n"),
		"./usr/local/bin/clova-xiaozhi-v2": elfClient,
	}

	// Valid RC6-style checkpoint with optional regular legacyTone.
	hTone := append(append([]tar.Header{}, baseH...), tar.Header{Name: "./" + legacyTone, Typeflag: tar.TypeReg})
	bTone := map[string][]byte{
		"./etc/clova-release":              baseB["./etc/clova-release"],
		"./etc/init.d/S99xiaozhi":          baseB["./etc/init.d/S99xiaozhi"],
		"./usr/local/bin/clova-xiaozhi-v2": elfClient,
		"./" + legacyTone:                  []byte("mp3-data"),
	}
	info, err := checkpointDetails121(makeRaw(hTone, bTone))
	if err != nil {
		t.Fatalf("valid checkpoint with legacyTone rejected: %v", err)
	}
	if !bytes.Equal(info.client, elfClient) || string(info.legacyTone) != "mp3-data" {
		t.Fatal("checkpointDetails121 returned unexpected bytes")
	}

	// Negative cases: traversal, duplicate client, symlinked legacyTone, symlinked client, symlinked S99xiaozhi, symlinked tar itself.
	for name, tc := range map[string]struct {
		h []tar.Header
		b map[string][]byte
	}{
		"traversal": {append(append([]tar.Header{}, baseH...), tar.Header{Name: "../escape", Typeflag: tar.TypeReg}), baseB},
		"dup_client": {append(append([]tar.Header{}, baseH...), tar.Header{Name: "usr/local/bin/clova-xiaozhi-v2", Typeflag: tar.TypeReg}), baseB},
		"symlink_tone": {append(append([]tar.Header{}, baseH...), tar.Header{Name: "./" + legacyTone, Typeflag: tar.TypeSymlink, Linkname: "/x"}), baseB},
		"symlink_client": {[]tar.Header{baseH[0], baseH[1], {Name: "./usr/local/bin/clova-xiaozhi-v2", Typeflag: tar.TypeSymlink, Linkname: "/x"}}, baseB},
		"symlink_init": {[]tar.Header{baseH[0], {Name: "./etc/init.d/S99xiaozhi", Typeflag: tar.TypeSymlink, Linkname: "/x"}, baseH[2]}, baseB},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := checkpointDetails121(makeRaw(tc.h, tc.b)); err == nil {
				t.Fatalf("%s unexpectedly accepted", name)
			}
		})
	}
	t.Run("symlink_archive", func(t *testing.T) {
		realDir := makeRaw(baseH, baseB)
		linkDir := t.TempDir()
		if err := os.Symlink(filepath.Join(realDir, system121), filepath.Join(linkDir, system121)); err != nil {
			t.Fatal(err)
		}
		if _, err := checkpointDetails121(linkDir); err == nil {
			t.Fatal("symlinked checkpoint archive unexpectedly accepted")
		}
	})
}

func TestAssembleOffsetShiftAndGuards(t *testing.T) {
	fx := os.Getenv("CLOVA_FIXTURES")
	if fx == "" {
		t.Skip("set CLOVA_FIXTURES")
	}
	v11, err := os.ReadFile(filepath.Join(fx, "v11"))
	if err != nil {
		t.Fatal(err)
	}
	delta, err := os.ReadFile(filepath.Join(fx, "client-v1.2.1.delta"))
	if err != nil {
		t.Fatal(err)
	}

	// Offset shifted by +4096 bytes still finds exact audio fragment & matches targetSHA.
	shifted := append(make([]byte, 4096), v11...)
	got, err := assemble121(shifted, delta)
	if err != nil || digest121(got) != targetSHA {
		t.Fatalf("shifted offset v11 failed: sha=%q err=%v", digest121(got), err)
	}

	// Ambiguous duplicate audio fragment rejected.
	frag := v11[7404384 : 7404384+audioFragLen]
	dupFrag := append(append([]byte{}, frag...), frag...)
	if _, err := assemble121(dupFrag, delta); err == nil || !strings.Contains(err.Error(), "ambigu") {
		t.Fatalf("duplicate audio fragment must be rejected: %v", err)
	}

	// Flipped byte inside audio fragment rejected.
	badFrag := append([]byte{}, v11...)
	badFrag[7404384+1000] ^= 0xff
	if _, err := assemble121(badFrag, delta); err == nil {
		t.Fatal("corrupted audio fragment accepted")
	}

	// Arbitrary client without fragment rejected.
	if _, err := assemble121(minimalARM64ELF(), delta); err == nil {
		t.Fatal("arbitrary ELF client accepted")
	}

	// Bound delta check (same length, wrong SHA) rejected.
	badDelta := append([]byte{}, delta...)
	badDelta[100] ^= 1
	if _, err := assemble121(v11, badDelta); err == nil {
		t.Fatal("corrupted delta accepted")
	}
}

func TestAssembleV10WithFresh121AndTone(t *testing.T) {
	fw := os.Getenv("CG_FW")
	tonePath := os.Getenv("CG_TONE")
	wavPath := os.Getenv("CG_WAV")
	if fw == "" || tonePath == "" || wavPath == "" {
		t.Skip("set CG_FW, CG_TONE, CG_WAV")
	}
	tone, err := os.ReadFile(tonePath)
	if err != nil {
		t.Fatal(err)
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := os.ReadFile(filepath.Join(fw, "client-v1.2.1.delta"))
	if os.IsNotExist(err) {
		t.Skip("public hybrid package omits legacy client-v1.2.1.delta")
	}
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]byte) ([]byte, error) { return wav121(wav) }

	b, sha, err := assembleV10(fw, tone, delta, decode)
	if err != nil {
		t.Fatalf("assembleV10 failed: %v", err)
	}
	if len(b) != clientTotalLen || sha != targetSHAv10 {
		t.Fatalf("unexpected v1.0 output: len=%d sha=%s (want %s)", len(b), sha, targetSHAv10)
	}

	// Negative: wrong tone digest rejected.
	badTone := append([]byte{}, tone...)
	badTone[0] ^= 1
	if _, _, err := assembleV10(fw, badTone, delta, decode); err == nil {
		t.Fatal("wrong tone accepted")
	}
	// Negative: missing fresh121.gz rejected.
	if _, _, err := assembleV10(t.TempDir(), tone, delta, decode); err == nil {
		t.Fatal("missing fresh121.gz accepted")
	}
	// Negative: tampered fresh121.gz rejected.
	badFW := t.TempDir()
	_ = os.WriteFile(filepath.Join(badFW, "fresh121.gz"), []byte("tampered"), 0o600)
	if _, _, err := assembleV10(badFW, tone, delta, decode); err == nil {
		t.Fatal("tampered fresh121.gz accepted")
	}
	// Negative: wrong PCM length rejected.
	if _, _, err := assembleV10(fw, tone, delta, func([]byte) ([]byte, error) { return make([]byte, 10), nil }); err == nil {
		t.Fatal("wrong PCM length accepted")
	}
	// Negative: PCM producing a 3rd unauthorized target SHA rejected.
	if _, _, err := assembleV10(fw, tone, delta, func([]byte) ([]byte, error) { return make([]byte, audioPCMLen), nil }); err == nil || !strings.Contains(err.Error(), "tidak termasuk target yang diizinkan") {
		t.Fatalf("unauthorized target SHA accepted: %v", err)
	}
}

func TestUpdateFirmwareOwnerAndAlreadyUpToDate(t *testing.T) {
	fx := os.Getenv("CLOVA_FIXTURES")
	if fx == "" {
		t.Skip("set CLOVA_FIXTURES")
	}
	v11, err := os.ReadFile(filepath.Join(fx, "v11"))
	if err != nil {
		t.Fatal(err)
	}
	deltaPath := filepath.Join(fx, "client-v1.2.1.delta")
	delta, err := os.ReadFile(deltaPath)
	if err != nil {
		t.Fatal(err)
	}
	targetClient, err := assemble121(v11, delta)
	if err != nil {
		t.Fatal(err)
	}

	// 1. cp.owner != c (nil owner and foreign client) MUST fail with 0 SSH calls.
	for _, owner := range []*Client{nil, {}} {
		sshCalls := 0
		c := &Client{runHook: func(string) (string, error) { sshCalls++; return "", nil }}
		cp := makeSyntheticTier4Checkpoint(t, owner, v11)
		if err := c.UpdateFirmware(deltaPath, cp, true, nil, nil); err == nil || !strings.Contains(err.Error(), "UPDATE-CHECKPOINT") {
			t.Fatalf("expected UPDATE-CHECKPOINT owner error, got %v", err)
		}
		if sshCalls != 0 {
			t.Fatalf("SSH called %d times despite owner mismatch", sshCalls)
		}
	}

	relBytes, err := os.ReadFile(filepath.Join(fx, "clova-release"))
	if err != nil {
		t.Fatal(err)
	}
	makeCustomCP := func(owner *Client, client, rel []byte, extra map[string][]byte) *BackupReceipt {
		dir := t.TempDir()
		entries := map[string][]byte{
			"etc/clova-release":              rel,
			"etc/init.d/S99xiaozhi":          []byte("#!/bin/sh\n"),
			"usr/local/bin/clova-xiaozhi-v2": client,
		}
		for k, v := range extra {
			entries[k] = v
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for name, body := range entries {
			h := &tar.Header{Name: "./" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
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
		if err := os.WriteFile(filepath.Join(dir, system121), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgTar := tar121(t, nil)
		if err := os.WriteFile(filepath.Join(dir, "user-config-checkpoint.tar.gz"), cfgTar, 0o600); err != nil {
			t.Fatal(err)
		}
		sums := digest121(buf.Bytes()) + "  " + system121 + "\n" + digest121(cfgTar) + "  user-config-checkpoint.tar.gz\n"
		if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(sums), 0o600); err != nil {
			t.Fatal(err)
		}
		return &BackupReceipt{owner: owner, Dir: dir, Verified: true, HasConfigCheckpoint: true}
	}

	// 2. Client already at targetSHA with clean checkpoint & matching clova-release -> ErrAlreadyUpToDate, 0 SSH calls.
	sshCalls := 0
	var logs []string
	var lastProg string
	c := &Client{
		runHook: func(string) (string, error) { sshCalls++; return "", nil },
		runStdinHook: func(string, []byte) ([]byte, []byte, int, error) {
			sshCalls++
			return nil, nil, 0, nil
		},
	}
	cpTarget := makeCustomCP(c, targetClient, relBytes, nil)
	err = c.UpdateFirmware(deltaPath, cpTarget, true, func(_ string, _ int, detail string) { lastProg = detail }, func(s string) { logs = append(logs, s) })
	if !errors.Is(err, ErrAlreadyUpToDate) {
		t.Fatalf("expected ErrAlreadyUpToDate, got %v", err)
	}
	if sshCalls != 0 {
		t.Fatalf("already-up-to-date client must trigger 0 SSH calls, got %d", sshCalls)
	}
	if !strings.Contains(lastProg, "tidak ada reboot") || !strings.Contains(strings.Join(logs, "\n"), "UPDATE-UPTODATE") {
		t.Fatalf("unexpected up-to-date messaging: prog=%q logs=%v", lastProg, logs)
	}

	// 2b. Negative: targetSHA with leftover .update121 in checkpoint -> UPDATE-STALE, 0 SSH calls, NOT ErrAlreadyUpToDate.
	sshCalls = 0
	cpStale := makeCustomCP(c, targetClient, relBytes, map[string][]byte{".update121/old": []byte("leftover")})
	err = c.UpdateFirmware(deltaPath, cpStale, true, nil, nil)
	if err == nil || errors.Is(err, ErrAlreadyUpToDate) || !strings.Contains(err.Error(), "UPDATE-STALE ") || sshCalls != 0 {
		t.Fatalf("expected UPDATE-STALE with 0 SSH calls for leftover .update121, got err=%v calls=%d", err, sshCalls)
	}

	// 2c. Negative: targetSHA with mismatched/incomplete etc/clova-release -> UPDATE-METADATA, 0 SSH calls, NOT ErrAlreadyUpToDate.
	sshCalls = 0
	cpBadMeta := makeCustomCP(c, targetClient, []byte("CLOVA_VERSION=1.1.0\n"), nil)
	err = c.UpdateFirmware(deltaPath, cpBadMeta, true, nil, nil)
	if err == nil || errors.Is(err, ErrAlreadyUpToDate) || !strings.Contains(err.Error(), "UPDATE-METADATA ") || sshCalls != 0 {
		t.Fatalf("expected UPDATE-METADATA with 0 SSH calls for bad release, got err=%v calls=%d", err, sshCalls)
	}

	// 3. Also test targetSHAv10 if CG_FW/CG_TONE/CG_WAV are available.
	fw, tonePath, wavPath := os.Getenv("CG_FW"), os.Getenv("CG_TONE"), os.Getenv("CG_WAV")
	if fw != "" && tonePath != "" && wavPath != "" {
		tone, _ := os.ReadFile(tonePath)
		wav, _ := os.ReadFile(wavPath)
		v10Target, sha, aerr := assembleV10(fw, tone, delta, func([]byte) ([]byte, error) { return wav121(wav) })
		if aerr != nil || sha != targetSHAv10 {
			t.Fatalf("v10Target build failed: sha=%s err=%v", sha, aerr)
		}
		sshCalls = 0
		cpV10Target := makeCustomCP(c, v10Target, relBytes, nil)
		err = c.UpdateFirmware(deltaPath, cpV10Target, true, nil, nil)
		if !errors.Is(err, ErrAlreadyUpToDate) || sshCalls != 0 {
			t.Fatalf("expected ErrAlreadyUpToDate and 0 SSH calls for targetSHAv10, got err=%v calls=%d", err, sshCalls)
		}
		sshCalls = 0
		cpV10Stale := makeCustomCP(c, v10Target, relBytes, map[string][]byte{".update121/client": []byte("partial")})
		err = c.UpdateFirmware(deltaPath, cpV10Stale, true, nil, nil)
		if err == nil || errors.Is(err, ErrAlreadyUpToDate) || !strings.Contains(err.Error(), "UPDATE-STALE ") || sshCalls != 0 {
			t.Fatalf("expected UPDATE-STALE with 0 SSH calls on targetSHAv10, got err=%v calls=%d", err, sshCalls)
		}
	}
}

func TestCheckpointBackslashVarBasenameAndParentSymlinks(t *testing.T) {
	elfClient := minimalARM64ELF()
	makeRaw := func(headers []tar.Header, bodies map[string][]byte) string {
		dir := t.TempDir()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, h := range headers {
			body := bodies[h.Name]
			if h.Typeflag == tar.TypeReg {
				h.Size = int64(len(body))
			} else if h.Size == 0 {
				h.Size = 0
			}
			if h.Mode == 0 {
				h.Mode = 0o755
			}
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeReg && h.Size > 0 && len(body) > 0 {
				if _, err := tw.Write(body); err != nil {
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
		if err := os.WriteFile(filepath.Join(dir, system121), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	baseHeaders := func() ([]tar.Header, map[string][]byte) {
		hs := []tar.Header{
			{Name: "./", Typeflag: tar.TypeDir},
			{Name: "./etc/", Typeflag: tar.TypeDir},
			{Name: "./etc/init.d/", Typeflag: tar.TypeDir},
			{Name: "./usr/", Typeflag: tar.TypeDir},
			{Name: "./usr/local/", Typeflag: tar.TypeDir},
			{Name: "./usr/local/bin/", Typeflag: tar.TypeDir},
			{Name: "./var/", Typeflag: tar.TypeDir},
			{Name: "./var/lib/", Typeflag: tar.TypeDir},
			{Name: "./etc/clova-release", Typeflag: tar.TypeReg},
			{Name: "./etc/init.d/S99xiaozhi", Typeflag: tar.TypeReg},
			{Name: "./usr/local/bin/clova-xiaozhi-v2", Typeflag: tar.TypeReg},
		}
		bs := map[string][]byte{
			"./etc/clova-release":              []byte("CLOVA_VERSION=1.0.0\n"),
			"./etc/init.d/S99xiaozhi":          []byte("#!/bin/sh\n"),
			"./usr/local/bin/clova-xiaozhi-v2": elfClient,
		}
		return hs, bs
	}

	// Positive cases: inert regular files under var/ with two literal backslashes in basename.
	for _, tc := range []struct {
		name  string
		extra []tar.Header
		body  map[string][]byte
	}{
		{
			name: "two_consecutive_backslashes_in_var_basename",
			extra: []tar.Header{
				{Name: "./var/lib/foo\\\\bar", Typeflag: tar.TypeReg},
			},
			body: map[string][]byte{"./var/lib/foo\\\\bar": []byte("DO_NOT_EXTRACT")},
		},
		{
			name: "two_separated_backslashes_in_var_basename",
			extra: []tar.Header{
				{Name: "./var/lib/sub/", Typeflag: tar.TypeDir},
				{Name: "./var/lib/sub/item\\x20one\\x20two", Typeflag: tar.TypeReg},
				{Name: "./var/lib/bluetooth/AA:BB:CC:DD:EE:FF/cache", Typeflag: tar.TypeReg},
			},
			body: map[string][]byte{
				"./var/lib/sub/item\\x20one\\x20two":           []byte("inert"),
				"./var/lib/bluetooth/AA:BB:CC:DD:EE:FF/cache": []byte("bt"),
			},
		},
	} {
		t.Run("ok_"+tc.name, func(t *testing.T) {
			hs, bs := baseHeaders()
			hs = append(hs, tc.extra...)
			for k, v := range tc.body {
				bs[k] = v
			}
			info, err := checkpointDetails121(makeRaw(hs, bs))
			if err != nil {
				t.Fatalf("expected valid inert var/ entry to pass, got %v", err)
			}
			if !bytes.Equal(info.client, elfClient) || info.legacyTone != nil {
				t.Fatal("unexpected checkpoint output or inert file leaked into legacyTone")
			}
		})
	}

	// Negative cases: ALL must be rejected.
	negCases := []struct {
		name  string
		extra []tar.Header
		body  map[string][]byte
		edit  func([]tar.Header) []tar.Header
	}{
		{name: "backslash_in_etc", extra: []tar.Header{{Name: "./etc/foo\\\\bar", Typeflag: tar.TypeReg}}},
		{name: "backslash_in_usr", extra: []tar.Header{{Name: "./usr/local/bin/foo\\bar", Typeflag: tar.TypeReg}}},
		{name: "backslash_in_system", extra: []tar.Header{{Name: "./system/foo\\bar", Typeflag: tar.TypeReg}}},
		{name: "backslash_at_root", extra: []tar.Header{{Name: "./foo\\\\bar", Typeflag: tar.TypeReg}}},
		{name: "backslash_in_var_dir_component", extra: []tar.Header{{Name: "./var/a\\b/file", Typeflag: tar.TypeReg}}},
		{name: "backslash_dir_entry", extra: []tar.Header{{Name: "./var/lib/a\\\\b", Typeflag: tar.TypeDir}}},
		{name: "backslash_symlink_entry", extra: []tar.Header{{Name: "./var/lib/a\\\\b", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}},
		{name: "backslash_hardlink_entry", extra: []tar.Header{{Name: "./var/lib/a\\\\b", Typeflag: tar.TypeLink, Linkname: "etc/clova-release"}}},
		{name: "backslash_leading_in_base", extra: []tar.Header{{Name: "./var/lib/\\a\\b", Typeflag: tar.TypeReg}}},
		{name: "backslash_trailing_in_base", extra: []tar.Header{{Name: "./var/lib/a\\b\\", Typeflag: tar.TypeReg}}},
		{name: "traversal_after_bs_norm", extra: []tar.Header{{Name: "./var/lib/..\\etc\\passwd", Typeflag: tar.TypeReg}}},
		{name: "traversal_inner_bs_norm", extra: []tar.Header{{Name: "./var/lib/a\\..\\b", Typeflag: tar.TypeReg}}},
		{name: "traversal_double_bs_norm", extra: []tar.Header{{Name: "./var/lib/a\\\\..\\b", Typeflag: tar.TypeReg}}},
		{name: "dot_segment_leading", extra: []tar.Header{{Name: "./var/lib/.\\a", Typeflag: tar.TypeReg}}},
		{name: "dot_segment_inner", extra: []tar.Header{{Name: "./var/lib/a\\.\\b", Typeflag: tar.TypeReg}}},
		{name: "dot_segment_trailing", extra: []tar.Header{{Name: "./var/lib/a\\.", Typeflag: tar.TypeReg}}},
		{name: "trailing_dot_alias", extra: []tar.Header{{Name: "./var/lib/a\\\\b.", Typeflag: tar.TypeReg}}},
		{name: "trailing_space_alias", extra: []tar.Header{{Name: "./var/lib/a\\\\b ", Typeflag: tar.TypeReg}}},
		{name: "drive_prefix_root", extra: []tar.Header{{Name: "C:\\var\\foo", Typeflag: tar.TypeReg}}},
		{name: "drive_prefix_under_var", extra: []tar.Header{{Name: "./var/C:\\foo", Typeflag: tar.TypeReg}}},
		{name: "drive_prefix_in_base", extra: []tar.Header{{Name: "./var/lib/a\\C:\\b", Typeflag: tar.TypeReg}}},
		{name: "colon_ads_in_bs_base", extra: []tar.Header{{Name: "./var/lib/a\\\\b:stream", Typeflag: tar.TypeReg}}},
		{name: "abs_leading_slash", extra: []tar.Header{{Name: "/var/lib/a\\\\b", Typeflag: tar.TypeReg}}},
		{name: "abs_leading_backslash", extra: []tar.Header{{Name: "\\var\\lib\\a", Typeflag: tar.TypeReg}}},
		{name: "dup_exact_bs", extra: []tar.Header{{Name: "./var/lib/a\\\\b", Typeflag: tar.TypeReg}, {Name: "./var/lib/a\\\\b", Typeflag: tar.TypeReg}}},
		{name: "alias_norm_slash_vs_bs", extra: []tar.Header{{Name: "./var/lib/a/b", Typeflag: tar.TypeReg}, {Name: "./var/lib/a\\b", Typeflag: tar.TypeReg}}},
		{name: "alias_norm_slash_vs_double_bs", extra: []tar.Header{{Name: "./var/lib/a/b", Typeflag: tar.TypeReg}, {Name: "./var/lib/a\\\\b", Typeflag: tar.TypeReg}}},
		{name: "alias_norm_single_vs_double_bs", extra: []tar.Header{{Name: "./var/lib/a\\b", Typeflag: tar.TypeReg}, {Name: "./var/lib/a\\\\b", Typeflag: tar.TypeReg}}},
		{name: "alias_casefold_vs_bs", extra: []tar.Header{{Name: "./var/lib/Foo/Bar", Typeflag: tar.TypeReg}, {Name: "./var/lib/foo\\bar", Typeflag: tar.TypeReg}}},
		{name: "parent_etc_symlink", edit: func(hs []tar.Header) []tar.Header {
			for i := range hs {
				if hs[i].Name == "./etc/" {
					hs[i].Typeflag = tar.TypeSymlink
					hs[i].Linkname = "/other"
				}
			}
			return hs
		}},
		{name: "parent_usr_local_bin_symlink", edit: func(hs []tar.Header) []tar.Header {
			for i := range hs {
				if hs[i].Name == "./usr/local/bin/" {
					hs[i].Typeflag = tar.TypeSymlink
					hs[i].Linkname = "/other"
				}
			}
			return hs
		}},
		{name: "parent_etc_initd_hardlink", edit: func(hs []tar.Header) []tar.Header {
			for i := range hs {
				if hs[i].Name == "./etc/init.d/" {
					hs[i].Typeflag = tar.TypeLink
					hs[i].Linkname = "other"
				}
			}
			return hs
		}},
		{name: "parent_var_symlink_with_bs_file", extra: []tar.Header{{Name: "./var/lib/a\\\\b", Typeflag: tar.TypeReg}}, edit: func(hs []tar.Header) []tar.Header {
			for i := range hs {
				if hs[i].Name == "./var/" {
					hs[i].Typeflag = tar.TypeSymlink
					hs[i].Linkname = "/other"
				}
			}
			return hs
		}},
		{name: "parent_legacy_tone_workdir_symlink", extra: []tar.Header{
			{Name: "./system/workdir", Typeflag: tar.TypeSymlink, Linkname: "/other"},
			{Name: "./" + legacyTone, Typeflag: tar.TypeReg},
		}, body: map[string][]byte{"./" + legacyTone: []byte("mp3")}},
	}

	for _, tc := range negCases {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			hs, bs := baseHeaders()
			if tc.edit != nil {
				hs = tc.edit(hs)
			}
			hs = append(hs, tc.extra...)
			for k, v := range tc.body {
				bs[k] = v
			}
			if _, err := checkpointDetails121(makeRaw(hs, bs)); err == nil {
				t.Fatalf("negative case %s unexpectedly accepted", tc.name)
			}
		})
	}

	// archive/tar Writer rejects encoding a TypeReg header with a trailing slash,
	// so validate that path directly against validateCheckpointEntryPath.
	t.Run("neg_backslash_trailing_slash", func(t *testing.T) {
		if _, _, _, _, err := validateCheckpointEntryPath("./var/lib/a\\\\b/", tar.TypeReg); err == nil {
			t.Fatal("negative case backslash_trailing_slash unexpectedly accepted")
		}
	})
}

func TestCheckpointCrossLayoutRuntimeDeps(t *testing.T) {
	elfClient := minimalARM64ELF()
	makeArchive := func(hs []tar.Header, bs map[string][]byte) string {
		dir := t.TempDir()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, h := range hs {
			body := bs[h.Name]
			if h.Typeflag == tar.TypeReg {
				h.Size = int64(len(body))
			} else {
				h.Size = 0
			}
			if h.Mode == 0 {
				h.Mode = 0o755
			}
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeReg && h.Size > 0 {
				if _, err := tw.Write(body); err != nil {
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
		if err := os.WriteFile(filepath.Join(dir, system121), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	buildFull := func(merged bool) ([]tar.Header, map[string][]byte) {
		var hs []tar.Header
		bs := map[string][]byte{}
		addReg := func(n string, body []byte) {
			hs = append(hs, tar.Header{Name: "./" + n, Typeflag: tar.TypeReg, Mode: 0o755})
			bs["./"+n] = body
		}
		addSym := func(n, link string) {
			hs = append(hs, tar.Header{Name: "./" + n, Typeflag: tar.TypeSymlink, Linkname: link})
		}
		for _, d := range []string{"etc", "etc/init.d", "usr", "usr/bin", "usr/lib", "usr/local", "usr/local/bin", "opt", "opt/xiaozhi", "opt/xiaozhi/bin", "opt/xiaozhi/lib", "opt/xiaozhi/share", "opt/xiaozhi/share/alsa", "opt/xiaozhi/sounds", "opt/mww", "opt/mww/bin", "opt/mww/lib", "opt/mww/model", "opt/bt", "opt/bt/bin"} {
			hs = append(hs, tar.Header{Name: "./" + d + "/", Typeflag: tar.TypeDir})
		}
		if merged {
			addSym("bin", "usr/bin")
			addSym("lib", "usr/lib")
			addReg("usr/bin/busybox", []byte("bb"))
			addSym("usr/bin/sh", "busybox")
			addReg("usr/lib/ld-musl-armhf.so.1", []byte("musl"))
		} else {
			hs = append(hs, tar.Header{Name: "./bin/", Typeflag: tar.TypeDir}, tar.Header{Name: "./lib/", Typeflag: tar.TypeDir})
			addReg("bin/busybox", []byte("bb"))
			addSym("bin/sh", "busybox")
			addReg("lib/ld-musl-armhf.so.1", []byte("musl"))
		}
		addReg("etc/inittab", []byte("::sysinit:/etc/init.d/rcS\n"))
		addReg("etc/clova-release", []byte("CLOVA_VERSION=1.0.0\n"))
		addReg("etc/init.d/S99xiaozhi", []byte("#!/bin/sh\n"))
		addReg("usr/local/bin/clova-xiaozhi-v2", elfClient)
		for _, p := range []string{
			"usr/bin/arecord", "usr/bin/aplay", "usr/bin/pcm2opus", "usr/bin/opus2pcm",
			"opt/xiaozhi/bin/aplay", "opt/xiaozhi/bin/pcm2opus", "opt/xiaozhi/bin/opus2pcm",
			"opt/xiaozhi/lib/libasound.so.2.0.0", "opt/xiaozhi/share/alsa/alsa.conf",
			"opt/xiaozhi/sounds/greet.raw", "opt/xiaozhi/sounds/goodbye.raw",
			"usr/bin/kws_stdin",
			"opt/mww/bin/kws_stdin", "opt/mww/lib/ld-linux-aarch64.so.1", "opt/mww/lib/libc.so.6",
			"opt/mww/lib/libdl.so.2", "opt/mww/lib/libgcc_s.so.1", "opt/mww/lib/libm.so.6",
			"opt/mww/lib/libpthread.so.0", "opt/mww/lib/librt.so.1", "opt/mww/lib/libstdc++.so.6",
			"opt/mww/lib/libtensorflowlite_c.so",
			"opt/mww/model/alexa.tflite", "opt/mww/model/alexa.json",
			"opt/bt/bin/clova-bt-ctl", "usr/local/bin/clova-led",
		} {
			addReg(p, []byte("ok"))
		}
		addSym("opt/xiaozhi/bin/arecord", "/opt/xiaozhi/bin/aplay")
		addSym("opt/xiaozhi/lib/libasound.so.2", "libasound.so.2.0.0")
		return hs, bs
	}

	for name, merged := range map[string]bool{"split_v10_style": false, "merged_rc6_style": true} {
		t.Run("ok_"+name, func(t *testing.T) {
			hs, bs := buildFull(merged)
			if _, err := checkpointDetails121(makeArchive(hs, bs)); err != nil {
				t.Fatalf("%s rejected: %v", name, err)
			}
		})
	}

	dropOrSym := func(t *testing.T, name, target string, asSym bool) {
		t.Helper()
		t.Run("neg_"+name, func(t *testing.T) {
			hs, bs := buildFull(true)
			var out []tar.Header
			for _, h := range hs {
				if strings.TrimPrefix(h.Name, "./") == target {
					if asSym {
						h.Typeflag = tar.TypeSymlink
						h.Linkname = "/evil"
						delete(bs, h.Name)
						out = append(out, h)
					}
					continue
				}
				out = append(out, h)
			}
			if _, err := checkpointDetails121(makeArchive(out, bs)); err == nil || !strings.Contains(err.Error(), "UPDATE-CHECKPOINT") {
				t.Fatalf("%s expected UPDATE-CHECKPOINT error, got %v", name, err)
			}
		})
	}
	dropOrSym(t, "missing_busybox", "usr/bin/busybox", false)
	dropOrSym(t, "missing_sh", "usr/bin/sh", false)
	dropOrSym(t, "missing_musl_loader", "usr/lib/ld-musl-armhf.so.1", false)
	dropOrSym(t, "missing_kws_stdin", "opt/mww/bin/kws_stdin", false)
	dropOrSym(t, "missing_alexa_tflite", "opt/mww/model/alexa.tflite", false)
	dropOrSym(t, "missing_bt_ctl", "opt/bt/bin/clova-bt-ctl", false)
	dropOrSym(t, "missing_clova_led", "usr/local/bin/clova-led", false)
	dropOrSym(t, "missing_alsa_conf", "opt/xiaozhi/share/alsa/alsa.conf", false)
	dropOrSym(t, "symlink_kws_stdin", "opt/mww/bin/kws_stdin", true)
	dropOrSym(t, "symlink_arecord_bad_target", "opt/xiaozhi/bin/arecord", true)
	dropOrSym(t, "symlink_parent_opt_mww", "opt/mww/", true)

	t.Run("stale_flag_detected_without_ssh", func(t *testing.T) {
		hs, bs := buildFull(false)
		hs = append(hs, tar.Header{Name: "./.update121/", Typeflag: tar.TypeDir})
		info, err := checkpointDetails121(makeArchive(hs, bs))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !info.hasStaleUpdateDir {
			t.Fatal("expected hasStaleUpdateDir=true for .update121/")
		}
	})
}

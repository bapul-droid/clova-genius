package sshflash

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildSyntheticMWWCheckpoint(t *testing.T, mutate func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte)) string {
	t.Helper()
	var hs []tar.Header
	bs := map[string][]byte{}
	addReg := func(n string, mode int64, body []byte) {
		hs = append(hs, tar.Header{Name: "./" + n, Typeflag: tar.TypeReg, Mode: mode})
		bs["./"+n] = body
	}
	addSym := func(n, link string) {
		hs = append(hs, tar.Header{Name: "./" + n, Typeflag: tar.TypeSymlink, Linkname: link, Mode: 0o777})
	}
	for _, d := range []string{
		"bin", "lib", "etc", "etc/init.d", "etc/xiaozhi",
		"usr", "usr/bin", "usr/lib", "usr/local", "usr/local/bin",
		"opt", "opt/xiaozhi", "opt/xiaozhi/bin", "opt/xiaozhi/lib", "opt/xiaozhi/share", "opt/xiaozhi/share/alsa", "opt/xiaozhi/sounds",
		"opt/mww", "opt/mww/bin", "opt/mww/lib", "opt/mww/model",
		"opt/bt", "opt/bt/bin",
	} {
		hs = append(hs, tar.Header{Name: "./" + d + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	}
	addReg("bin/busybox", 0o755, []byte("bb"))
	addSym("bin/sh", "busybox")
	addReg("lib/ld-musl-armhf.so.1", 0o755, []byte("musl"))
	addReg("etc/inittab", 0o644, []byte("::sysinit:/etc/init.d/rcS\n"))
	addReg("etc/clova-release", 0o644, []byte("CLOVA_VERSION=\"1.0.0\"\n"))
	addReg("etc/init.d/S99xiaozhi", 0o755, []byte("#!/bin/sh\n/usr/local/bin/clova-xiaozhi-v2 &\n"))
	addReg("usr/local/bin/clova-xiaozhi-v2", 0o755, minimalARM64ELF())
	for _, p := range []string{
		"usr/bin/arecord", "usr/bin/aplay", "usr/bin/pcm2opus", "usr/bin/opus2pcm", "usr/bin/kws_stdin",
		"opt/xiaozhi/bin/aplay", "opt/xiaozhi/bin/pcm2opus", "opt/xiaozhi/bin/opus2pcm",
		"opt/mww/bin/kws_stdin", "opt/mww/lib/ld-linux-aarch64.so.1", "opt/mww/lib/libc.so.6",
		"opt/bt/bin/clova-bt-ctl", "usr/local/bin/clova-led",
	} {
		addReg(p, 0o755, []byte("ok"))
	}
	for _, p := range []string{
		"opt/xiaozhi/lib/libasound.so.2.0.0", "opt/xiaozhi/share/alsa/alsa.conf",
		"opt/xiaozhi/sounds/greet.raw", "opt/xiaozhi/sounds/goodbye.raw",
		"opt/mww/lib/libdl.so.2", "opt/mww/lib/libgcc_s.so.1", "opt/mww/lib/libm.so.6",
		"opt/mww/lib/libpthread.so.0", "opt/mww/lib/librt.so.1", "opt/mww/lib/libstdc++.so.6",
		"opt/mww/lib/libtensorflowlite_c.so",
		"opt/mww/model/alexa.tflite", "opt/mww/model/alexa.json",
	} {
		addReg(p, 0o644, []byte("ok"))
	}
	addSym("opt/xiaozhi/bin/arecord", "/opt/xiaozhi/bin/aplay")
	addSym("opt/xiaozhi/lib/libasound.so.2", "libasound.so.2.0.0")

	if mutate != nil {
		hs, bs = mutate(hs, bs)
	}

	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, system121))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range hs {
		b := bs[h.Name]
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(b))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg && len(b) > 0 {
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
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUpdateMWWValidationSynthetic(t *testing.T) {
	t.Run("ok_v10_without_jarvis", func(t *testing.T) {
		dir := buildSyntheticMWWCheckpoint(t, nil)
		if _, err := checkpointDetails121(dir); err != nil {
			t.Fatalf("v1.0 without jarvis.tflite must pass: %v", err)
		}
	})

	t.Run("ok_with_valid_config_and_jarvis", func(t *testing.T) {
		dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
			hs = append(hs,
				tar.Header{Name: "./opt/mww/model/jarvis.tflite", Typeflag: tar.TypeReg, Mode: 0o644},
				tar.Header{Name: "./opt/mww/model/jarvis.json", Typeflag: tar.TypeReg, Mode: 0o644},
				tar.Header{Name: "./etc/xiaozhi/wakeword.json", Typeflag: tar.TypeReg, Mode: 0o600},
				tar.Header{Name: "./etc/xiaozhi/config.json", Typeflag: tar.TypeReg, Mode: 0o600},
			)
			bs["./opt/mww/model/jarvis.tflite"] = []byte("m")
			bs["./opt/mww/model/jarvis.json"] = []byte("{}")
			bs["./etc/xiaozhi/wakeword.json"] = []byte(`{"wake_word":"jarvis"}`)
			bs["./etc/xiaozhi/config.json"] = []byte(`{"wake_cutoff":0.9,"wake_window":5,"wifi_ssid":"HOME"}`)
			return hs, bs
		})
		if _, err := checkpointDetails121(dir); err != nil {
			t.Fatalf("valid jarvis + config must pass: %v", err)
		}
	})

	for _, execPath := range []string{
		"opt/mww/bin/kws_stdin",
		"opt/mww/lib/ld-linux-aarch64.so.1",
		"opt/mww/lib/libc.so.6",
		"usr/bin/kws_stdin",
		"etc/init.d/S99xiaozhi",
	} {
		execPath := execPath
		t.Run("neg_nonexec_"+strings.ReplaceAll(execPath, "/", "_"), func(t *testing.T) {
			dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
				for i := range hs {
					if strings.TrimPrefix(hs[i].Name, "./") == execPath {
						hs[i].Mode = 0o644
					}
				}
				return hs, bs
			})
			err := func() error { _, e := checkpointDetails121(dir); return e }()
			if err == nil || !strings.Contains(err.Error(), "izin eksekusi microWakeWord") {
				t.Fatalf("expected non-exec rejection for %s, got: %v", execPath, err)
			}
		})
	}

	for _, lib := range []string{
		"opt/mww/lib/libc.so.6",
		"opt/mww/lib/libdl.so.2",
		"opt/mww/lib/libgcc_s.so.1",
		"opt/mww/lib/libm.so.6",
		"opt/mww/lib/libpthread.so.0",
		"opt/mww/lib/librt.so.1",
		"opt/mww/lib/libstdc++.so.6",
		"usr/bin/kws_stdin",
	} {
		lib := lib
		t.Run("neg_missing_"+strings.ReplaceAll(lib, "/", "_"), func(t *testing.T) {
			dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
				var out []tar.Header
				for _, h := range hs {
					if strings.TrimPrefix(h.Name, "./") == lib {
						delete(bs, h.Name)
						continue
					}
					out = append(out, h)
				}
				return out, bs
			})
			if _, err := checkpointDetails121(dir); err == nil {
				t.Fatalf("expected rejection when %s is missing", lib)
			}
		})
	}

	t.Run("neg_corrupt_wakeword_json", func(t *testing.T) {
		dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
			hs = append(hs, tar.Header{Name: "./etc/xiaozhi/wakeword.json", Typeflag: tar.TypeReg, Mode: 0o600})
			bs["./etc/xiaozhi/wakeword.json"] = []byte(`{"wake_word": SECRET_TOKEN`)
			return hs, bs
		})
		_, err := checkpointDetails121(dir)
		if err == nil || strings.Contains(err.Error(), "SECRET_TOKEN") {
			t.Fatalf("expected safe rejection for corrupt wakeword.json, got: %v", err)
		}
	})

	t.Run("neg_jarvis_selected_but_missing_model", func(t *testing.T) {
		dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
			hs = append(hs, tar.Header{Name: "./etc/xiaozhi/wakeword.json", Typeflag: tar.TypeReg, Mode: 0o600})
			bs["./etc/xiaozhi/wakeword.json"] = []byte(`{"wake_word":"jarvis"}`)
			return hs, bs
		})
		if _, err := checkpointDetails121(dir); err == nil || !strings.Contains(err.Error(), "jarvis.tflite") {
			t.Fatalf("expected missing jarvis.tflite rejection, got: %v", err)
		}
	})

	t.Run("neg_corrupt_config_json_no_secret_leak", func(t *testing.T) {
		dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
			hs = append(hs, tar.Header{Name: "./etc/xiaozhi/config.json", Typeflag: tar.TypeReg, Mode: 0o600})
			bs["./etc/xiaozhi/config.json"] = []byte(`{"wifi_pass":"TOPSECRET_999"`)
			return hs, bs
		})
		_, err := checkpointDetails121(dir)
		if err == nil || strings.Contains(err.Error(), "TOPSECRET_999") {
			t.Fatalf("expected safe rejection for corrupt config.json without leak, got: %v", err)
		}
	})

	t.Run("neg_bad_wake_cutoff_and_window", func(t *testing.T) {
		for _, payload := range []string{
			`{"wake_cutoff":1.5}`,
			`{"wake_cutoff":0}`,
			`{"wake_window":0}`,
			`{"wake_window":99}`,
			`{"wake_window":2.5}`,
		} {
			dir := buildSyntheticMWWCheckpoint(t, func(hs []tar.Header, bs map[string][]byte) ([]tar.Header, map[string][]byte) {
				hs = append(hs, tar.Header{Name: "./etc/xiaozhi/config.json", Typeflag: tar.TypeReg, Mode: 0o600})
				bs["./etc/xiaozhi/config.json"] = []byte(payload)
				return hs, bs
			})
			if _, err := checkpointDetails121(dir); err == nil {
				t.Fatalf("expected rejection for invalid config %s", payload)
			}
		}
	})
}

func TestUpdateMWWValidationRealGeniusArchives(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
	}{
		{"genius_v1.0", "CG_GENIUS_10"},
		{"genius_v1.2", "CG_GENIUS_12"},
		{"genius_v1.2.1_tier1", "CG_GENIUS_121"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			p := os.Getenv(tc.env)
			if p == "" {
				t.Skipf("env %s not set", tc.env)
			}
			dir := t.TempDir()
			dst := filepath.Join(dir, system121)
			if err := os.Link(p, dst); err != nil {
				in, rerr := os.Open(p)
				if rerr != nil {
					t.Fatal(rerr)
				}
				out, werr := os.Create(dst)
				if werr != nil {
					in.Close()
					t.Fatal(werr)
				}
				_, cerr := io.Copy(out, in)
				in.Close()
				out.Close()
				if cerr != nil {
					t.Fatal(cerr)
				}
			}
			if _, err := checkpointDetails121(dir); err != nil {
				t.Fatalf("%s failed microWakeWord checkpoint validation: %v", tc.name, err)
			}
		})
	}
}

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clova-xiaozhi-installer/internal/sshflash"
)

// The staging folder keeps the CLI exe beside the package folder rather than
// inside it, and users often extract the ZIP into a folder and run the exe from
// the parent. Both must resolve to the directory that actually holds firmware/,
// or the flow dies with a confusing "file rootfs tidak ditemukan".
func TestPackageRootFindsFirmwareBesideOrBelow(t *testing.T) {
	root := t.TempDir()

	if got := packageRoot(root); got != "" {
		t.Fatalf("packageRoot(dir without firmware)=%q want empty", got)
	}

	pkg := filepath.Join(root, "Clova-Xiaozhi-v1.2.1-Windows-x64")
	if err := os.MkdirAll(filepath.Join(pkg, "firmware"), 0o755); err != nil {
		t.Fatal(err)
	}

	if got := packageRoot(root); got != pkg {
		t.Fatalf("packageRoot(parent)=%q want %q", got, pkg)
	}
	if got := packageRoot(pkg); got != pkg {
		t.Fatalf("packageRoot(package)=%q want %q", got, pkg)
	}
}

func TestCLIExitCodeAlreadyUpToDateAndError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := cliExitCode(nil, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("nil err: code=%d stderr=%q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := cliExitCode(sshflash.ErrAlreadyUpToDate, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("ErrAlreadyUpToDate must exit 0 cleanly: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "tidak di-reboot") || strings.Contains(out.String(), "GAGAL") {
		t.Fatalf("unexpected CLI up-to-date stdout: %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := cliExitCode(errors.New("boom"), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "GAGAL: boom") {
		t.Fatalf("real error must exit 1 with GAGAL: code=%d err=%q", code, errOut.String())
	}
}

//go:build !windows

package netcfg

import (
	"context"
	"fmt"
)

func IsSSHReachable() bool {
	return false
}

func FindClovaRNDISAdapter() (string, error) {
	return "", fmt.Errorf("auto-konfigurasi RNDIS hanya berjalan di Windows 10/11")
}

func ConfigureWindowsRNDIS(ctx context.Context, logFn func(string)) error {
	return fmt.Errorf("auto-konfigurasi RNDIS hanya berjalan di Windows 10/11")
}

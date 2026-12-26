//go:build !windows

package gui

import "fmt"

func RunGUI(baseDir string) error {
	return fmt.Errorf("GUI installer native hanya berjalan di Windows 10/11 64-bit")
}

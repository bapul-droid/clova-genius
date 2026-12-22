package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"clova-xiaozhi-installer/internal/gui"
	"clova-xiaozhi-installer/internal/landiscover"
	"clova-xiaozhi-installer/internal/orchestrator"
	"clova-xiaozhi-installer/internal/sshflash"
	"clova-xiaozhi-installer/internal/usb"
)

// resolveBaseDir finds the release root: the directory that holds firmware/.
// The exe normally sits beside firmware/ inside the package folder, but it is
// also launched from the folder the ZIP was extracted into, so a package
// directory one level down is accepted too. Getting this wrong surfaced as a
// confusing "file rootfs tidak ditemukan" from deep inside the flash flow.
func resolveBaseDir() string {
	if exe, err := os.Executable(); err == nil {
		if dir := packageRoot(filepath.Dir(exe)); dir != "" {
			return dir
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if dir := packageRoot(wd); dir != "" {
			return dir
		}
		return wd
	}
	return "."
}

// packageRoot returns dir when dir/firmware exists, or the package directory
// dir/Clova-Xiaozhi-*/firmware when exactly one is present below it.
func packageRoot(dir string) string {
	if isDir(filepath.Join(dir, "firmware")) {
		return dir
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "Clova-Xiaozhi-*"))
	sort.Strings(matches)
	for _, m := range matches {
		if isDir(filepath.Join(m, "firmware")) {
			return m
		}
	}
	return ""
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func main() {
	cliMode := flag.Bool("cli", false, "Jalankan mode CLI tanpa GUI (untuk diagnostik)")
	action := flag.String("action", "detect", "Aksi CLI: detect | lan-scan | lan-status | test-ramboot | backup | fresh | update | restore")
	ssid := flag.String("ssid", "", "Wi-Fi SSID (2.4 GHz)")
	pass := flag.String("pass", "", "Wi-Fi Password")
	bakDir := flag.String("backup-dir", "", "Folder backup / restore")
	lanIP := flag.String("ip", "", "IP Clova di LAN (untuk -action lan-status)")
	sshKey := flag.String("ssh-key", "", "Path SSH private key (untuk -action lan-status)")
	enableWebIntel := flag.Bool("enable-web-intel", false, "Aktifkan Web Intelligence opsional di config.json (default OFF)")
	flag.Parse()

	baseDir := resolveBaseDir()
	if !*cliMode {
		if err := gui.RunGUI(baseDir); err != nil {
			fmt.Fprintf(os.Stderr, "Error GUI: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *action == "detect" {
		det := usb.DetectClovaDevices()
		fmt.Println("USB Status:", det.Summary())
		return
	}
	if *action == "lan-scan" {
		hosts, err := landiscover.ScanLANForClova(context.Background(), func(s string) { fmt.Println(s) })
		if err != nil {
			fmt.Fprintf(os.Stderr, "GAGAL: %v\n", err)
			os.Exit(1)
		}
		for _, h := range hosts {
			fmt.Printf("%s  MAC=%s  SSH=%v  %s\n", h.IP, h.MAC, h.SSHOpen, h.Note)
		}
		return
	}
	if *action == "lan-status" {
		key := *sshKey
		if key == "" {
			key = landiscover.DefaultSSHPrivateKeyPath()
		}
		st, err := landiscover.InspectClovaOverSSH(*lanIP, key)
		if err != nil {
			fmt.Fprintf(os.Stderr, "GAGAL: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("IP: %s\nLED: %s\nWi-Fi: %s (%s)\nWaktu/SNTP: %s | %s\nOTA: %s\nDevice-Id: %s\nKode Aktivasi: %s\n--- LOG ---\n%s\n",
			st.IP, st.LEDColor, st.WiFiState, st.WiFiIP, st.SystemDateUTC, st.SNTPStatus, st.OTAStatus, st.Activation.DeviceID, st.Activation.Code, st.RuntimeLogTail)
		return
	}

	dir := *bakDir
	if dir == "" {
		dir = filepath.Join(baseDir, "backups")
	}
	var mode orchestrator.OperationMode
	switch *action {
	case "test-ramboot":
		mode = orchestrator.ModeTestRAMBootOnly
	case "backup":
		mode = orchestrator.ModeBackupOnly
	case "fresh":
		mode = orchestrator.ModeFreshInstall
	case "update":
		mode = orchestrator.ModeUpdateKeepConfig
	case "restore":
		mode = orchestrator.ModeRestoreBackup
	default:
		fmt.Fprintf(os.Stderr, "Aksi tidak dikenal: %s\n", *action)
		os.Exit(2)
	}

	err := orchestrator.Run(context.Background(), orchestrator.JobOptions{
		Mode:             mode,
		BaseDir:          baseDir,
		BackupDir:        dir,
		RestoreBackupDir: dir,
		UserCfg: sshflash.UserConfig{
			WiFiSSID:        *ssid,
			WiFiPassword:    *pass,
			WebIntelEnabled: *enableWebIntel,
		},
	}, orchestrator.Callbacks{
		Log:      func(msg string) { fmt.Println(msg) },
		Progress: func(stage string, pct int, detail string) { fmt.Printf("[%s] %3d%% %s\n", stage, pct, detail) },
	})
	if code := cliExitCode(err, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
}

func cliExitCode(err error, stdout, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, sshflash.ErrAlreadyUpToDate) {
		fmt.Fprintln(stdout, "SELESAI: Klien sudah terbaru (v1.2.1). Tidak ada berkas yang ditulis dan perangkat tidak di-reboot.")
		return 0
	}
	fmt.Fprintf(stderr, "GAGAL: %v\n", err)
	return 1
}

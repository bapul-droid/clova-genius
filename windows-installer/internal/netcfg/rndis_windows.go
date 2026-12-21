//go:build windows

package netcfg

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createNoWindow       = 0x08000000
	seeMaskNoCloseProc   = 0x00000040
	swHide               = 0
	errElevatedCancelled = windows.ERROR_CANCELLED
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

func IsSSHReachable() bool {
	c, err := net.DialTimeout("tcp", ClovaSSHAddr, 1200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// FindClovaRNDISAdapter locates the Windows network adapter created by our Clova RNDIS gadget.
// Targets exact deterministic host MAC 02-43-4C-56-00-02 via net.Interfaces() first (no subprocess),
// falling back to hidden PowerShell Get-NetAdapter only when needed.
func FindClovaRNDISAdapter() (string, error) {
	if name, ok := FindInterfaceByMAC(ExpectedMAC); ok && isValidAdapterName(name) {
		return name, nil
	}
	ps := `
$a = Get-NetAdapter | Where-Object { $_.MacAddress -eq '02-43-4C-56-00-02' } | Select-Object -First 1
if (-not $a) {
  $a = Get-NetAdapter | Where-Object {
    ($_.InterfaceDescription -match 'Remote NDIS|Clova USB RNDIS|RNDIS') -and ($_.Status -ne 'Not Present')
  } | Select-Object -First 1
}
if ($a) { Write-Output $a.Name }
`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("gagal mencari adapter RNDIS Windows: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	name := strings.TrimSpace(string(out))
	if name == "" {
		return "", fmt.Errorf("adapter USB RNDIS Clova belum muncul di Windows")
	}
	return name, nil
}

// runNetshElevated triggers on-demand UAC elevation for netsh ONLY when the
// RNDIS adapter lacks 192.168.77.2 and non-elevated netsh requires admin rights.
func runNetshElevated(ctx context.Context, adapter string) error {
	if !isValidAdapterName(adapter) {
		return fmt.Errorf("nama adapter RNDIS tidak valid: %q", adapter)
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString("netsh.exe")
	if err != nil {
		return err
	}
	paramsStr := fmt.Sprintf(`interface ip set address name="%s" static %s %s`, adapter, HostIP, HostNetmask)
	params, err := windows.UTF16PtrFromString(paramsStr)
	if err != nil {
		return err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProc,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        swHide,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if errors.Is(callErr, errElevatedCancelled) {
			return errElevatedCancelled
		}
		return fmt.Errorf("ShellExecuteExW netsh gagal: %w", callErr)
	}
	if sei.hProcess == 0 {
		return nil
	}
	defer windows.CloseHandle(sei.hProcess)

	waitDeadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(waitDeadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ev, err := windows.WaitForSingleObject(sei.hProcess, 250)
		if ev == windows.WAIT_OBJECT_0 {
			var code uint32
			if err := windows.GetExitCodeProcess(sei.hProcess, &code); err == nil && code != 0 {
				return fmt.Errorf("netsh (elevated) keluar dengan kode %d", code)
			}
			return nil
		}
		if ev != uint32(windows.WAIT_TIMEOUT) {
			return fmt.Errorf("menunggu proses netsh elevated gagal: %w", err)
		}
	}
	return fmt.Errorf("timeout menunggu netsh elevated selesai")
}

// ConfigureWindowsRNDIS waits for Clova RNDIS network adapter, configures 192.168.77.2/30
// without setting a default gateway, and waits until Dropbear SSH on 192.168.77.1:22 answers.
// Checks net.Interfaces() for 192.168.77.2 before spawning powershell/netsh and only
// requests on-demand elevation (at most once per adapter) if actually needed.
func ConfigureWindowsRNDIS(ctx context.Context, logFn func(string)) error {
	if IsSSHReachable() {
		if logFn != nil {
			logFn("[NET] Koneksi USB RNDIS SSH (192.168.77.1:22) sudah aktif.")
		}
		return nil
	}

	deadline := time.Now().Add(45 * time.Second)
	ipConfigured := false
	loggedExistingIP := false
	elevationAttempted := map[string]bool{}
	var lastAdapter string
	var lastNetshWarn string

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if IsSSHReachable() {
			if logFn != nil {
				logFn("[NET] SSH RAM Linux siap di 192.168.77.1:22!")
			}
			return nil
		}

		if hasIP, ifName := HasLocalIPv4(HostIP); hasIP {
			ipConfigured = true
			if !loggedExistingIP {
				loggedExistingIP = true
				if logFn != nil {
					logFn(fmt.Sprintf("[NET] IP USB RNDIS %s sudah terpasang di antarmuka '%s' — melewati netsh, menunggu SSH %s...", HostIP, ifName, ClovaSSHAddr))
				}
			}
		} else if !ipConfigured {
			adapter, err := FindClovaRNDISAdapter()
			if err == nil && adapter != "" && adapter != lastAdapter {
				if !isValidAdapterName(adapter) {
					if logFn != nil {
						logFn(fmt.Sprintf("[NET] Nama adapter RNDIS tidak valid (%q) — melewati netsh.", adapter))
					}
					lastAdapter = adapter
				} else if !elevationAttempted[adapter] {
					if logFn != nil {
						logFn(fmt.Sprintf("[NET] Adapter RNDIS terdeteksi: '%s' — mengatur IP %s/30...", adapter, HostIP))
					}
					cmd := exec.Command("netsh", "interface", "ip", "set", "address",
						fmt.Sprintf("name=%s", adapter), "static", HostIP, HostNetmask)
					hideWindow(cmd)
					out, nerr := cmd.CombinedOutput()
					if nerr == nil {
						ipConfigured = true
						lastAdapter = adapter
						if logFn != nil {
							logFn(fmt.Sprintf("[NET] IP %s (%s) berhasil diterapkan pada '%s'.", HostIP, HostNetmask, adapter))
						}
					} else if needsElevationOutput(nerr, string(out)) {
						elevationAttempted[adapter] = true
						lastAdapter = adapter
						if logFn != nil {
							logFn(fmt.Sprintf("[NET] Adapter '%s' belum memiliki IP %s; meminta elevasi Administrator on-demand untuk netsh...", adapter, HostIP))
						}
						if eerr := runNetshElevated(ctx, adapter); eerr == nil {
							ipConfigured = true
							if logFn != nil {
								logFn(fmt.Sprintf("[NET] IP %s (%s) berhasil diterapkan pada '%s' (elevasi on-demand).", HostIP, HostNetmask, adapter))
							}
						} else if logFn != nil {
							if errors.Is(eerr, errElevatedCancelled) {
								logFn(fmt.Sprintf("[NET] Elevasi netsh dibatalkan. Atur IP statis %s (%s) pada adapter '%s' secara manual atau setujui UAC saat diminta.", HostIP, HostNetmask, adapter))
							} else {
								logFn(fmt.Sprintf("[NET] Konfigurasi netsh elevated gagal (%v). Jika IP belum aktif, atur manual %s (%s) pada adapter '%s'.", eerr, HostIP, HostNetmask, adapter))
							}
						}
					} else {
						warn := fmt.Sprintf("[NET] Peringatan netsh (%v): %s — menunggu SSH atau mencoba ulang bila adapter berubah.", nerr, strings.TrimSpace(string(out)))
						if warn != lastNetshWarn {
							lastNetshWarn = warn
							if logFn != nil {
								logFn(warn)
							}
						}
					}
				}
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}

	return fmt.Errorf("timeout menunggu jaringan USB RNDIS Clova (192.168.77.1:22). Pastikan kabel USB terhubung langsung ke port USB-A PC")
}

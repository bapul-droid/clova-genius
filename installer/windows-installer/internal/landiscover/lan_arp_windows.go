//go:build windows

package landiscover

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIPHlpAPI       = windows.NewLazySystemDLL("iphlpapi.dll")
	procSendARP       = modIPHlpAPI.NewProc("SendARP")
	procGetIpNetTable = modIPHlpAPI.NewProc("GetIpNetTable")
)

const (
	errGenFailure         = 31
	errBadNetName         = 67
	errInsufficientBuffer = 122
	errNoData             = 232
	arpSweepWorkers       = 128
)

// readSystemARP reads the Windows IPv4 ARP table directly via iphlpapi.dll
// GetIpNetTable without spawning arp.exe.
func readSystemARP() map[string]string {
	var size uint32
	ret, _, _ := procGetIpNetTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if ret == errNoData || size < 4 {
		return map[string]string{}
	}
	for attempt := 0; attempt < 3; attempt++ {
		if size < 4 {
			return map[string]string{}
		}
		buf := make([]byte, size)
		ret, _, _ = procGetIpNetTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
		)
		if ret == 0 {
			return parseWindowsIPNetTable(buf[:size])
		}
		if ret != errInsufficientBuffer {
			return map[string]string{}
		}
		size += 256
	}
	return map[string]string{}
}

// sendARPOnce performs a single direct native SendARP call (iphlpapi.dll) using
// a Win32-compliant 8-byte (ULONG[2]) MAC buffer and optional explicit source IPv4
// so ARP leaves through the selected physical LAN adapter without subprocess flicker.
func sendARPOnce(destIP, srcIP net.IP) (string, bool, uintptr) {
	d4 := destIP.To4()
	if d4 == nil {
		return "", false, 0
	}
	dest := binary.LittleEndian.Uint32(d4)
	var src uint32
	if s4 := srcIP.To4(); s4 != nil {
		src = binary.LittleEndian.Uint32(s4)
	}
	var macBuf [8]byte
	macLen := uint32(6)
	ret, _, _ := procSendARP.Call(
		uintptr(dest),
		uintptr(src),
		uintptr(unsafe.Pointer(&macBuf[0])),
		uintptr(unsafe.Pointer(&macLen)),
	)
	if ret != 0 || macLen != 6 {
		return "", false, ret
	}
	if (macBuf[0] & 0x01) != 0 {
		return "", false, 0
	}
	mac := fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
		macBuf[0], macBuf[1], macBuf[2], macBuf[3], macBuf[4], macBuf[5])
	if mac == "00:00:00:00:00:00" || mac == "ff:ff:ff:ff:ff:ff" {
		return "", false, 0
	}
	return mac, true, 0
}

func srcIPMapForSubnets() map[string]net.IP {
	m := make(map[string]net.IP)
	for _, s := range localLANSubnets() {
		if s.SrcIP != nil {
			m[s.Prefix] = s.SrcIP
		}
	}
	return m
}

func srcIPForHost(ip net.IP) net.IP {
	v4 := ip.To4()
	if v4 == nil {
		return nil
	}
	pref := fmt.Sprintf("%d.%d.%d.", v4[0], v4[1], v4[2])
	return srcIPMapForSubnets()[pref]
}

// activeARPResolve performs active Layer-2 ARP resolution across every local /24
// prefix via Windows SendARP (iphlpapi.dll) bound to each selected physical adapter's
// source IPv4, with bounded concurrency and gentle pacing to avoid 2.4 GHz Wi-Fi ARP
// burst drops, and merges native GetIpNetTable entries with zero subprocesses.
func activeARPResolve(ctx context.Context, prefixes []string) (map[string]string, error) {
	type arpJob struct {
		ipStr string
		srcIP net.IP
	}
	srcByPrefix := srcIPMapForSubnets()
	res := make(map[string]string)
	var mu sync.Mutex
	jobs := make(chan arpJob, 256)

	var wg sync.WaitGroup
	workers := arpSweepWorkers
	if total := len(prefixes) * 254; total > 0 && total < workers {
		workers = total
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		workerIdx := w
		go func() {
			defer wg.Done()
			// Gentle 0..120ms stagger spreads the first wave across ~128ms so
			// 2.4 GHz APs and DTIM-sleeping Clova units do not drop an ARP burst.
			if delay := time.Duration(workerIdx%16) * 8 * time.Millisecond; delay > 0 {
				t := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				ip := net.ParseIP(job.ipStr).To4()
				if ip == nil {
					continue
				}
				mac, ok, errCode := sendARPOnce(ip, job.srcIP)
				if !ok && job.srcIP != nil && errCode != errGenFailure && errCode != errBadNetName && ctx.Err() == nil {
					// Fallback to OS route selection only on bind/route error (not ARP timeout).
					mac, ok, _ = sendARPOnce(ip, nil)
				}
				if !ok {
					continue
				}
				mu.Lock()
				res[job.ipStr] = mac
				mu.Unlock()
			}
		}()
	}

	for _, pref := range prefixes {
		srcIP := srcByPrefix[pref]
		for i := 1; i <= 254; i++ {
			select {
			case <-ctx.Done():
				close(jobs)
				wg.Wait()
				return nil, ctx.Err()
			case jobs <- arpJob{ipStr: fmt.Sprintf("%s%d", pref, i), srcIP: srcIP}:
			}
		}
	}
	close(jobs)
	wg.Wait()

	// Merge any existing OS ARP cache entries via native GetIpNetTable without overwriting fresh SendARP hits.
	for ip, mac := range readSystemARP() {
		if mac == "00:00:00:00:00:00" || mac == "ff:ff:ff:ff:ff:ff" {
			continue
		}
		if _, exists := res[ip]; !exists {
			res[ip] = mac
		}
	}
	return res, nil
}

// resolveHostARP performs direct single-IP Layer-2 ARP resolution via Windows
// SendARP bound to the matching physical adapter's source IPv4, with a short
// retry for 2.4 GHz Wi-Fi power-save wakeup, and zero subprocesses.
func resolveHostARP(ctx context.Context, ipStr string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	ip := net.ParseIP(strings.TrimSpace(ipStr)).To4()
	if ip == nil {
		return "", false
	}
	srcIP := srcIPForHost(ip)
	if mac, ok, _ := sendARPOnce(ip, srcIP); ok {
		return mac, true
	}
	// Short pause + second SendARP covers 2.4 GHz Wi-Fi DTIM sleep / route fallback.
	t := time.NewTimer(150 * time.Millisecond)
	select {
	case <-ctx.Done():
		t.Stop()
		return "", false
	case <-t.C:
	}
	if mac, ok, _ := sendARPOnce(ip, nil); ok {
		return mac, true
	}
	if mac, ok := readSystemARP()[ip.String()]; ok && mac != "" && mac != "00:00:00:00:00:00" && mac != "ff:ff:ff:ff:ff:ff" {
		return mac, true
	}
	return "", false
}

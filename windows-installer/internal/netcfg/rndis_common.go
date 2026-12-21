package netcfg

import (
	"net"
	"strings"
)

const (
	ClovaIP      = "192.168.77.1"
	HostIP       = "192.168.77.2"
	HostNetmask  = "255.255.255.252"
	ExpectedMAC  = "02-43-4C-56-00-02"
	ClovaSSHAddr = "192.168.77.1:22"
)

type netIfaceSnapshot struct {
	Name         string
	HardwareAddr net.HardwareAddr
	Addrs        []net.Addr
}

// HasLocalIPv4 reports whether targetIP is already assigned to any local
// network interface, returning the matching interface name.
func HasLocalIPv4(targetIP string) (bool, string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false, ""
	}
	snaps := make([]netIfaceSnapshot, 0, len(ifaces))
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		snaps = append(snaps, netIfaceSnapshot{
			Name:         ifc.Name,
			HardwareAddr: ifc.HardwareAddr,
			Addrs:        addrs,
		})
	}
	return findIPv4InInterfaces(snaps, targetIP)
}

func findIPv4InInterfaces(ifaces []netIfaceSnapshot, targetIP string) (bool, string) {
	want := net.ParseIP(strings.TrimSpace(targetIP)).To4()
	if want == nil {
		return false, ""
	}
	for _, ifc := range ifaces {
		for _, a := range ifc.Addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && ip4.Equal(want) {
				return true, ifc.Name
			}
		}
	}
	return false, ""
}

// FindInterfaceByMAC locates a local interface matching expectedMAC (colon or
// hyphen separated) via net.Interfaces() without spawning subprocesses.
func FindInterfaceByMAC(expectedMAC string) (string, bool) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", false
	}
	snaps := make([]netIfaceSnapshot, 0, len(ifaces))
	for _, ifc := range ifaces {
		snaps = append(snaps, netIfaceSnapshot{
			Name:         ifc.Name,
			HardwareAddr: ifc.HardwareAddr,
		})
	}
	return findMACInInterfaces(snaps, expectedMAC)
}

func findMACInInterfaces(ifaces []netIfaceSnapshot, expectedMAC string) (string, bool) {
	want := normalizeMACKey(expectedMAC)
	if want == "" {
		return "", false
	}
	for _, ifc := range ifaces {
		if len(ifc.HardwareAddr) == 0 {
			continue
		}
		if normalizeMACKey(ifc.HardwareAddr.String()) == want {
			return ifc.Name, true
		}
	}
	return "", false
}

func normalizeMACKey(s string) string {
	clean := strings.ToLower(strings.TrimSpace(s))
	clean = strings.ReplaceAll(clean, "-", ":")
	return clean
}

// isValidAdapterName rejects characters that could break or inject arguments
// into netsh command lines.
func isValidAdapterName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == '"' || r == '\r' || r == '\n' {
			return false
		}
	}
	return true
}

func needsElevationOutput(err error, out string) bool {
	low := strings.ToLower(out)
	if err != nil {
		low += " " + strings.ToLower(err.Error())
	}
	for _, kw := range []string{
		"requires elevation",
		"run as administrator",
		"elevated",
		"access is denied",
		"akses ditolak",
		"hak administrator",
		"administrator",
		"elevasi",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

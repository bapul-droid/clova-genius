package gui

import (
	"context"
	"strings"
	"time"

	"clova-xiaozhi-installer/internal/landiscover"
	"clova-xiaozhi-installer/internal/usb"
)

const (
	// RebootDiscoveryTimeout is the hard wall-clock ceiling for post-reboot LAN rediscovery.
	RebootDiscoveryTimeout  = 60 * time.Second
	RebootDiscoveryInterval = 5 * time.Second
)

// WaitForRebootTarget polls scanFn until a host matching mac is verified, ctx is
// cancelled, or the real wall-clock timeout expires (never exceeding timeout by
// accumulating sleep + scan duration across fixed loop counts).
func WaitForRebootTarget(
	ctx context.Context,
	mac string,
	timeout time.Duration,
	interval time.Duration,
	scanFn func(context.Context, string) ([]landiscover.DiscoveredHost, error),
) (landiscover.DiscoveredHost, string, bool, error) {
	targetMAC := strings.ToLower(strings.TrimSpace(mac))
	if targetMAC == "" {
		return landiscover.DiscoveredHost{}, "", false, nil
	}
	if timeout <= 0 {
		timeout = RebootDiscoveryTimeout
	}
	if interval <= 0 {
		interval = RebootDiscoveryInterval
	}

	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	timer := time.NewTimer(interval)
	defer timer.Stop()

	for {
		select {
		case <-dctx.Done():
			return landiscover.DiscoveredHost{}, "", false, dctx.Err()
		case <-timer.C:
		}

		hosts, err := scanFn(dctx, targetMAC)
		if dctx.Err() != nil {
			return landiscover.DiscoveredHost{}, "", false, dctx.Err()
		}
		if err == nil && len(hosts) > 0 {
			host, why, verified := landiscover.SelectClovaForTarget(hosts, targetMAC, true)
			if verified && host.IP != "" && strings.EqualFold(host.MAC, targetMAC) {
				return host, why, true, nil
			}
		}

		if dctx.Err() != nil {
			return landiscover.DiscoveredHost{}, "", false, dctx.Err()
		}
		timer.Reset(interval)
	}
}

// NextUSBPollInterval returns the background USB polling cadence, keeping active
// job polling responsive while backing off when idle to avoid unnecessary SetupAPI load.
func NextUSBPollInterval(running bool, state usb.DeviceState, unchangedCount int) time.Duration {
	if running {
		return 1500 * time.Millisecond
	}
	if state != usb.StateDisconnected {
		if unchangedCount >= 3 {
			return 4 * time.Second
		}
		return 2 * time.Second
	}
	switch {
	case unchangedCount <= 1:
		return 2 * time.Second
	case unchangedCount <= 3:
		return 3 * time.Second
	default:
		return 5 * time.Second
	}
}

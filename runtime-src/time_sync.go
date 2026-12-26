package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	clockMinValidYear      = 2025
	clockMaxValidYear      = 2045
	httpMaxCacheAgeSec     = 300
	httpBackwardTolerance  = 5 * time.Second
	sntpInitialRetryPeriod = 20 * time.Second
	sntpMaxRetryPeriod     = 2 * time.Minute
	sntpResyncPeriod       = 30 * time.Minute
)

var defaultNTPServers = []string{
	"time.cloudflare.com:123",
	"time.google.com:123",
	"pool.ntp.org:123",
	"ntp.aliyun.com:123",
}

var defaultHTTPTimeProbes = []string{
	"http://connectivitycheck.gstatic.com/generate_204",
	"http://captive.apple.com/hotspot-detect.html",
	"http://api.tenclass.net/xiaozhi/ota/",
}

type clockSyncer struct {
	ntpServers  []string
	httpProbes  []string
	httpClient  *http.Client
	nowFn       func() time.Time
	querySNTPFn func(server string) (time.Time, error)
	setClockFn  func(t time.Time) error
	sntpSynced  atomic.Bool
}

func newClockSyncer() *clockSyncer {
	return &clockSyncer{
		ntpServers: defaultNTPServers,
		httpProbes: defaultHTTPTimeProbes,
		httpClient: &http.Client{
			Timeout: 4 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		nowFn:       time.Now,
		querySNTPFn: querySNTP,
		setClockFn:  setSystemClockOS,
	}
}

func setSystemClockOS(utc time.Time) error {
	tv := syscall.Timeval{Sec: utc.Unix(), Usec: int64(utc.Nanosecond() / 1000)}
	if err := syscall.Settimeofday(&tv); err != nil {
		return exec.Command("date", "-u", "-s", utc.Format("2006-01-02 15:04:05")).Run()
	}
	return nil
}

func (c *clockSyncer) applyClock(t time.Time, source string, isHTTPFallback bool) bool {
	utc := t.UTC()
	if utc.Year() < clockMinValidYear || utc.Year() > clockMaxValidYear {
		return false
	}
	now := c.nowFn().UTC()
	if isHTTPFallback && now.Year() >= clockMinValidYear && utc.Before(now.Add(-httpBackwardTolerance)) {
		fmt.Printf("[TIME] Menolak HTTP Date basi dari %s (%s UTC < waktu lokal %s UTC)\n",
			source, utc.Format("2006-01-02 15:04:05"), now.Format("2006-01-02 15:04:05"))
		return false
	}
	if err := c.setClockFn(utc); err != nil {
		fmt.Printf("[TIME] Gagal menerapkan jam dari %s: %v\n", source, err)
		return false
	}
	fmt.Printf("[TIME] Jam disinkronkan via %s: %s UTC\n", source, utc.Format("2006-01-02 15:04:05"))
	return true
}

func querySNTP(server string) (time.Time, error) {
	conn, err := net.DialTimeout("udp4", server, 2500*time.Millisecond)
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2500 * time.Millisecond))

	var req [48]byte
	req[0] = 0x1B // LI=0, VN=3, Mode=3 (Client)
	if _, err := conn.Write(req[:]); err != nil {
		return time.Time{}, err
	}
	var resp [48]byte
	n, err := conn.Read(resp[:])
	if err != nil || n < 48 {
		if err == nil {
			err = fmt.Errorf("short NTP reply (%dB)", n)
		}
		return time.Time{}, err
	}
	const ntpEpochOffset = 2208988800
	secs := uint64(binary.BigEndian.Uint32(resp[40:44]))
	if secs < ntpEpochOffset {
		return time.Time{}, fmt.Errorf("invalid NTP timestamp")
	}
	frac := uint64(binary.BigEndian.Uint32(resp[44:48]))
	nsec := (frac * 1e9) >> 32
	return time.Unix(int64(secs-ntpEpochOffset), int64(nsec)).UTC(), nil
}

func (c *clockSyncer) syncSNTPOnly() bool {
	for _, srv := range c.ntpServers {
		if t, err := c.querySNTPFn(srv); err == nil {
			if c.applyClock(t, "SNTP "+srv, false) {
				c.sntpSynced.Store(true)
				return true
			}
		}
	}
	return false
}

func cacheBustedProbeURL(raw string, nonce int64) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Set("_ts", strconv.FormatInt(nonce, 10))
	u.RawQuery = q.Encode()
	return u.String()
}

func (c *clockSyncer) syncHTTPFallback() bool {
	for _, rawURL := range c.httpProbes {
		reqURL := cacheBustedProbeURL(rawURL, c.nowFn().UnixNano())
		req, err := http.NewRequest(http.MethodHead, reqURL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Cache-Control", "no-cache, no-store, max-age=0")
		req.Header.Set("Pragma", "no-cache")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			continue
		}
		hdr := resp.Header.Get("Date")
		ageHdr := strings.TrimSpace(resp.Header.Get("Age"))
		_ = resp.Body.Close()
		if ageHdr != "" {
			if ageSec, err := strconv.Atoi(ageHdr); err == nil && ageSec > httpMaxCacheAgeSec {
				fmt.Printf("[TIME] Abaikan HTTP Date ter-cache (Age=%ds) dari %s\n", ageSec, rawURL)
				continue
			}
		}
		if hdr != "" {
			if t, err := http.ParseTime(hdr); err == nil {
				if c.applyClock(t, "HTTP "+rawURL, true) {
					return true
				}
			}
		}
	}
	return false
}

// syncOnce attempts Tier 1 SNTP first, then cache-protected monotonic HTTP Date fallback.
// Returns true if either tier synced the clock (never blocks device operation on failure).
func (c *clockSyncer) syncOnce() bool {
	if c.syncSNTPOnly() {
		return true
	}
	if c.syncHTTPFallback() {
		return true
	}
	fmt.Printf("[TIME] Peringatan: sinkronisasi jam gagal (waktu lokal saat ini: %s UTC)\n",
		c.nowFn().UTC().Format("2006-01-02 15:04:05"))
	return false
}

// startBackgroundLoop runs lightweight SNTP retries when initial SNTP did not succeed,
// then performs periodic SNTP resyncs to counter RTC drift.
func (c *clockSyncer) startBackgroundLoop(ctx context.Context, retryBase, retryMax, resyncInterval time.Duration) {
	go func() {
		failures := 0
		for {
			wait := resyncInterval
			if !c.sntpSynced.Load() {
				wait = retryBase
				for i := 0; i < failures && wait < retryMax; i++ {
					wait *= 2
				}
				if wait > retryMax {
					wait = retryMax
				}
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if c.syncSNTPOnly() {
				failures = 0
			} else if !c.sntpSynced.Load() {
				failures++
			}
		}
	}()
}

var defaultClockSyncer = newClockSyncer()

func applySystemClock(t time.Time, source string) bool {
	return defaultClockSyncer.applyClock(t, source, strings.HasPrefix(source, "HTTP "))
}

func syncClockHTTP(endpoint string) {
	_ = endpoint
	defaultClockSyncer.syncOnce()
}

func startClockSyncBackground(ctx context.Context) {
	defaultClockSyncer.startBackgroundLoop(ctx, sntpInitialRetryPeriod, sntpMaxRetryPeriod, sntpResyncPeriod)
}

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const device = "wlan0"
const readyFile = "station-ready"
const clientFile = "client-running"

type radio struct {
	dir  string
	bins map[string]string
}

func newRadio(dir string) (*radio, error) {
	r := &radio{dir: dir, bins: make(map[string]string)}
	for _, name := range []string{"ip", "iw", "wpa_supplicant", "wpa_cli", "udhcpc", "hostapd", "dnsmasq", "iptables", "ip6tables", "aplay"} {
		path, err := exec.LookPath(name)
		if (name == "iptables" || name == "ip6tables") && err != nil {
			path, err = exec.LookPath("/opt/clova-wifi/bin/" + name)
		}
		if err != nil {
			return nil, fmt.Errorf("required firmware helper missing: %s", name)
		}
		r.bins[name] = path
	}
	return r, nil
}

func (r *radio) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, r.bins[name], args...)
}

func (r *radio) call(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	if err := r.command(ctx, name, args...).Run(); err != nil {
		return fmt.Errorf("%s failed", name)
	}
	return nil
}

func (r *radio) start(ctx context.Context, name string, args ...string) (func(), *limitedDiagnostic, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := r.command(ctx, name, args...)
	// Keep the child's diagnostics for failure reporting without hiding them
	// from the supervisor log.
	diagnostic := &limitedDiagnostic{buffer: &bytes.Buffer{}}
	cmd.Stderr = io.MultiWriter(diagnostic, os.Stderr)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, diagnostic, fmt.Errorf("cannot start %s", name)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
		cancel()
		for _, reason := range []string{"cannot assign requested address", "address already in use", "permission denied", "no such device", "unknown user or group"} {
			if strings.Contains(strings.ToLower(diagnostic.String()), reason) {
				return nil, diagnostic, fmt.Errorf("%s exited during startup: %s", name, reason)
			}
		}
		return nil, diagnostic, fmt.Errorf("%s exited during startup", name)
	case <-time.After(100 * time.Millisecond):
	}
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
		}
		cancel()
	}, diagnostic, nil
}

func hostapdEnabled(dir string) bool {
	path := filepath.Join(dir, "hostapd-status")
	_ = os.Remove(path)
	defer os.Remove(path)
	conn, err := net.DialUnix("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"}, &net.UnixAddr{
		Name: filepath.Join(dir, "hostapd", device), Net: "unixgram",
	})
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Write([]byte("STATUS")); err != nil {
		return false
	}
	var status [4096]byte
	n, err := conn.Read(status[:])
	return err == nil && bytes.HasPrefix(status[:n], []byte("state=ENABLED\n"))
}

func (r *radio) resetStationMode() {
	ctx := context.Background()
	if err := r.call(ctx, "ip", "link", "set", "dev", device, "down"); err != nil {
		log.Print("Provisioning: link-down for STA recovery failed")
	}
	if err := r.call(ctx, "iw", "dev", device, "set", "type", "managed"); err != nil {
		log.Print("Provisioning: switch back to managed mode failed")
	}
	if err := r.link(ctx); err != nil {
		log.Print("Provisioning: STA link recovery failed")
	}
}

type limitedDiagnostic struct {
	buffer *bytes.Buffer
}

func (d *limitedDiagnostic) Write(p []byte) (int, error) {
	if left := 4096 - d.buffer.Len(); left > 0 {
		_, _ = d.buffer.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}

func (d *limitedDiagnostic) String() string {
	return d.buffer.String()
}

func (r *radio) isReady() bool {
	_, err := os.Stat(filepath.Join(r.dir, readyFile))
	return err == nil
}

func (r *radio) setReady(on bool) error {
	path := filepath.Join(r.dir, readyFile)
	if on {
		return os.WriteFile(path, nil, 0600)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (r *radio) awaitClient(ctx context.Context) error {
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, err := os.Stat(filepath.Join(r.dir, clientFile))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return errors.New("client did not release audio")
		case <-ticker.C:
		}
	}
}

func (r *radio) link(ctx context.Context) error {
	if _, err := net.InterfaceByName(device); err != nil {
		path := "/usr/bin/multi_wifi_load_driver"
		boot, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := exec.CommandContext(boot, path, "station", "1").Run(); err != nil {
			return errors.New("Wi-Fi driver unavailable")
		}
	}
	return r.call(ctx, "ip", "link", "set", "dev", device, "up")
}

func (r *radio) clearIPv4(ctx context.Context) error {
	if err := r.call(ctx, "ip", "-4", "route", "flush", "dev", device); err != nil {
		return err
	}
	return r.call(ctx, "ip", "-4", "addr", "flush", "dev", device)
}

func (r *radio) wpa(ctx context.Context, query string) []byte {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _ := r.command(ctx, "wpa_cli", "-p", filepath.Join(r.dir, "wpa"), "-i", device, query).Output()
	return out
}

func (r *radio) scan(ctx context.Context) []accessPoint {
	if bytes.Equal(bytes.TrimSpace(r.wpa(ctx, "scan")), []byte("OK")) {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
	return parseScan(r.wpa(ctx, "scan_results"))
}

func (r *radio) associated(ctx context.Context) string {
	var id, state string
	for _, line := range strings.Split(string(r.wpa(ctx, "status")), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "wpa_state":
			state = value
		case "id":
			id = value
		}
	}
	if state == "COMPLETED" {
		return id
	}
	return ""
}

func (r *radio) wpaState(ctx context.Context) string {
	for _, line := range strings.Split(string(r.wpa(ctx, "status")), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok && key == "wpa_state" {
			return value
		}
	}
	return "unknown"
}

// logStationFailure records why a candidate network did not come up. Without
// this the only symptom is that the AP simply reappears.
func (r *radio) logStationFailure(ctx context.Context, wpaLog *limitedDiagnostic, state string) {
	reason := strings.TrimSpace(wpaLog.String())
	if len(reason) > 600 {
		reason = reason[len(reason)-600:]
	}
	log.Printf("Provisioning: station test failed (wpa_state=%s): %s", state, strings.ReplaceAll(reason, "\n", " | "))
}

func (r *radio) hasLease(ctx context.Context) bool {
	iface, err := net.InterfaceByName(device)
	if err != nil {
		return false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err != nil || ip.To4() == nil || ip.IsLinkLocalUnicast() || ip.Equal(net.ParseIP(portalHost)) {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		route, err := r.command(ctx, "ip", "-4", "route", "show", "dev", device).Output()
		cancel()
		return err == nil && bytes.Contains(append([]byte{'\n'}, route...), []byte("\ndefault "))
	}
	return false
}

func parseScan(data []byte) []accessPoint {
	var result []accessPoint
	seen := make(map[string]bool)
	lines := bufio.NewScanner(bytes.NewReader(data))
	for lines.Scan() {
		parts := strings.SplitN(lines.Text(), "\t", 5)
		if len(parts) != 5 {
			continue
		}
		ssid := decodeSSID(parts[4])
		if ssid == "" || len(ssid) > 32 || seen[ssid] || !utf8.ValidString(ssid) {
			continue
		}
		mode := "Terbuka"
		if strings.Contains(parts[3], "WPA2") || strings.Contains(parts[3], "RSN") {
			mode = "WPA2"
		} else if strings.Contains(parts[3], "WPA") || strings.Contains(parts[3], "WEP") {
			mode = "Keamanan lain"
		}
		result = append(result, accessPoint{ssid, parts[2], mode})
		seen[ssid] = true
		if len(result) == 40 {
			break
		}
	}
	// Strongest signal first so the portal lists the nearest networks on top.
	sort.SliceStable(result, func(i, j int) bool {
		return signalDBM(result[i].DBM) > signalDBM(result[j].DBM)
	})
	return result
}

func signalDBM(text string) int {
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return -1000
	}
	return value
}

func decodeSSID(text string) string {
	var decoded strings.Builder
	for i := 0; i < len(text); i++ {
		char := text[i]
		if char == '\\' && i+1 < len(text) {
			switch text[i+1] {
			case '\\', '"':
				i++
				char = text[i]
			case 'x':
				if i+3 < len(text) {
					if value, err := strconv.ParseUint(text[i+2:i+4], 16, 8); err == nil {
						i += 3
						char = byte(value)
					}
				}
			}
		}
		decoded.WriteByte(char)
	}
	return decoded.String()
}

type endStation int

const (
	stationStopped endStation = iota
	stationProvisionAuto
	stationProvisionManual
	stationProvisionVoice
	stationProvisionVoiceSilent
	stationValidated
)

func consumeWiFiReconfigRequest(reqPath string) (triggered bool, silent bool) {
	info, err := os.Lstat(reqPath)
	if err != nil || !info.Mode().IsRegular() {
		return false, false
	}
	raw, err := os.ReadFile(reqPath)
	_ = os.Remove(reqPath)
	if err != nil {
		return false, false
	}
	return true, strings.TrimSpace(string(raw)) == "silent"
}

func (r *radio) station(ctx context.Context, legacy []byte, saved []profile, trial bool, manual <-chan struct{}) (endStation, []accessPoint, error) {
	if err := r.link(ctx); err != nil {
		return stationStopped, nil, err
	}
	info, _ := r.command(ctx, "iw", "dev", device, "info").Output()
	if bytes.Contains(info, []byte("type AP")) {
		if err := r.call(ctx, "ip", "link", "set", "dev", device, "down"); err != nil {
			return stationStopped, nil, err
		}
		if err := r.call(ctx, "iw", "dev", device, "set", "type", "managed"); err != nil {
			return stationStopped, nil, err
		}
		if err := r.link(ctx); err != nil {
			return stationStopped, nil, err
		}
	}
	if err := r.clearIPv4(ctx); err != nil {
		return stationStopped, nil, err
	}
	path := filepath.Join(r.dir, "wpa.conf")
	var config bytes.Buffer
	if err := writeSupplicant(&config, legacy, filepath.Join(r.dir, "wpa"), saved); err != nil {
		return stationStopped, nil, err
	}
	if err := os.WriteFile(path, config.Bytes(), 0600); err != nil {
		return stationStopped, nil, err
	}
	defer os.Remove(path)
	stopWPA, wpaLog, err := r.start(ctx, "wpa_supplicant", "-D", "nl80211", "-i", device, "-c", path)
	if err != nil {
		return stationStopped, nil, err
	}
	defer stopWPA()
	defer r.setReady(false)
	timeout := 60 * time.Second
	if trial {
		timeout = 35 * time.Second
	}
	disconnected := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var dhcpStop func()
	defer func() {
		if dhcpStop != nil {
			dhcpStop()
		}
	}()
	var current string
	for {
		select {
		case <-ctx.Done():
			return stationStopped, nil, ctx.Err()
		case <-manual:
			return stationProvisionManual, r.scan(ctx), nil
		case <-tick.C:
		}
		if !trial {
			if trig, silent := consumeWiFiReconfigRequest(filepath.Join(r.dir, "reconfig-request")); trig {
				if silent {
					return stationProvisionVoiceSilent, r.scan(ctx), nil
				}
				return stationProvisionVoice, r.scan(ctx), nil
			}
		}

		id := r.associated(ctx)
		if id != current {
			if dhcpStop != nil {
				dhcpStop()
				dhcpStop = nil
			}
			if err := r.clearIPv4(ctx); err != nil {
				return stationStopped, nil, err
			}
			current = id
		}
		if id != "" && dhcpStop == nil {
			dhcpStop, _, err = r.start(ctx, "udhcpc", "-f", "-i", device, "-s", "/usr/share/udhcpc/default.script")
			if err != nil {
				return stationStopped, nil, err
			}
		}
		gotLease := id != "" && r.hasLease(ctx)
		if gotLease {
			if trial {
				return stationValidated, nil, nil
			}
			disconnected = time.Time{}
			if err := r.setReady(true); err != nil {
				return stationStopped, nil, err
			}
		} else {
			if err := r.setReady(false); err != nil {
				return stationStopped, nil, err
			}
			if disconnected.IsZero() {
				disconnected = time.Now()
			}
			if time.Since(disconnected) >= timeout {
				if trial {
					r.logStationFailure(ctx, wpaLog, r.wpaState(ctx))
					return stationProvisionAuto, nil, nil
				}
				return stationProvisionAuto, r.scan(ctx), nil
			}
		}
	}
}

func (r *radio) protectAP(ctx context.Context) (func(), error) {
	type rule struct {
		bin, chain string
		args       []string
	}
	rules := []rule{
		{"iptables", "INPUT", []string{"-i", device, "-p", "udp", "--dport", "67", "-j", "ACCEPT"}},
		{"iptables", "INPUT", []string{"-i", device, "-d", portalHost, "-p", "udp", "--dport", "53", "-j", "ACCEPT"}},
		{"iptables", "INPUT", []string{"-i", device, "-d", portalHost, "-p", "tcp", "--dport", "53", "-j", "ACCEPT"}},
		{"iptables", "INPUT", []string{"-i", device, "-d", portalHost, "-p", "tcp", "--dport", "80", "-j", "ACCEPT"}},
		{"iptables", "INPUT", []string{"-i", device, "-j", "DROP"}},
		{"iptables", "FORWARD", []string{"-i", device, "-j", "DROP"}},
		{"iptables", "FORWARD", []string{"-o", device, "-j", "DROP"}},
		{"ip6tables", "INPUT", []string{"-i", device, "-j", "DROP"}},
		{"ip6tables", "FORWARD", []string{"-i", device, "-j", "DROP"}},
		{"ip6tables", "FORWARD", []string{"-o", device, "-j", "DROP"}},
	}
	var applied []rule
	clear := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			q := applied[i]
			_ = r.call(context.Background(), q.bin, append([]string{"-D", q.chain}, q.args...)...)
		}
	}
	for i := len(rules) - 1; i >= 0; i-- {
		q := rules[i]
		jump := len(q.args) - 2
		args := append([]string{}, q.args[:jump]...)
		args = append(args, "-m", "comment", "--comment", "clova-wifi-provisioning")
		q.args = append(args, q.args[jump:]...)
		if err := r.call(ctx, q.bin, append([]string{"-I", q.chain, "1"}, q.args...)...); err != nil {
			clear()
			return nil, err
		}
		applied = append(applied, q)
	}
	return clear, nil
}

type apSession struct {
	ssid string
}

func newAPSession() (apSession, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return apSession{}, err
	}
	return apSession{fmt.Sprintf("Clova-Setup-%04d", n.Int64())}, nil
}

func voiceDir() string {
	if dir := os.Getenv("CLOVA_WIFI_VOICE"); dir != "" {
		return dir
	}
	return "/opt/clova-wifi/voice"
}

// voiceArgs builds the aplay invocation for the offline prompts. They must be
// 48 kHz stereo S16_LE: that is the format the Xiaozhi client uses for the
// startup chime and the Bluetooth notifications, and plughw:0,0 does not
// resample. Prompts in any other format play at the wrong speed (16 kHz mono
// came out as a chipmunk).
func voiceArgs(clips ...string) []string {
	var paths []string
	for _, clip := range clips {
		paths = append(paths, filepath.Join(voiceDir(), clip+".wav"))
	}
	return append([]string{"-q", "-B", "100000", "-F", "20000", "-R", "1",
		"-D", "plughw:0,0", "-t", "wav", "-f", "S16_LE", "-r", "48000", "-c", "2", "--"}, paths...)
}

func wifiVoiceVolumeScale() float64 {
	vol := 50
	if raw, err := os.ReadFile("/etc/xiaozhi/volume"); err == nil {
		if v, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil {
			vol = v
		}
	}
	if vol < 20 {
		vol = 20
	}
	if vol > 100 {
		vol = 100
	}
	// Match runtime AudioMixer aiGain = (vol/100)^1.5 * 10^(-2.0/20).
	// Wi-Fi WAV assets are mastered at -22.0 LUFS (-6.0 dB below runtime -16.0 LUFS),
	// so compensate by +6.0 dB and cap at 1.0 (never amplifies or clips).
	aiGain := math.Pow(float64(vol)/100.0, 1.5) * math.Pow(10.0, -2.0/20.0)
	scale := aiGain * math.Pow(10.0, 6.0/20.0)
	if scale > 1.0 {
		scale = 1.0
	}
	if scale < 0.05 {
		scale = 0.05
	}
	return scale
}

func readWAVPCMData(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("invalid wav header")
	}
	for off := 12; off+8 <= len(b); {
		chunkID := string(b[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		dataStart := off + 8
		if chunkID == "data" {
			dataEnd := dataStart + chunkSize
			if dataEnd > len(b) {
				dataEnd = len(b)
			}
			return b[dataStart:dataEnd], nil
		}
		if chunkSize < 0 || dataStart+chunkSize > len(b) {
			break
		}
		off = dataStart + chunkSize
		if chunkSize%2 == 1 {
			off++
		}
	}
	return nil, errors.New("wav data chunk missing")
}

func scalePCM16Copy(src []byte, gain float64) []byte {
	n := len(src) &^ 1
	out := make([]byte, n)
	for i := 0; i < n; i += 2 {
		s := int16(binary.LittleEndian.Uint16(src[i : i+2]))
		v := math.Round(float64(s) * gain)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(out[i:i+2], uint16(int16(v)))
	}
	return out
}

func (r *radio) voice(ctx context.Context, clips ...string) {
	voiceCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	scale := wifiVoiceVolumeScale()
	if scale < 0.995 {
		var combined bytes.Buffer
		ok := true
		for _, clip := range clips {
			pcm, err := readWAVPCMData(filepath.Join(voiceDir(), clip+".wav"))
			if err != nil {
				ok = false
				break
			}
			combined.Write(scalePCM16Copy(pcm, scale))
		}
		if ok && combined.Len() > 0 {
			cmd := r.command(voiceCtx, "aplay", "-q", "-B", "100000", "-F", "20000", "-R", "1",
				"-D", "plughw:0,0", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "2", "-")
			cmd.Stdin = &combined
			var diagnostic bytes.Buffer
			cmd.Stderr = &limitedDiagnostic{buffer: &diagnostic}
			if err := cmd.Run(); err != nil && ctx.Err() == nil {
				log.Printf("Provisioning: audio prompt failed (%v): %s", err, strings.TrimSpace(diagnostic.String()))
			}
			return
		}
	}
	cmd := r.command(voiceCtx, "aplay", voiceArgs(clips...)...)
	var diagnostic bytes.Buffer
	cmd.Stderr = &limitedDiagnostic{buffer: &diagnostic}
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		log.Printf("Provisioning: audio prompt failed (%v): %s", err, strings.TrimSpace(diagnostic.String()))
	}
}

func blueBlink(ctx context.Context) func() {
	done := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		color := "blue"
		for {
			_ = exec.CommandContext(ctx, "/usr/local/bin/clova-led", color).Run()
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tick.C:
				if color == "blue" {
					color = "off"
				} else {
					color = "blue"
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}

func hostapdConfig(dir string, session apSession) string {
	// Open (no password) AP so the phone only has to pick the SSID.
	return fmt.Sprintf("interface=%s\ndriver=nl80211\nssid=%s\nhw_mode=g\nchannel=6\nauth_algs=1\nignore_broadcast_ssid=0\nap_isolate=1\nmax_num_sta=1\nctrl_interface=%s\n", device, session.ssid, filepath.Join(dir, "hostapd"))
}

func (r *radio) hotspot(ctx context.Context, session apSession, aps []accessPoint, announce apAnnounceMode, physicalSession bool) (credentials, error) {
	if err := r.awaitClient(ctx); err != nil {
		return credentials{}, err
	}
	if err := r.link(ctx); err != nil {
		return credentials{}, err
	}
	clear, err := r.protectAP(ctx)
	if err != nil {
		return credentials{}, errors.New("AP isolation unavailable")
	}
	defer clear()
	if err := r.clearIPv4(ctx); err != nil {
		return credentials{}, err
	}
	defer r.clearIPv4(context.Background())
	config := hostapdConfig(r.dir, session)
	configPath := filepath.Join(r.dir, "hostapd.conf")
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		return credentials{}, err
	}
	defer os.Remove(configPath)
	stopAP, _, err := r.start(ctx, "hostapd", configPath)
	if err != nil {
		return credentials{}, err
	}
	defer r.resetStationMode()
	defer stopAP()
	apReady := false
	for i := 0; i < 20; i++ {
		if hostapdEnabled(r.dir) {
			apReady = true
			break
		}
		select {
		case <-ctx.Done():
			return credentials{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if !apReady {
		return credentials{}, errors.New("hostapd did not report AP enabled")
	}
	log.Print("Provisioning: hostapd AP enabled")
	// The vendor driver can drop IPv4 addresses while changing wlan0 to AP.
	if err := r.call(ctx, "ip", "-4", "addr", "add", portalHost+"/24", "dev", device); err != nil {
		return credentials{}, err
	}
	stopDNS, _, err := r.start(ctx, "dnsmasq", "--keep-in-foreground", "--pid-file=", "--conf-file=/dev/null",
		"--interface="+device, "--bind-interfaces", "--except-interface=lo", "--listen-address="+portalHost,
		"--user=nobody", "--group=nogroup",
		"--no-resolv", "--no-hosts", "--address=/#/"+portalHost,
		"--dhcp-range=192.168.4.10,192.168.4.20,255.255.255.0,5m", "--leasefile-ro")
	if err != nil {
		return credentials{}, err
	}
	defer stopDNS()
	log.Print("Provisioning: DNS/DHCP started")
	socketConfig := net.ListenConfig{Control: func(_, _ string, conn syscall.RawConn) error {
		var socketErr error
		if err := conn.Control(func(fd uintptr) {
			socketErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, device)
		}); err != nil {
			return err
		}
		return socketErr
	}}
	listener, err := socketConfig.Listen(ctx, "tcp4", portalHost+":80")
	if err != nil {
		return credentials{}, err
	}
	descriptor, err := listener.(*net.TCPListener).File()
	listener.Close()
	if err != nil {
		return credentials{}, err
	}
	defer descriptor.Close()
	exe, err := os.Executable()
	if err != nil {
		return credentials{}, err
	}
	devID, actCode, pairPIN, tlsFP := readPortalDeviceInfo(physicalSession)
	if physicalSession && pairPIN != "" {
		// Extend an existing physical O-button PIN to 5m so it remains usable after exiting AP back to LAN.
		_ = writeVolatilePairPIN(defaultPortalPairPINPath, pairPIN, time.Now().Add(5*time.Minute))
	}
	initJSON, err := json.Marshal(portalInit{
		APs:             aps,
		Server:          readServerConfig(),
		WakeWord:        readWakeWordConfig(),
		PhysicalSession: physicalSession,
		HotspotSSID:     session.ssid,
		DeviceID:        devID,
		ActivationCode:  actCode,
		PairPIN:         pairPIN,
		TLSFingerprint:  tlsFP,
	})
	if err != nil {
		return credentials{}, err
	}
	// fd 4 lets the manager acknowledge a server-only change while the hotspot
	// stays up. The portal must never report success before the file is written.
	replyRead, replyWrite, err := os.Pipe()
	if err != nil {
		return credentials{}, err
	}
	defer replyWrite.Close()
	child := exec.CommandContext(ctx, exe, "portal")
	child.ExtraFiles = []*os.File{descriptor, replyRead}
	child.Stdin = bytes.NewReader(initJSON)
	requests, err := child.StdoutPipe()
	if err != nil {
		replyRead.Close()
		return credentials{}, err
	}
	if err := child.Start(); err != nil {
		replyRead.Close()
		return credentials{}, err
	}
	replyRead.Close()
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		var b [1]byte
		_, err := io.ReadFull(requests, b[:])
		ready <- err == nil && b[0] == 'R'
	}()
	select {
	case ok := <-ready:
		if !ok {
			return credentials{}, errors.New("portal did not acquire the listener")
		}
	case <-ctx.Done():
		return credentials{}, ctx.Err()
	case <-time.After(5 * time.Second):
		return credentials{}, errors.New("portal startup timed out")
	}
	log.Print("Provisioning: portal ready")
	stopBlink := blueBlink(ctx)
	defer stopBlink()
	audioCtx, cancelAudio := context.WithCancel(ctx)
	defer cancelAudio()
	switch announce {
	case apAnnounceStart:
		clips := []string{"start"}
		for _, digit := range strings.TrimPrefix(session.ssid, "Clova-Setup-") {
			if digit >= '0' && digit <= '9' {
				clips = append(clips, string(digit))
			}
		}
		go r.voice(audioCtx, clips...)
	case apAnnounceRetry:
		go r.voice(audioCtx, "retry")
	case apAnnounceSilent:
		// Xiaozhi TTS already spoke the Wi-Fi reconfigure confirmation; suppress redundant local voice.
	}

	decoder := json.NewDecoder(io.LimitReader(requests, 65536))
	for {
		var input credentials
		if err := decoder.Decode(&input); err != nil {
			if err := ctx.Err(); err != nil {
				return credentials{}, err
			}
			return credentials{}, errors.New("portal request channel closed")
		}
		if !input.ServerOnly && !input.WakeOnly && !input.PairPINOnly {
			if !input.Cancel && !input.valid() {
				return credentials{}, errors.New("invalid portal credentials")
			}
			return input, nil
		}
		failure := ""
		var stored portalReply
		switch {
		case input.PairPINOnly:
			if !physicalSession {
				failure = "sesi fisik diperlukan"
			} else if pin, perr := issuePhysicalPairPIN(defaultPortalPairPINPath, 5*time.Minute, time.Now()); perr != nil {
				log.Println("Provisioning: pair PIN issue failed:", perr)
				failure = perr.Error()
			} else {
				stored.PairPIN = pin
				log.Print("Provisioning: physical Android pairing PIN issued (5m volatile TTL)")
			}
		case input.ServerOnly:
			if err := writeServerConfig(input.Server); err != nil {
				log.Println("Provisioning: server configuration rejected:", err)
				failure = err.Error()
			} else {
				// A different server will not know this device, so the activation
				// code from the previous server is stale. The device identity in
				// /etc/xiaozhi is deliberately left untouched.
				_ = os.Remove("/tmp/xiaozhi-activation.json")
				// Report the value that is actually on disk now: the portal uses
				// it to prove the change reached the flash.
				stored.Server = readServerConfig()
				if input.Server == "" {
					log.Print("Provisioning: OTA server reset to the built-in default")
				} else {
					log.Print("Provisioning: OTA server set to ", input.Server)
				}
			}
		default:
			if err := writeWakeWordConfig(input.WakeWord); err != nil {
				log.Println("Provisioning: wake word rejected:", err)
				failure = err.Error()
			} else {
				// Report the model that will actually be loaded. The file stores
				// the default by not existing, so a raw read would log "" where
				// the honest answer is "alexa".
				stored.WakeWord = effectiveWakeWord(readWakeWordConfig())
				if input.WakeWord == "" {
					log.Print("Provisioning: wake word reset to the default (alexa)")
				} else {
					log.Print("Provisioning: wake word set to ", input.WakeWord)
				}
				log.Printf("Provisioning: stored wake word reads back as %q", stored.WakeWord)
			}
		}
		stored.Error = failure
		if err := json.NewEncoder(replyWrite).Encode(stored); err != nil {
			return credentials{}, errors.New("portal request channel closed")
		}
	}
}

const defaultPortalPairPINPath = "/tmp/clova-mini-media-lab/pair-pin"

func writeVolatilePairPIN(pinPath, pin string, expiresAt time.Time) error {
	if len(pin) != 6 {
		return errors.New("invalid pair PIN")
	}
	if err := os.MkdirAll(filepath.Dir(pinPath), 0o755); err != nil {
		return err
	}
	tmp := pinPath + ".tmp"
	payload := fmt.Sprintf("%s\n%d\n", pin, expiresAt.Unix())
	if err := os.WriteFile(tmp, []byte(payload), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, pinPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func issuePhysicalPairPIN(pinPath string, ttl time.Duration, now time.Time) (string, error) {
	if ttl <= 0 || ttl > 10*time.Minute {
		ttl = 5 * time.Minute
	}
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	pin := fmt.Sprintf("%06d", n.Int64()+100000)
	if err := writeVolatilePairPIN(pinPath, pin, now.Add(ttl)); err != nil {
		return "", err
	}
	return pin, nil
}

// readPortalDeviceInfo gathers non-secret local device identity and (strictly
// during an explicit physical provisioning session) active setup codes so
// offline users can read the Xiaozhi activation code or an unexpired pairing
// PIN without exposing sensitive codes on an auto-fallback/deauth open AP.
func readPortalDeviceInfo(physicalSession bool) (deviceID, activationCode, pairPIN, tlsFP string) {
	return readPortalDeviceInfoFrom(
		"/etc/xiaozhi/device_id",
		"/sys/class/net/wlan0/address",
		"/tmp/xiaozhi-activation.json",
		defaultPortalPairPINPath,
		"/etc/xiaozhi/local-api-tls.crt",
		physicalSession,
		time.Now(),
	)
}

func readPortalDeviceInfoFrom(devIDPath, macPath, actPath, pinPath, tlsPath string, physicalSession bool, now time.Time) (deviceID, activationCode, pairPIN, tlsFP string) {
	if b, err := os.ReadFile(devIDPath); err == nil {
		deviceID = strings.TrimSpace(string(b))
	}
	if deviceID == "" {
		if b, err := os.ReadFile(macPath); err == nil {
			deviceID = strings.TrimSpace(string(b))
		}
	}
	if pemBytes, err := os.ReadFile(tlsPath); err == nil {
		if blk, _ := pem.Decode(pemBytes); blk != nil && len(blk.Bytes) > 0 {
			sum := sha256.Sum256(blk.Bytes)
			tlsFP = hex.EncodeToString(sum[:8])
		}
	}
	// Never expose activation code or pairing PIN on an automatic Wi-Fi disconnect
	// fallback (which could be triggered remotely via Wi-Fi deauth).
	if !physicalSession {
		return
	}
	if b, err := os.ReadFile(actPath); err == nil {
		var act struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(b, &act) == nil {
			activationCode = strings.TrimSpace(act.Code)
		}
	}
	if info, err := os.Lstat(pinPath); err == nil && info.Mode().IsRegular() {
		if now.Sub(info.ModTime()) <= 10*time.Minute && !info.ModTime().After(now.Add(5*time.Second)) {
			if b, err := os.ReadFile(pinPath); err == nil {
				lines := strings.Split(strings.TrimSpace(string(b)), "\n")
				pin := strings.TrimSpace(lines[0])
				validTTL := len(pin) == 6
				for i := 0; validTTL && i < len(pin); i++ {
					if pin[i] < '0' || pin[i] > '9' {
						validTTL = false
					}
				}
				if len(lines) >= 2 {
					if exp, err := strconv.ParseInt(strings.TrimSpace(lines[1]), 10, 64); err != nil || now.Unix() >= exp || exp > now.Unix()+600 {
						validTTL = false
					}
				}
				if validTTL {
					pairPIN = pin
				}
			}
		}
	}
	return
}

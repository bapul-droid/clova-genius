package main

import (
	"clova-xiaozhi-v2/internal/mutegesture"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const stateDir = "/tmp/clova-wifi"
const legacyPath = "/etc/xiaozhi/wpa_clova.conf"
const savedPath = "/etc/xiaozhi/wifi-profiles.json"
const sessionDuration = 5 * time.Minute

func muteEvents(ctx context.Context, trigger chan<- struct{}) {
	active := map[string]context.CancelFunc{}
	defer func() {
		for _, cancel := range active {
			cancel()
		}
	}()
	for ctx.Err() == nil {
		seen := map[string]bool{}
		paths, _ := filepath.Glob("/sys/class/input/event*/device/name")
		for _, path := range paths {
			name, _ := os.ReadFile(path)
			switch strings.TrimSpace(string(name)) {
			case "adc_keypad", "adc_keys":
				event := filepath.Base(filepath.Dir(filepath.Dir(path)))
				device := filepath.Join("/dev/input", event)
				seen[device] = true
				if _, running := active[device]; running {
					continue
				}
				deviceCtx, cancel := context.WithCancel(ctx)
				active[device] = cancel
				go func() {
					defer cancel()
					readDevice(deviceCtx, device, trigger)
				}()
			}
		}
		for device, cancel := range active {
			if !seen[device] {
				cancel()
				delete(active, device)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// readDevice keeps a reader attached to one keypad node, reopening it if the
// driver re-registers the device.
func readDevice(ctx context.Context, device string, trigger chan<- struct{}) {
	for ctx.Err() == nil {
		input, err := os.Open(device)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		cancelRead := context.AfterFunc(ctx, func() { _ = input.Close() })
		readMute(input, trigger, mutegesture.Hold)
		cancelRead()
		_ = input.Close()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func readMute(input io.Reader, trigger chan<- struct{}, hold time.Duration) {
	var ev [24]byte
	var lock sync.Mutex
	var timer *time.Timer
	var generation uint64
	resetLocked := func() {
		generation++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
	}
	reset := func() {
		lock.Lock()
		defer lock.Unlock()
		resetLocked()
	}
	defer reset()

	var inputLost bool
	for {
		if _, err := io.ReadFull(input, ev[:]); err != nil {
			return
		}
		kind := binary.LittleEndian.Uint16(ev[16:18])
		code := binary.LittleEndian.Uint16(ev[18:20])
		val := binary.LittleEndian.Uint32(ev[20:24])
		if kind == 0 && code == 3 {
			reset()
			inputLost = true
		}
		if inputLost {
			if kind == 0 && code == 0 {
				inputLost = false
			}
			continue
		}
		if kind != 1 {
			continue
		}
		if (code != mutegesture.Key && val == 1) || (code == mutegesture.Key && val == 0) {
			reset()
			continue
		}
		if code != mutegesture.Key || val != 1 {
			continue
		}
		lock.Lock()
		if timer == nil {
			current := generation
			timer = time.AfterFunc(hold, func() {
				lock.Lock()
				defer lock.Unlock()
				if generation != current {
					return
				}
				select {
				case trigger <- struct{}{}:
				default:
				}
			})
		}
		lock.Unlock()
	}
}

type apAnnounceMode int

const (
	apAnnounceRetry apAnnounceMode = iota
	apAnnounceStart
	apAnnounceSilent
)

type wifiModes interface {
	station(context.Context, []byte, []profile, bool, <-chan struct{}) (endStation, []accessPoint, error)
	hotspot(context.Context, apSession, []accessPoint, apAnnounceMode, bool) (credentials, error)
	voice(context.Context, ...string)
}

func run(ctx context.Context, r wifiModes, manual <-chan struct{}, previousPath, profilePath string, duration time.Duration) error {
	legacy, err := os.ReadFile(previousPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	profiles, err := readProfiles(profilePath)
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		next, aps, err := r.station(ctx, legacy, profiles, false, manual)
		if err != nil {
			return err
		}
		if next != stationProvisionAuto && next != stationProvisionManual && next != stationProvisionVoice && next != stationProvisionVoiceSilent {
			return nil
		}
		// Only explicit physical Mute >= 5s unlocks sensitive PIN/activation info in portal.
		// Voice-triggered reconfigure_wifi enters non-physical AP mode (Wi-Fi setup only, 0 PIN disclosure).
		physicalSession := next == stationProvisionManual
		session, err := newAPSession()
		if err != nil {
			return err
		}
		portalCtx, cancel := context.WithTimeout(ctx, duration)
		announceMode := apAnnounceStart
		if next == stationProvisionVoiceSilent {
			announceMode = apAnnounceSilent
		}
		for portalCtx.Err() == nil {
			input, err := r.hotspot(portalCtx, session, aps, announceMode, physicalSession)
			if err != nil {
				if portalCtx.Err() == nil {
					log.Println("Wi-Fi provisioning unavailable:", err)
					select {
					case <-ctx.Done():
					case <-time.After(10 * time.Second):
					}
				} else {
					log.Println("Wi-Fi provisioning session closed early:", err)
				}
				break
			}
			log.Printf("Provisioning: portal request (ssid=%q open=%t cancel=%t)", input.SSID, input.Open, input.Cancel)
			if input.Cancel {
				r.voice(ctx, "cancel")
				break
			}

			p := encodeProfile(input)
			r.voice(portalCtx, "testing")
			valid, _, testErr := r.station(portalCtx, nil, []profile{p}, true, nil)
			if valid == stationValidated && testErr == nil {
				newProfiles, err := saveProfile(profilePath, profiles, p)
				if err == nil {
					profiles = newProfiles
					r.voice(ctx, "saved")
					break
				}
				log.Println("Wi-Fi profile could not be saved")
			} else {
				log.Println("Wi-Fi candidate did not obtain a connection")
			}
			// Keep this session and its AP key so the phone can reconnect to correct the entry.
			announceMode = apAnnounceRetry
		}
		timedOut := errors.Is(portalCtx.Err(), context.DeadlineExceeded)
		cancel()
		log.Printf("Provisioning: session closed (timed out=%t)", timedOut)
		if timedOut && ctx.Err() == nil {
			r.voice(ctx, "timeout")
		}
		// A press made while provisioning was already active must not reopen it.
		select {
		case <-manual:
		default:
		}
	}
	return nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "portal" {
		if err := servePortal(); err != nil {
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		<-ctx.Done()
		log.Println("Wi-Fi manager stopping:", ctx.Err())
	}()
	r, err := newRadio(stateDir)
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "check" {
		for _, bin := range []string{"iptables", "ip6tables"} {
			if err := r.call(ctx, bin, "-S"); err != nil {
				log.Fatal(err)
			}
		}
		requiredClips := []string{
			"start", "retry", "testing", "saved", "timeout", "cancel",
			"0", "1", "2", "3", "4", "5", "6", "7", "8", "9",
		}
		for _, clip := range requiredClips {
			path := filepath.Join(voiceDir(), clip+".wav")
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() <= 44 {
				log.Fatal("required offline voice clip missing: ", clip)
			}
			format, err := readWavFormat(path)
			if err != nil {
				log.Fatal("unreadable voice clip ", clip, ": ", err)
			}
			if !format.playable() {
				log.Fatalf("voice clip %s is not 48 kHz stereo 16-bit PCM (rate=%d channels=%d bits=%d)",
					clip, format.rate, format.channels, format.bits)
			}
		}
		return
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		log.Fatal(err)
	}
	defer r.setReady(false)
	manual := make(chan struct{}, 1)
	go muteEvents(ctx, manual)
	if err := run(ctx, r, manual, legacyPath, savedPath, sessionDuration); err != nil && ctx.Err() == nil {
		log.Println("Wi-Fi manager stopped:", err)
		os.Exit(1)
	}
}

// pcmfill: sit between the clova client and aplay and keep ALSA fed.
//
// The clova client writes raw S16LE PCM to aplay's stdin in real time. When the
// AI voice stream arrives late (Wi-Fi / server jitter) the ALSA ring buffer runs
// dry and the speaker clicks ("kresek"). pcmfill estimates how much audio is
// still queued and, when it drops below a low-water mark, inserts digital
// silence on frame boundaries so the device never underruns. Real audio is
// always forwarded immediately and unchanged.
//
// Usage: pcmfill <command> [args...]      (normally: the real aplay invocation)
// Env: PCMFILL_BPS=192000 PCMFILL_START_MS=40 PCMFILL_BUFFER_MS=200
// PCMFILL_LOW_MS=20 PCMFILL_TARGET_MS=50 PCMFILL_MAXFILL_MS=1000
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const frame = 4 // S16LE stereo

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: pcmfill <command> [args...]")
		os.Exit(2)
	}
	bps := envInt("PCMFILL_BPS", 192000)
	ms := func(n int) int64 { return int64(n) * int64(bps) / 1000 / frame * frame }
	startB := ms(envInt("PCMFILL_START_MS", 40))
	bufB := ms(envInt("PCMFILL_BUFFER_MS", 200))
	lowB := ms(envInt("PCMFILL_LOW_MS", 20))
	targetB := ms(envInt("PCMFILL_TARGET_MS", 50))
	maxFillB := ms(envInt("PCMFILL_MAXFILL_MS", 1000))
	if targetB < startB+frame {
		targetB = startB + frame*48 // must re-reach the start threshold after a real xrun
	}

	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // die with us (client FlushHardware kills us)
	sink, err := cmd.StdinPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pcmfill:", err)
		os.Exit(1)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "pcmfill:", err)
		os.Exit(1)
	}
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		s := <-sigs
		_ = cmd.Process.Signal(s)
		os.Exit(1)
	}()

	chunks := make(chan []byte, 256)
	go func() {
		buf := make([]byte, 7680)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				c := make([]byte, n)
				copy(c, buf[:n])
				chunks <- c
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()

	var (
		written   int64     // bytes handed to aplay (real + silence)
		realMod   int64     // real bytes modulo frame (only fill on frame boundaries)
		playStart time.Time // estimated moment the device started consuming
		fillRun   int64     // consecutive silence bytes since last real data
		fills     int
		filledB   int64
		zeros     = make([]byte, bufB+frame)
		tick      = time.NewTicker(5 * time.Millisecond)
	)
	defer tick.Stop()

	level := func(now time.Time) int64 {
		if playStart.IsZero() {
			return written
		}
		return written - int64(now.Sub(playStart).Seconds()*float64(bps))
	}
	write := func(b []byte) bool {
		t0 := time.Now()
		if _, err := sink.Write(b); err != nil {
			return false
		}
		written += int64(len(b))
		now := time.Now()
		if playStart.IsZero() && written >= startB {
			playStart = now
		}
		// A slow write means the device buffer is full: re-anchor the estimate.
		if !playStart.IsZero() && now.Sub(t0) > 10*time.Millisecond {
			playStart = now.Add(-time.Duration(float64(written-bufB) / float64(bps) * float64(time.Second)))
		}
		return true
	}

loop:
	for {
		select {
		case c, ok := <-chunks:
			if !ok {
				break loop
			}
			if !write(c) {
				break loop
			}
			realMod = (realMod + int64(len(c))) % frame
			fillRun = 0
		case now := <-tick.C:
			if playStart.IsZero() || realMod != 0 || fillRun >= maxFillB {
				continue
			}
			lv := level(now)
			if lv >= lowB {
				continue
			}
			if lv < 0 { // device most likely ran dry already: restart estimate from empty
				playStart = time.Time{}
				written = 0
				lv = 0
			}
			z := (targetB - lv) / frame * frame
			if z > int64(len(zeros)) {
				z = int64(len(zeros)) / frame * frame
			}
			if z <= 0 {
				continue
			}
			if !write(zeros[:z]) {
				break loop
			}
			fillRun += z
			fills++
			filledB += z
		}
	}
	_ = sink.Close()
	err = cmd.Wait()
	if fills > 0 {
		fmt.Fprintf(os.Stderr, "pcmfill: filled %d gaps, %d ms of silence\n", fills, filledB*1000/int64(bps))
	}
	if ee, ok := err.(*exec.ExitError); ok {
		os.Exit(ee.ExitCode())
	}
}

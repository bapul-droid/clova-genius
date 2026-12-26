package main

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultThinkingChimeDelay = 1350 * time.Millisecond // 1.2s?1.5s window
	minThinkingChimeDelay     = 500 * time.Millisecond
	maxThinkingChimeDelay     = 5000 * time.Millisecond
)

// thinkingChimePCM generates a gentle, low-volume 180ms two-note chime (48kHz stereo S16_LE).
func thinkingChimePCM() []byte {
	return genTone48kStereo([]float64{523.25, 659.25}, 90, 0.08)
}

func resolveThinkingChimeSettings(cfg *ClovaConfig) (bool, time.Duration) {
	enabled := true
	delay := defaultThinkingChimeDelay
	if cfg != nil {
		if cfg.ThinkingChime != nil {
			enabled = *cfg.ThinkingChime
		}
		if cfg.ThinkingChimeDelayMs > 0 {
			d := time.Duration(cfg.ThinkingChimeDelayMs) * time.Millisecond
			if d < minThinkingChimeDelay {
				d = minThinkingChimeDelay
			} else if d > maxThinkingChimeDelay {
				d = maxThinkingChimeDelay
			}
			delay = d
		}
	}
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("THINKING_CHIME"))); env != "" {
		switch env {
		case "0", "false", "off", "no":
			enabled = false
		case "1", "true", "on", "yes":
			enabled = true
		}
	}
	if envMs := strings.TrimSpace(os.Getenv("THINKING_CHIME_DELAY_MS")); envMs != "" {
		if v, err := strconv.Atoi(envMs); err == nil && v > 0 {
			d := time.Duration(v) * time.Millisecond
			if d >= minThinkingChimeDelay && d <= maxThinkingChimeDelay {
				delay = d
			}
		}
	}
	return enabled, delay
}

// thinkingChimeController schedules a single soft thinking chime while AI is processing
// a valid user utterance (>1.2-1.5s) and cancels immediately on TTS start or abort.
type thinkingChimeController struct {
	mu      sync.Mutex
	timer   *time.Timer
	gen     uint64
	played  atomic.Int64
	enabled atomic.Bool
	delayNs atomic.Int64
	pcm     []byte
}

func newThinkingChimeController(enabled bool, delay time.Duration) *thinkingChimeController {
	if delay < minThinkingChimeDelay || delay > maxThinkingChimeDelay {
		delay = defaultThinkingChimeDelay
	}
	c := &thinkingChimeController{
		pcm: thinkingChimePCM(),
	}
	c.enabled.Store(enabled)
	c.delayNs.Store(int64(delay))
	return c
}

func (c *thinkingChimeController) SetEnabled(enabled bool) {
	c.enabled.Store(enabled)
	if !enabled {
		c.Cancel()
	}
}

func (c *thinkingChimeController) Schedule(shouldPlay func() bool, playFn func(pcm []byte)) {
	if c == nil || !c.enabled.Load() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.gen++
	myGen := c.gen
	delay := time.Duration(c.delayNs.Load())
	c.timer = time.AfterFunc(delay, func() {
		c.mu.Lock()
		active := (c.gen == myGen) && c.enabled.Load()
		c.timer = nil
		c.mu.Unlock()
		if !active {
			return
		}
		if shouldPlay != nil && !shouldPlay() {
			return
		}
		if playFn != nil && len(c.pcm) > 0 {
			c.played.Add(1)
			playFn(c.pcm)
		}
	})
}

func (c *thinkingChimeController) Cancel() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

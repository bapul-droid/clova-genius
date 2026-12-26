package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultAudioStateNANDPath = "/etc/xiaozhi/audio-state.json"
	defaultAudioStateRAMPath  = "/tmp/clova-mini-media-lab/audio-state.json"
	nandPersistDebounce       = 3 * time.Second
)

// detectRAMOnlyMode returns true when running in explicit RAM-only LAB mode
// (CLOVA_RAM_ONLY=1 or tmpfs sentinel /tmp/clova-mini-media-lab/ram-only.flag).
// Production Stage 7 Hybrid firmware defaults to false (atomic debounced NAND persistence).
func detectRAMOnlyMode() bool {
	if _, err := os.Stat("/tmp/clova-mini-media-lab/ram-only.flag"); err == nil {
		return true
	}
	if _, err := os.Stat("/tmp/clova-v150-ram/ram-only.flag"); err == nil {
		return true
	}
	v := strings.TrimSpace(os.Getenv("CLOVA_RAM_ONLY"))
	if v == "1" || strings.EqualFold(v, "true") {
		return true
	}
	v2 := strings.TrimSpace(os.Getenv("CLOVA_LAB_RAM_ONLY"))
	return v2 == "1" || strings.EqualFold(v2, "true")
}

func resolveAudioStatePath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_AUDIO_STATE_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultAudioStateRAMPath
	}
	return defaultAudioStateNANDPath
}

// writeFileAtomicSync performs a power-loss-safe UBIFS/POSIX atomic write:
// write temp -> fsync -> close -> rename -> dir fsync.
func writeFileAtomicSync(path string, data []byte, perm os.FileMode) error {
	if path == "" {
		return nil
	}
	if labRAMOnly && !strings.HasPrefix(path, "/tmp/") {
		return fmt.Errorf("RAM-only guard menolak tulis di luar /tmp: %s", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if df, derr := os.Open(dir); derr == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}

// DebouncedAtomicWriter minimizes NAND flash wear by:
//  1. Content-hash deduplicating writes (0 writes when payload bytes are unchanged).
//  2. Coalescing rapid updates (e.g. EQ/gain slider drags) into 1 atomic fsync+rename after debounce.
//  3. Supporting immediate Flush() on clean shutdown (SIGTERM/SIGINT) or security-critical changes.
type DebouncedAtomicWriter struct {
	mu           sync.Mutex
	path         string
	perm         os.FileMode
	debounce     time.Duration
	lastHash     string
	pendingBytes []byte
	dirty        bool
	timer        *time.Timer
	writeCount   atomic.Int64
	skipCount    atomic.Int64
}

func NewDebouncedAtomicWriter(path string, perm os.FileMode, debounce time.Duration) *DebouncedAtomicWriter {
	w := &DebouncedAtomicWriter{
		path:     path,
		perm:     perm,
		debounce: debounce,
	}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
			sum := sha256.Sum256(raw)
			w.lastHash = hex.EncodeToString(sum[:])
		}
	}
	return w
}

func (w *DebouncedAtomicWriter) Schedule(data []byte) {
	if w == nil || w.path == "" {
		return
	}
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])

	w.mu.Lock()
	defer w.mu.Unlock()
	if h == w.lastHash && !w.dirty {
		w.skipCount.Add(1)
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	w.pendingBytes = cp
	w.dirty = true
	if w.debounce <= 0 {
		w.flushLocked()
		return
	}
	if w.timer != nil {
		w.timer.Reset(w.debounce)
	} else {
		w.timer = time.AfterFunc(w.debounce, func() {
			w.Flush()
		})
	}
}

func (w *DebouncedAtomicWriter) WriteImmediate(data []byte) error {
	if w == nil || w.path == "" {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	w.pendingBytes = cp
	w.dirty = true
	return w.flushLocked()
}

func (w *DebouncedAtomicWriter) Flush() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.flushLocked()
}

func (w *DebouncedAtomicWriter) flushLocked() error {
	if !w.dirty || len(w.pendingBytes) == 0 {
		return nil
	}
	sum := sha256.Sum256(w.pendingBytes)
	h := hex.EncodeToString(sum[:])
	if h == w.lastHash {
		w.dirty = false
		w.pendingBytes = nil
		w.skipCount.Add(1)
		return nil
	}
	if err := writeFileAtomicSync(w.path, w.pendingBytes, w.perm); err != nil {
		fmt.Printf("[NAND-PERSIST] Gagal tulis atomik %s: %v\n", w.path, err)
		return err
	}
	w.lastHash = h
	w.dirty = false
	w.pendingBytes = nil
	w.writeCount.Add(1)
	return nil
}

func (w *DebouncedAtomicWriter) Stats() map[string]any {
	if w == nil {
		return map[string]any{}
	}
	return map[string]any{
		"path":        w.path,
		"writes":      w.writeCount.Load(),
		"dedup_skips": w.skipCount.Load(),
	}
}

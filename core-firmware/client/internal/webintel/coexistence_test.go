package webintel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Exact 7 device MCP tools from frozen Public RC8 (clova-genius/core-firmware/client/device_mcp.go).
var publicRC8DeviceTools = []string{
	"self.audio_speaker.set_volume",
	"self.audio_speaker.adjust_volume",
	"self.bluetooth.set_mode",
	"self.media.pause",
	"self.media.resume",
	"self.media.stop",
	"self.get_device_status",
}

// Exact 17 device MCP tools from frozen Hybrid v1.3.1 (9b37faa).
var hybridV131DeviceTools = []string{
	"self.audio_speaker.set_volume",
	"self.audio_speaker.adjust_volume",
	"self.bluetooth.set_mode",
	"self.media.play_youtube",
	"self.media.play_radio",
	"self.audio_eq.set",
	"self.audio_eq.get",
	"self.media.pause",
	"self.media.resume",
	"self.media.stop",
	"self.media.next",
	"self.media.previous",
	"self.media.set_mode",
	"self.media.favorite",
	"self.media.playlist",
	"self.media.queue_add",
	"self.get_device_status",
}

// Exact 60 live Genius Rust external MCP tools verified from ASUS genius-bridge-stdio (2026-12-21).
var liveGeniusExternalTools = []string{
	"alarm.cancel", "alarm.create", "alarm.list", "calculator.calculate", "currency.convert",
	"device.command", "device.list", "device.status", "earthquake.latest", "ews.weather_active",
	"kb.collections", "kb.documents", "kb.search", "knowledge.deep_search", "knowledge.deep_search_result",
	"knowledge.search", "media.next", "media.pause", "media.play_url", "media.resume",
	"media.status", "media.stop", "memory.cari", "memory.ingat", "music.play",
	"music.play_playlist", "music.search", "news.indonesia", "news.search", "operator.diagnose",
	"pc.open_app", "pc.restart", "pc.shutdown", "pc.sleep", "pc.status",
	"pc.wake", "playlist.add", "playlist.create", "playlist.delete", "playlist.list",
	"playlist.play", "quran.play", "quran.play_ayah", "quran.play_juz", "quran.radio",
	"quran.reciter_list", "quran.repeat", "quran.set_reciter", "radio.play", "radio.search",
	"smart_home.list", "smart_home.set", "smart_home.status", "time.difference", "time.now",
	"unit.convert", "vision.explain", "vision.search", "weather.forecast", "weather.location_resolve",
}

func mergeToolRegistry(deviceBase []string, web *Adapter, external []string) (all []string, duplicates []string) {
	seen := make(map[string]bool)
	add := func(name string) {
		if seen[name] {
			duplicates = append(duplicates, name)
		}
		seen[name] = true
		all = append(all, name)
	}
	for _, n := range deviceBase {
		add(n)
	}
	for _, t := range web.Tools() {
		add(t["name"].(string))
	}
	for _, n := range external {
		add(n)
	}
	return all, duplicates
}

// TestCoexistenceScenarios1To4 verifies all 4 required coexistence topologies
// for BOTH Public RC8.1 and Hybrid v1.4.0 targets.
func TestCoexistenceScenarios1To4(t *testing.T) {
	enabled := New(Config{Enabled: true})
	disabled := New(Config{Enabled: false})

	externalNoWeb := []string{"smart_home.list", "smart_home.status", "smart_home.set"}

	tests := []struct {
		name           string
		deviceBase     []string
		adapter        *Adapter
		external       []string
		wantTotal      int
		wantWebVisible bool
	}{
		// Scenario 1: Tanpa external MCP (standalone only)
		{"S1_RC8.1_StandaloneOnly", publicRC8DeviceTools, enabled, nil, 9, true},
		{"S1_Hybrid_StandaloneOnly", hybridV131DeviceTools, enabled, nil, 19, true},

		// Scenario 2: External MCP aktif tanpa web search (e.g. Smart Home only)
		{"S2_RC8.1_ExternalNoWeb", publicRC8DeviceTools, enabled, externalNoWeb, 12, true},
		{"S2_Hybrid_ExternalNoWeb", hybridV131DeviceTools, enabled, externalNoWeb, 22, true},

		// Scenario 3: External MCP aktif DENGAN web search (Genius 60 tools)
		{"S3_RC8.1_ExternalWithGeniusWeb", publicRC8DeviceTools, enabled, liveGeniusExternalTools, 69, true},
		{"S3_Hybrid_ExternalWithGeniusWeb", hybridV131DeviceTools, enabled, liveGeniusExternalTools, 79, true},

		// Scenario 4: Device web disabled (toggle off)
		{"S4_RC8.1_WebDisabled_WithGenius", publicRC8DeviceTools, disabled, liveGeniusExternalTools, 67, false},
		{"S4_Hybrid_WebDisabled_WithGenius", hybridV131DeviceTools, disabled, liveGeniusExternalTools, 77, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			all, dups := mergeToolRegistry(tc.deviceBase, tc.adapter, tc.external)
			if len(dups) != 0 {
				t.Fatalf("unexpected duplicate tool names: %v", dups)
			}
			if len(all) != tc.wantTotal {
				t.Fatalf("merged tool count = %d, want %d", len(all), tc.wantTotal)
			}
			hasSearch, hasRead := false, false
			for _, name := range all {
				if name == ToolWebSearch {
					hasSearch = true
				}
				if name == ToolWebRead {
					hasRead = true
				}
			}
			if hasSearch != tc.wantWebVisible || hasRead != tc.wantWebVisible {
				t.Fatalf("web tool visibility search=%v read=%v, want %v", hasSearch, hasRead, tc.wantWebVisible)
			}
		})
	}

	// Verify strict namespace separation: all web tools under self.web.*, no Genius tool starts with self.
	for _, tool := range enabled.Tools() {
		name := tool["name"].(string)
		if !strings.HasPrefix(name, "self.web.") {
			t.Fatalf("web tool %q must use self.web.* namespace", name)
		}
		desc := strings.ToUpper(tool["description"].(string))
		if strings.Contains(desc, "WAJIB") || strings.Contains(desc, "USE THIS FIRST") {
			t.Fatalf("tool %q description must remain coexistence-neutral, got: %s", name, desc)
		}
	}
	for _, ext := range liveGeniusExternalTools {
		if strings.HasPrefix(ext, "self.") {
			t.Fatalf("unexpected self.* prefix in external Genius tool %q", ext)
		}
	}
}

// TestScenario4DisabledToggleNeverSpawnsBinary proves that toggling web_intel_enabled=false
// hides tools from discovery AND rejects any stale/direct tools/call cleanly.
func TestScenario4DisabledToggleNeverSpawnsBinary(t *testing.T) {
	var calls atomic.Int32
	a := New(Config{Enabled: false})
	a.runner = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		calls.Add(1)
		return []byte(`{"ok":true}`), nil, nil
	}

	if got := a.Tools(); len(got) != 0 {
		t.Fatalf("disabled adapter must expose 0 tools, got %d", len(got))
	}
	for _, name := range []string{ToolWebSearch, ToolWebRead} {
		res := a.HandleCall(context.Background(), name, map[string]any{"query": "tembiluk", "url": "https://id.wikipedia.org/wiki/Tambelo"})
		if res["ok"] != false || res["error_code"] != "WEB_INTEL_DISABLED" || res["retryable"] != false {
			t.Fatalf("unexpected disabled response for %s: %+v", name, res)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("disabled adapter spawned binary %d times, want 0", calls.Load())
	}
}

// TestDoubleCallSingleFlightAndDedup proves concurrent and back-to-back identical LLM
// calls coalesce into a single subprocess execution.
func TestDoubleCallSingleFlightAndDedup(t *testing.T) {
	var runs atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	a := New(Config{Enabled: true, DedupWindowSec: 15})
	a.memAvail = func() (int64, error) { return 64000, nil }
	a.runner = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		runs.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return []byte(`{"ok":true,"count":2,"results":[{"title":"Tambelo"}],"untrusted_web_content":true}`), nil, nil
	}

	var wg sync.WaitGroup
	var res1, res2 map[string]any
	wg.Add(2)
	go func() {
		defer wg.Done()
		res1 = a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "tembiluk shipworm"})
	}()
	<-started
	go func() {
		defer wg.Done()
		res2 = a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "  TEMBILUK shipworm "})
	}()
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	if runs.Load() != 1 {
		t.Fatalf("concurrent duplicate calls ran binary %d times, want 1", runs.Load())
	}
	if res1["ok"] != true || res2["ok"] != true {
		t.Fatalf("expected both callers ok=true, got res1=%v res2=%v", res1, res2)
	}
	if res2["deduplicated"] != true {
		t.Fatalf("expected second concurrent caller marked deduplicated=true, got %v", res2)
	}

	// Sequential repeat within TTL must also hit dedup cache without spawning binary.
	res3 := a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "tembiluk shipworm"})
	if runs.Load() != 1 || res3["deduplicated"] != true {
		t.Fatalf("sequential repeat within TTL spawned binary (%d) or missed cache: %v", runs.Load(), res3)
	}
}

// TestGracefulErrorsAndFallbackContracts verifies structured non-retryable errors on
// timeout, low RAM, missing binary, and SSRF blocks so cloud LLM can fall back cleanly.
func TestGracefulErrorsAndFallbackContracts(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		a := New(Config{Enabled: true, TimeoutMs: 100})
		a.memAvail = func() (int64, error) { return 64000, nil }
		a.runner = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
			<-ctx.Done()
			return nil, nil, ctx.Err()
		}
		res := a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "slow query"})
		if res["ok"] != false || res["error_code"] != "TIMEOUT" || res["retryable"] != false {
			t.Fatalf("unexpected timeout payload: %+v", res)
		}
	})

	t.Run("low_memory", func(t *testing.T) {
		a := New(Config{Enabled: true, MemFloorKB: 16384})
		a.memAvail = func() (int64, error) { return 9000, nil }
		res := a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "tembiluk"})
		if res["ok"] != false || res["error_code"] != "LOW_MEMORY" {
			t.Fatalf("unexpected low-memory payload: %+v", res)
		}
	})

	t.Run("binary_missing", func(t *testing.T) {
		a := New(Config{Enabled: true, BinaryPath: "/nonexistent/clova-web-rust"})
		a.memAvail = func() (int64, error) { return 64000, nil }
		res := a.HandleCall(context.Background(), ToolWebSearch, map[string]any{"query": "tembiluk"})
		if res["ok"] != false || res["error_code"] != "BINARY_MISSING" {
			t.Fatalf("unexpected binary-missing payload: %+v", res)
		}
	})

	t.Run("ssrf_blocked_real_binary", func(t *testing.T) {
		bin := filepath.Join("..", "..", "bin", "clova-web-rust-x86_64")
		if _, err := os.Stat(bin); errors.Is(err, os.ErrNotExist) {
			t.Skip("host binary not built yet")
		}
		a := New(Config{Enabled: true, BinaryPath: bin, TimeoutMs: 4000})
		a.memAvail = func() (int64, error) { return 64000, nil }
		res := a.HandleCall(context.Background(), ToolWebRead, map[string]any{"url": "https://127.0.0.1/"})
		if res["ok"] != false || res["error_code"] != "SSRF_BLOCKED" {
			t.Fatalf("expected real binary SSRF_BLOCKED, got %+v", res)
		}
	})
}

// TestPublicRC81HygieneNoPrivateHybridLeakage guarantees zero Hybrid-private code,
// identifiers, LAN IPs, or personal paths exist in the reusable Rust or Go sources.
func TestPublicRC81HygieneNoPrivateHybridLeakage(t *testing.T) {
	forbidden := []string{
		"18443",
		"CLOVA_DISCOVER_V1",
		"hybrid-stage7",
		"clova-v131",
		"clova-yt-rust",
		"clova_bt_eq",
		"audio_eq",
		"192.168.1.31",
		"192.168.1.89",
		"d4:12:43",
		"/home/minji",
		"genius-rust",
	}

	dirs := []string{"."}
	if st, err := os.Stat(filepath.Join("..", "..", "src")); err == nil && st.IsDir() {
		dirs = append([]string{filepath.Join("..", "..", "src")}, dirs...)
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("readdir %s: %v", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			// Skip this test file itself (which contains the forbidden list literals).
			if e.Name() == "coexistence_test.go" {
				continue
			}
			if !strings.HasSuffix(e.Name(), ".rs") && !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			text := string(raw)
			for _, bad := range forbidden {
				if strings.Contains(text, bad) {
					t.Errorf("HYGIENE FAIL: reusable source %s contains forbidden Hybrid/private token %q", p, bad)
				}
			}
		}
	}

	// Ensure Tools() JSON matches clova-web-rust mcp-schema names & stays compact (<1500 B).
	a := New(Config{Enabled: true})
	b, err := json.Marshal(a.Tools())
	if err != nil {
		t.Fatalf("marshal tools: %v", err)
	}
	if len(b) >= 1500 {
		t.Fatalf("webintel MCP tools schema too large: %d B", len(b))
	}
}

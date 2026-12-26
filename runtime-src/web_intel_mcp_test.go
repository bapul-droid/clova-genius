package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clova-xiaozhi-v2/internal/webintel"
	"github.com/gorilla/websocket"
)

func setupLoopbackMCPWS(t *testing.T, app *ClovaApp) (readReply func() map[string]any, cleanup func()) {
	t.Helper()
	upgrader := websocket.Upgrader{}
	replies := make(chan map[string]any, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(data, &msg) == nil {
				replies <- msg
			}
		}
	}))
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		srv.Close()
		t.Fatalf("dial loopback ws: %v", err)
	}
	app.wsConn = c
	app.wsConnected.Store(true)
	return func() map[string]any {
			return <-replies
		}, func() {
			_ = c.Close()
			srv.Close()
		}
}

func TestHybridV140DeviceMCPWebIntelDiscoveryAndInvocation(t *testing.T) {
	bin := filepath.Join("..", "bin", "clova-web-rust-x86_64")
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("missing host clova-web-rust-x86_64 at %s: %v", bin, err)
	}
	ca := strings.TrimSpace(os.Getenv("CLOVA_CA_BUNDLE"))
	if ca == "" {
		for _, cand := range []string{
			filepath.Join("..", "installer", "firmware", "hybrid-stage7", "ca-certificates.crt"),
			"/etc/ssl/certs/ca-certificates.crt",
		} {
			if _, err := os.Stat(cand); err == nil {
				ca = cand
				break
			}
		}
	}

	// 1. Toggle disabled -> 26 tools (17 v1.4.0 + 7 v1.5.0 + 1 v1.5.1 quran radio + 1 v1.5.1 reconfigure_wifi), direct call returns WEB_INTEL_DISABLED
	appOff := &ClovaApp{
		webIntel: webintel.New(webintel.Config{Enabled: false, BinaryPath: bin, CAFile: ca}),
	}
	readOff, cleanOff := setupLoopbackMCPWS(t, appOff)
	defer cleanOff()

	appOff.handleDeviceMCP(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
	replyOff := readOff()
	toolsOff := replyOff["payload"].(map[string]any)["result"].(map[string]any)["tools"].([]any)
	if len(toolsOff) != 26 {
		t.Fatalf("disabled tools/list count = %d, want 26", len(toolsOff))
	}

	appOff.handleDeviceMCP(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "self.web.search", "arguments": map[string]any{"query": "apa itu tembiluk"}},
	})
	callOff := readOff()
	textOff := callOff["payload"].(map[string]any)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(textOff, `"WEB_INTEL_DISABLED"`) {
		t.Fatalf("expected WEB_INTEL_DISABLED when toggle off, got: %s", textOff)
	}

	// 2. Toggle enabled -> 28 tools (26 + self.web.search + self.web.read)
	appOn := &ClovaApp{
		webIntel: webintel.New(webintel.Config{Enabled: true, BinaryPath: bin, CAFile: ca, TimeoutMs: 8000}),
	}
	readOn, cleanOn := setupLoopbackMCPWS(t, appOn)
	defer cleanOn()

	appOn.handleDeviceMCP(map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/list", "params": map[string]any{}})
	replyOn := readOn()
	toolsOn := replyOn["payload"].(map[string]any)["result"].(map[string]any)["tools"].([]any)
	if len(toolsOn) != 28 {
		t.Fatalf("enabled tools/list count = %d, want 28", len(toolsOn))
	}

	// 3. Real binary SSRF block through full JSON-RPC 2.0 handleDeviceMCP path
	appOn.handleDeviceMCP(map[string]any{
		"jsonrpc": "2.0", "id": 11, "method": "tools/call",
		"params": map[string]any{"name": "self.web.read", "arguments": map[string]any{"url": "https://127.0.0.1/"}},
	})
	callSSRF := readOn()
	textSSRF := callSSRF["payload"].(map[string]any)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(textSSRF, `"SSRF_BLOCKED"`) {
		t.Fatalf("expected SSRF_BLOCKED via handleDeviceMCP, got: %s", textSSRF)
	}

	// 4. Optional live HTTPS MCP tool invocation proof (when CLOVA_WEB_LIVE_TEST=1)
	if os.Getenv("CLOVA_WEB_LIVE_TEST") == "1" {
		appOn.handleDeviceMCP(map[string]any{
			"jsonrpc": "2.0", "id": 12, "method": "tools/call",
			"params": map[string]any{"name": "self.web.search", "arguments": map[string]any{"query": "apa itu tembiluk", "max_results": 4}},
		})
		callLive := readOn()
		textLive := callLive["payload"].(map[string]any)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(textLive, `"ok":true`) || !strings.Contains(textLive, `"device_standalone"`) || !strings.Contains(strings.ToLower(textLive), "tembiluk") {
			t.Fatalf("live MCP self.web.search failed verification: %s", textLive)
		}
		t.Logf("LIVE MCP tools/call self.web.search bytes=%d sample=%s", len(textLive), textLive[:min(len(textLive), 320)])

		appOn.handleDeviceMCP(map[string]any{
			"jsonrpc": "2.0", "id": 13, "method": "tools/call",
			"params": map[string]any{"name": "self.web.read", "arguments": map[string]any{"url": "https://id.wikipedia.org/wiki/Tambelo", "max_chars": 1500}},
		})
		callRead := readOn()
		textRead := callRead["payload"].(map[string]any)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(textRead, `"ok":true`) || !strings.Contains(textRead, "Bactronophorus") {
			t.Fatalf("live MCP self.web.read failed verification: %s", textRead)
		}
		t.Logf("LIVE MCP tools/call self.web.read bytes=%d sample=%s", len(textRead), textRead[:min(len(textRead), 320)])
	}
}

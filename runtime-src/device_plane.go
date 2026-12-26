package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Optional Device Plane client (disabled by default in Clova Xiaozhi Edition v1.0).
// Connects ONLY when device_plane_ws_url is explicitly configured in /etc/xiaozhi/config.json
// or via CLOVA_DEVICE_PLANE_WS_URL / GENIUS_DEVICE_WS_URL environment variables.
const defaultDevicePlaneWS = ""

type GeniusPlaneClient struct {
	app      *ClovaApp
	wsURL    string // dialed verbatim; a legacy server reads its token from the query
	logURL   string // scheme://host/path only — safe to print
	token    string // sent as "Authorization: Bearer", never printed
	deviceID string
	name     string

	mu      sync.Mutex
	conn    *websocket.Conn
	writeMu    sync.Mutex
	connected  atomic.Bool
	reconnects atomic.Int64
}

func NewGeniusPlaneClient(app *ClovaApp, cfg *ClovaConfig) *GeniusPlaneClient {
	u := strings.TrimSpace(os.Getenv("CLOVA_DEVICE_PLANE_WS_URL"))
	if u == "" {
		u = strings.TrimSpace(os.Getenv("GENIUS_DEVICE_WS_URL"))
	}
	if u == "" && cfg != nil {
		u = strings.TrimSpace(cfg.DevicePlaneWSURL)
	}
	if u == "" && cfg != nil {
		u = strings.TrimSpace(cfg.GeniusWSURL)
	}
	if u == "" {
		u = defaultDevicePlaneWS
	}
	// The token is kept apart from the URL. A legacy URL that still carries its
	// token in the query keeps working (it is dialed as given); a separate token
	// is sent as an Authorization header, which never lands in the log.
	t := strings.TrimSpace(os.Getenv("CLOVA_DEVICE_PLANE_TOKEN"))
	if t == "" {
		t = strings.TrimSpace(os.Getenv("GENIUS_DEVICE_TOKEN"))
	}
	if t == "" && cfg != nil {
		t = strings.TrimSpace(cfg.DevicePlaneToken)
	}
	name := strings.TrimSpace(os.Getenv("CLOVA_DEVICE_NAME"))
	if name == "" {
		name = strings.TrimSpace(os.Getenv("GENIUS_DEVICE_NAME"))
	}
	if name == "" && cfg != nil {
		name = strings.TrimSpace(cfg.DeviceName)
	}
	if name == "" {
		name = "clova-on-plus"
	}
	return &GeniusPlaneClient{
		app:      app,
		wsURL:    u,
		logURL:   redactURL(u),
		token:    t,
		deviceID: strings.ToLower(strings.TrimSpace(app.deviceID)),
		name:     name,
	}
}

// redactURL drops the query and any userinfo so a legacy ?token= cannot reach a
// log line. Only scheme://host/path is ever printed.
func redactURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(device plane url)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// secretParamRE catches a token that survives in an error string without its
// full URL — dial and parse errors quote the input in different shapes.
var secretParamRE = regexp.MustCompile(`(?i)(token|key|secret|password)=[^&\s"']+`)

// scrubSecrets makes any string safe to log: the raw URL is replaced by its
// redacted form, the configured token is masked, and any remaining
// token/key/secret/password query parameter is masked.
func scrubSecrets(s, rawURL, safeURL, token string) string {
	if rawURL != "" && rawURL != safeURL {
		s = strings.ReplaceAll(s, rawURL, safeURL)
		if u, err := url.Parse(rawURL); err == nil {
			if u.User != nil {
				if pw, ok := u.User.Password(); ok && pw != "" {
					s = strings.ReplaceAll(s, pw, "***")
				}
			}
			for k, vals := range u.Query() {
				switch strings.ToLower(k) {
				case "token", "key", "secret", "password":
					for _, v := range vals {
						if v != "" {
							s = strings.ReplaceAll(s, v, "***")
						}
					}
				}
			}
		}
	}
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return secretParamRE.ReplaceAllString(s, "$1=***")
}

func (g *GeniusPlaneClient) Enabled() bool {
	return g != nil && strings.TrimSpace(g.wsURL) != ""
}

func (g *GeniusPlaneClient) Start(ctx context.Context) {
	if !g.Enabled() {
		fmt.Println("[CORE] Optional Device Plane nonaktif (mode standar Xiaozhi / xiaozhi.me)")
		return
	}
	go g.runLoop(ctx)
}

func (g *GeniusPlaneClient) sendJSON(msg map[string]any) error {
	if !g.Enabled() {
		return nil
	}
	g.mu.Lock()
	c := g.conn
	g.mu.Unlock()
	if c == nil {
		return fmt.Errorf("device plane disconnected")
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.WriteJSON(msg)
}

func (g *GeniusPlaneClient) SendPlaybackEvent(state, url, title, kind, errMsg string) {
	if !g.Enabled() {
		return
	}
	data := map[string]any{
		"state": state,
	}
	if url != "" {
		data["url"] = url
	}
	if title != "" {
		data["title"] = title
	}
	if kind != "" {
		data["kind"] = kind
	}
	if errMsg != "" {
		data["error"] = errMsg
	}
	_ = g.sendJSON(map[string]any{
		"protocol":  1,
		"type":      "event",
		"device_id": g.deviceID,
		"event":     "playback",
		"data":      data,
	})
}

func (g *GeniusPlaneClient) runLoop(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := g.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) >= 30*time.Second {
			backoff = 2 * time.Second
		}
		g.reconnects.Add(1)
		fmt.Printf("[GENIUS] Device Plane terputus (%s) — reconnect dalam %v\n",
			scrubSecrets(err.Error(), g.wsURL, g.logURL, g.token), backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (g *GeniusPlaneClient) connectAndServe(ctx context.Context) error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	hdr := http.Header{}
	hdr.Set("User-Agent", userAgent)
	hdr.Set("Device-Id", g.deviceID)
	if g.token != "" {
		hdr.Set("Authorization", "Bearer "+g.token)
	}

	conn, _, err := dialer.DialContext(ctx, g.wsURL, hdr)
	if err != nil {
		return err
	}
	defer func() {
		g.mu.Lock()
		if g.conn == conn {
			g.conn = nil
		}
		g.mu.Unlock()
		_ = conn.Close()
	}()

	g.mu.Lock()
	g.conn = conn
	g.mu.Unlock()
	g.connected.Store(true)
	defer g.connected.Store(false)

	hello := map[string]any{
		"protocol":  1,
		"type":      "hello",
		"device_id": g.deviceID,
		"name":      g.name,
		"metadata": map[string]any{
			"board":    "clova-on-plus",
			"firmware": "clova-v3-2.0",
			"genius":   "v3",
			"headless": true,
			"capabilities": []string{
				"media", "radio", "music", "playlist", "alarm",
				"volume", "bluetooth", "led",
			},
		},
	}
	if err := g.sendJSON(hello); err != nil {
		return fmt.Errorf("send hello: %w", err)
	}
	fmt.Printf("[GENIUS] Terhubung ke Device Plane (%s) sebagai '%s'\n", g.logURL, g.name)

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		tk := time.NewTicker(30 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-tk.C:
				if err := g.sendJSON(map[string]any{
					"protocol":  1,
					"type":      "heartbeat",
					"device_id": g.deviceID,
				}); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	for {
		mt, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if mt != websocket.TextMessage {
			continue
		}
		var msg map[string]any
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if typ, _ := msg["type"].(string); typ == "command" {
			go g.handleCommand(msg)
		}
	}
}

func (g *GeniusPlaneClient) sendResponse(reqID string, result any) {
	_ = g.sendJSON(map[string]any{
		"protocol":   1,
		"type":       "response",
		"device_id":  g.deviceID,
		"request_id": reqID,
		"result":     result,
	})
}

func (g *GeniusPlaneClient) sendError(reqID, code, message string) {
	_ = g.sendJSON(map[string]any{
		"protocol":   1,
		"type":       "error",
		"device_id":  g.deviceID,
		"request_id": reqID,
		"code":       code,
		"message":    message,
	})
}

func asIntArg(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case json.Number:
		if iv, err := n.Int64(); err == nil {
			return int(iv), true
		}
	}
	return 0, false
}

func (g *GeniusPlaneClient) handleCommand(msg map[string]any) {
	reqID, _ := msg["request_id"].(string)
	cmd, _ := msg["command"].(string)
	args, _ := msg["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	fmt.Printf("[GENIUS] Command diterima: %s (req=%s)\n", cmd, reqID)

	switch cmd {
	case "media.play_url":
		url, _ := args["url"].(string)
		title, _ := args["title"].(string)
		kind, _ := args["kind"].(string)
		if strings.TrimSpace(url) == "" {
			g.sendError(reqID, "invalid_arguments", "url is required")
			return
		}
		if kind == "" {
			kind = "media"
		}
		if title == "" {
			title = url
		}
		if err := g.app.startGeniusMedia(url, title, kind); err != nil {
			g.sendError(reqID, "playback_error", err.Error())
			return
		}
		g.sendResponse(reqID, map[string]any{
			"ok":    true,
			"state": "playing",
			"title": title,
			"kind":  kind,
		})

	case "media.stop":
		g.app.stopGeniusMedia(true)
		g.sendResponse(reqID, map[string]any{"ok": true, "state": "stopped"})

	case "media.pause":
		ok := g.app.pauseGeniusMedia()
		g.sendResponse(reqID, map[string]any{"ok": ok, "state": "paused"})

	case "media.resume":
		ok := g.app.resumeGeniusMedia()
		g.sendResponse(reqID, map[string]any{"ok": ok, "state": "playing"})

	case "media.status":
		g.sendResponse(reqID, g.app.media.Status())

	case "speaker.set_volume", "volume.set", "set_volume":
		if vol, ok := asIntArg(args, "volume"); ok {
			nv := g.app.setMasterVolume(vol)
			g.sendResponse(reqID, map[string]any{"ok": true, "volume": nv})
			return
		}
		if delta, ok := asIntArg(args, "delta"); ok {
			nv := g.app.adjustMasterVolume(delta)
			g.sendResponse(reqID, map[string]any{"ok": true, "volume": nv})
			return
		}
		g.sendError(reqID, "invalid_arguments", "volume or delta required")

	case "bluetooth.enable":
		go g.app.setBluetoothMode(true)
		g.sendResponse(reqID, map[string]any{"ok": true, "bluetooth": true})

	case "bluetooth.disable":
		go g.app.setBluetoothMode(false)
		g.sendResponse(reqID, map[string]any{"ok": true, "bluetooth": false})

	case "bluetooth.toggle":
		go g.app.toggleBluetoothMode()
		g.sendResponse(reqID, map[string]any{"ok": true})

	case "bluetooth.status":
		g.sendResponse(reqID, map[string]any{
			"ok":        true,
			"bluetooth": g.app.btActive.Load(),
		})

	case "device.status", "get_status":
		g.sendResponse(reqID, g.app.getDeviceStatus())

	default:
		g.sendError(reqID, "unknown_command", fmt.Sprintf("unsupported command: %s", cmd))
	}
}

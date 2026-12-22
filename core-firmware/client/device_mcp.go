package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"clova-xiaozhi-v2/internal/webintel"
)

// newWebIntelAdapter initializes the optional Web Intelligence adapter.
// In RC8.1 Public, Web Intelligence is STRICTLY OFF by default unless
// explicitly enabled via "web_intel_enabled": true in /etc/xiaozhi/config.json
// or CLOVA_WEB_INTEL_ENABLED=1.
func newWebIntelAdapter(cfg *ClovaConfig) *webintel.Adapter {
	wcfg := webintel.Config{Enabled: false}
	if cfg != nil {
		if cfg.WebIntelEnabled != nil {
			wcfg.Enabled = *cfg.WebIntelEnabled
		}
		wcfg.BinaryPath = cfg.WebIntelBin
		wcfg.CAFile = cfg.WebIntelCAFile
		wcfg.TimeoutMs = cfg.WebIntelTimeoutMs
	}
	if v := strings.TrimSpace(os.Getenv("CLOVA_WEB_INTEL_ENABLED")); v != "" {
		wcfg.Enabled = (v == "1" || strings.EqualFold(v, "true"))
	}
	if v := strings.TrimSpace(os.Getenv("CLOVA_WEB_INTEL_BIN")); v != "" {
		wcfg.BinaryPath = v
	}
	if v := strings.TrimSpace(os.Getenv("CLOVA_WEB_INTEL_CA_FILE")); v != "" {
		wcfg.CAFile = v
	}
	return webintel.New(wcfg)
}

// Tenclass On-Device MCP Handler (JSON-RPC 2.0 over voice WebSocket {"type":"mcp","payload":...}).
// Exposes ONLY Clova's physical capabilities (volume, Bluetooth mode, local pause/resume/stop, status).
// All Genius V3 server services (radio, music, playlist, smart home, alarms, weather, etc.) stay server-side.

func (a *ClovaApp) handleDeviceMCP(rawPayload any) {
	payloadMap, ok := rawPayload.(map[string]any)
	if !ok {
		return
	}
	method, _ := payloadMap["method"].(string)
	reqID, hasID := payloadMap["id"]
	params, _ := payloadMap["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	if !hasID || method == "notifications/initialized" {
		return
	}

	sendResult := func(res map[string]any) {
		_ = a.sendWSJSON(map[string]any{
			"type": "mcp",
			"payload": map[string]any{
				"jsonrpc": "2.0",
				"id":      reqID,
				"result":  res,
			},
		})
	}
	sendErr := func(code int, msg string) {
		_ = a.sendWSJSON(map[string]any{
			"type": "mcp",
			"payload": map[string]any{
				"jsonrpc": "2.0",
				"id":      reqID,
				"error": map[string]any{
					"code":    code,
					"message": msg,
				},
			},
		})
	}

	switch method {
	case "initialize":
		sendResult(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    "clova-on-plus",
				"version": "3.0.0",
			},
		})

	case "ping":
		sendResult(map[string]any{})

	case "tools/list":
		sendResult(map[string]any{
			"tools": a.deviceMCPTools(),
		})

	case "tools/call":
		name, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		fmt.Printf("[MCP-DEV] tools/call: %s args=%v\n", name, args)
		res := a.executeDeviceMCPTool(name, args)
		b, _ := json.Marshal(res)
		sendResult(map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(b)},
			},
		})

	default:
		sendErr(-32601, fmt.Sprintf("Method not found: %s", method))
	}
}

func (a *ClovaApp) deviceMCPTools() []map[string]any {
	tools := []map[string]any{
		{
			"name":        "self.audio_speaker.set_volume",
			"description": "Atur volume speaker Clova ke persentase tertentu (10-100), berlaku untuk suara AI, media, dan Bluetooth.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"volume": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     100,
						"description": "Persentase volume target (10 sampai 100).",
					},
				},
				"required": []string{"volume"},
			},
		},
		{
			"name":        "self.audio_speaker.adjust_volume",
			"description": "Naikkan atau turunkan volume speaker Clova (delta positif untuk besarkan, negatif untuk kecilkan, misal +20 atau -20).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"delta": map[string]any{
						"type":        "integer",
						"minimum":     -90,
						"maximum":     90,
						"description": "Perubahan volume dalam persen, misal 20 atau -20.",
					},
				},
				"required": []string{"delta"},
			},
		},
		{
			"name":        "self.bluetooth.set_mode",
			"description": "Aktifkan (enabled=true) atau matikan (enabled=false) mode Bluetooth Speaker Clova ON+ melalui perintah suara.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"enabled": map[string]any{
						"type":        "boolean",
						"description": "true untuk aktifkan mode Bluetooth Speaker, false untuk matikan Bluetooth dan kembali ke mode Xiaozhi.",
					},
				},
				"required": []string{"enabled"},
			},
		},
		{
			"name":        "self.media.pause",
			"description": "Jeda (pause) pemutaran musik atau radio yang sedang berjalan di Clova.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			"name":        "self.media.resume",
			"description": "Lanjutkan (resume) pemutaran musik atau radio yang sedang dijeda di Clova.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			"name":        "self.media.stop",
			"description": "Hentikan pemutaran musik atau radio lokal di Clova.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			"name":        "self.get_device_status",
			"description": "Cek status Clova: volume saat ini, mode Bluetooth aktif/tidak, dan musik/radio yang sedang diputar.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
	}
	if a.webIntel != nil {
		tools = append(tools, a.webIntel.Tools()...)
	}
	return tools
}

func (a *ClovaApp) executeDeviceMCPTool(name string, args map[string]any) map[string]any {
	switch name {
	case "self.audio_speaker.set_volume":
		vol, ok := asIntArg(args, "volume")
		if !ok {
			return map[string]any{"ok": false, "error": "parameter volume diperlukan"}
		}
		nv := a.setMasterVolume(vol)
		return map[string]any{"ok": true, "volume": nv, "message": fmt.Sprintf("Volume diatur ke %d%%", nv)}

	case "self.audio_speaker.adjust_volume":
		delta, ok := asIntArg(args, "delta")
		if !ok {
			return map[string]any{"ok": false, "error": "parameter delta diperlukan"}
		}
		nv := a.adjustMasterVolume(delta)
		return map[string]any{"ok": true, "volume": nv, "message": fmt.Sprintf("Volume sekarang %d%%", nv)}

	case "self.bluetooth.set_mode":
		enabled, ok := args["enabled"].(bool)
		if !ok {
			return map[string]any{"ok": false, "error": "parameter enabled (boolean) diperlukan"}
		}
		if enabled {
			// Stop Genius music immediately, defer BT audio take-over until AI finishes confirmation TTS
			a.media.Stop(true)
			a.pendingBTAction.Store(1) // 1 = enable BT right after TTS finishes
			return map[string]any{
				"ok":      true,
				"enabled": true,
				"message": "Mode Bluetooth Speaker Clova ON+ akan aktif setelah respons ini selesai.",
			}
		}
		// Disable Bluetooth immediately (audio is already paused during voice turn)
		a.pendingBTAction.Store(-1) // -1 = disable BT
		go a.setBluetoothMode(false)
		return map[string]any{
			"ok":      true,
			"enabled": false,
			"message": "Mode Bluetooth Speaker dimatikan, kembali ke mode Xiaozhi.",
		}

	case "self.media.pause":
		if a.pauseGeniusMedia() {
			return map[string]any{"ok": true, "state": "paused", "message": "Pemutaran dijeda."}
		}
		return map[string]any{"ok": false, "message": "Tidak ada musik atau radio yang sedang diputar."}

	case "self.media.resume":
		if a.resumeGeniusMedia() {
			return map[string]any{"ok": true, "state": "playing", "message": "Pemutaran dilanjutkan."}
		}
		return map[string]any{"ok": false, "message": "Tidak ada pemutaran yang sedang dijeda."}

	case "self.media.stop":
		a.stopGeniusMedia(true)
		return map[string]any{"ok": true, "state": "stopped", "message": "Pemutaran dihentikan."}

	case "self.get_device_status":
		return a.getDeviceStatus()

	default:
		if a.webIntel != nil && a.webIntel.CanHandle(name) {
			t0 := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res := a.webIntel.HandleCall(ctx, name, args)
			okVal, _ := res["ok"].(bool)
			dedup, _ := res["deduplicated"].(bool)
			errCode, _ := res["error_code"].(string)
			fmt.Printf("[MCP-WEB] tool=%s ok=%v dedup=%v err=%q elapsed=%dms\n", name, okVal, dedup, errCode, time.Since(t0).Milliseconds())
			return res
		}
		return map[string]any{"ok": false, "error": "unknown device tool: " + name}
	}
}

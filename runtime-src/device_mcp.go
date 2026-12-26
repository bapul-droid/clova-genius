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

func newWebIntelAdapter(cfg *ClovaConfig) *webintel.Adapter {
	wcfg := webintel.Config{}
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
			"name":        "self.system.reconfigure_wifi",
			"description": "Akhiri percakapan ini dan masuk ke mode pengaturan Wi-Fi (hotspot Clova-Setup) setelah respons suara selesai. Minta konfirmasi pengguna terlebih dahulu sebelum memutus Wi-Fi.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			"name":        "self.media.play_youtube",
			"description": "Cari dan putar lagu/musik dari YouTube secara standalone di Clova (KHUSUS lagu/musik, BUKAN stasiun radio FM seperti iRadio, Prambors, Gen FM, Elshinta, Suara Surabaya, RRI).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Judul lagu, penyanyi, atau URL/ID video YouTube.",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "self.media.play_radio",
			"description": "Putar stasiun radio Indonesia secara standalone di Clova: iRadio Jakarta, Prambors, Gen FM Surabaya/Jakarta, Hard Rock FM, Elshinta, Suara Surabaya, Delta FM, FeMale Radio, Jak FM, Kis FM, Mustang FM, Most Radio, Hot FM, Bahana FM, Trax FM, Sonora, RRI Pro 1/2/3, Bens Radio. WAJIB pakai tool ini untuk semua permintaan stasiun radio/FM.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"station": map[string]any{
						"type":        "string",
						"description": "Nama stasiun radio Indonesia (misal iRadio, Prambors, Gen FM Surabaya, Elshinta, Suara Surabaya, Hard Rock FM, RRI Pro 3) atau URL stream.",
					},
				},
				"required": []string{"station"},
			},
		},
		{
			"name":        "self.audio_eq.set",
			"description": "Atur equalizer audio realtime (tanpa restart lagu/radio/Bluetooth): preset (flat, bass_boost, vocal, pop, rock, jazz) atau bass_db, mid_db, treble_db (-12 sampai +12 dB). Tidak mengubah kejernihan suara Xiaozhi.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"preset":    map[string]any{"type": "string", "description": "flat, bass_boost, vocal, pop, rock, atau jazz"},
					"bass_db":   map[string]any{"type": "number", "minimum": -12, "maximum": 12},
					"mid_db":    map[string]any{"type": "number", "minimum": -12, "maximum": 12},
					"treble_db": map[string]any{"type": "number", "minimum": -12, "maximum": 12},
					"enabled":   map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "self.audio_eq.get",
			"description": "Cek pengaturan equalizer audio Clova saat ini (preset, bass, mid, treble).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}},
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
			"name":        "self.media.next",
			"description": "Putar lagu/item berikutnya di antrean (queue) atau playlist Clova.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}},
		},
		{
			"name":        "self.media.previous",
			"description": "Putar lagu/item sebelumnya di antrean (queue) atau playlist Clova.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}},
		},
		{
			"name":        "self.media.set_mode",
			"description": "Atur mode acak (shuffle) dan ulang (repeat: off, one, all) pada antrean musik tanpa restart lagu.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"shuffle": map[string]any{"type": "boolean"},
					"repeat":  map[string]any{"type": "string", "description": "off, one, atau all"},
				},
			},
		},
		{
			"name":        "self.media.favorite",
			"description": "Kelola daftar favorit lagu YouTube dan stasiun radio: action=add (simpan yang sedang diputar), remove, play, atau list.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "description": "add, remove, play, atau list"},
					"kind":   map[string]any{"type": "string", "description": "opsional: all, youtube, radio"},
				},
				"required": []string{"action"},
			},
		},
		{
			"name":        "self.media.playlist",
			"description": "Kelola playlist YouTube lokal: action=list, create, add_current, add_song, play.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "description": "list, create, add_current, add_song, atau play"},
					"name":   map[string]any{"type": "string", "description": "nama playlist"},
					"query":  map[string]any{"type": "string", "description": "judul lagu (untuk add_song)"},
				},
				"required": []string{"action"},
			},
		},
		{
			"name":        "self.media.queue_add",
			"description": "Tambahkan lagu YouTube ke antrean pemutaran Clova (resolusi URL on-demand saat diputar).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":     map[string]any{"type": "string", "description": "judul lagu atau penyanyi"},
					"play_next": map[string]any{"type": "boolean"},
				},
				"required": []string{"query"},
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
	tools = append(tools, a.v150MCPTools()...)
	return tools
}

func (a *ClovaApp) executeDeviceMCPTool(name string, args map[string]any) map[string]any {
	switch name {
	case "self.audio_speaker.set_volume":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		vol, ok := asIntArg(args, "volume")
		if !ok {
			return map[string]any{"ok": false, "error": "parameter volume diperlukan"}
		}
		nv := a.setMasterVolume(vol)
		return map[string]any{"ok": true, "volume": nv, "message": fmt.Sprintf("Volume diatur ke %d%%", nv)}

	case "self.audio_speaker.adjust_volume":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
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
		// Disable Bluetooth immediately (audio is already paused during voice turn);
		// suppress Dewi clip here so Xiaozhi TTS provides single feedback.
		if a.btActive.Load() || a.State() == StateBluetooth {
			a.pendingBTAction.Store(-1) // -1 = disable BT (fallback Dewi only if TTS had 0 audio frames)
		} else {
			a.pendingBTAction.Store(0)
		}
		go a.setBluetoothModeWithFeedback(false, false)
		return map[string]any{
			"ok":      true,
			"enabled": false,
			"message": "Mode Bluetooth Speaker dimatikan, kembali ke mode Xiaozhi.",
		}

	case "self.system.reconfigure_wifi":
		// Defer Wi-Fi disconnect until Xiaozhi finishes speaking the confirmation (tts:stop)
		// so the WebSocket stays alive for natural TTS and local AP chime is suppressed on audible TTS.
		a.media.Stop(true)
		a.pendingWiFiReconfig.Store(true)
		return map[string]any{
			"ok":       true,
			"deferred": true,
			"message":  "Mode pengaturan Wi-Fi akan dibuka setelah respons ini selesai. Hotspot Clova-Setup akan muncul untuk mengatur jaringan Wi-Fi.",
		}

	case "self.media.play_youtube":
		query, _ := args["query"].(string)
		query = strings.TrimSpace(query)
		if query == "" {
			return map[string]any{"ok": false, "error": "parameter query judul lagu diperlukan"}
		}
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		// Safety guard: never allow radio station queries misrouted by LLM to play on YouTube
		if _, _, isRadio := matchStandaloneRadio(query); isRadio && !strings.Contains(strings.ToLower(query), "youtube") {
			name, _, rerr := a.playRadioStandalone(query)
			if rerr == nil {
				return map[string]any{"ok": true, "state": "playing", "kind": "radio", "title": name, "message": fmt.Sprintf("Oke, memutar radio %s.", name)}
			}
		}
		res, err := a.playYouTubeStandalone(context.Background(), query, false)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "message": "Maaf, gagal menemukan atau memutar lagu tersebut."}
		}
		return map[string]any{
			"ok":           true,
			"state":        "playing",
			"video_id":     res.VideoID,
			"title":        res.Title,
			"channel":      res.Channel,
			"duration_sec": res.DurationSec,
			"extract_ms":   res.ExtractMs,
			"message":      fmt.Sprintf("Oke, memutar lagu %s.", res.Title),
		}

	case "self.media.play_radio":
		station, _ := args["station"].(string)
		if strings.TrimSpace(station) == "" {
			station, _ = args["url"].(string)
		}
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		lowSt := strings.ToLower(strings.TrimSpace(station))
		if a.quran != nil && (strings.Contains(lowSt, "quran") || strings.Contains(lowSt, "qur'an") || strings.Contains(lowSt, "murottal") || strings.Contains(lowSt, "murattal") || strings.Contains(lowSt, "tilawah")) {
			if st, qerr := a.playQuranRadio(station); qerr == nil {
				return map[string]any{
					"ok":      true,
					"state":   "playing",
					"kind":    "quran_radio",
					"title":   st.Name,
					"radio":   st,
					"message": fmt.Sprintf("Oke, memutar %s.", st.Name),
				}
			}
		}
		name, _, err := a.playRadioStandalone(station)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "message": "Maaf, gagal memutar stasiun radio tersebut."}
		}
		return map[string]any{
			"ok":      true,
			"state":   "playing",
			"title":   name,
			"message": fmt.Sprintf("Oke, memutar radio %s.", name),
		}

	case "self.media.pause":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.pauseGeniusMedia() {
			return map[string]any{"ok": true, "state": "paused", "message": "Pemutaran dijeda."}
		}
		return map[string]any{"ok": false, "message": "Tidak ada musik atau radio yang sedang diputar."}

	case "self.media.resume":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.resumeGeniusMedia() {
			return map[string]any{"ok": true, "state": "playing", "message": "Pemutaran dilanjutkan."}
		}
		return map[string]any{"ok": false, "message": "Tidak ada pemutaran yang sedang dijeda."}

	case "self.media.stop":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		a.stopGeniusMedia(true)
		return map[string]any{"ok": true, "state": "stopped", "message": "Pemutaran dihentikan."}

	case "self.media.next":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
		defer cancel()
		item, snap, err := a.queuePlayNext(ctx)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "queue": snap}
		}
		return map[string]any{"ok": true, "item": item, "queue": snap, "message": fmt.Sprintf("Memutar berikutnya: %s.", item.Title)}

	case "self.media.previous":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
		defer cancel()
		item, snap, err := a.queuePlayPrev(ctx)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "queue": snap}
		}
		return map[string]any{"ok": true, "item": item, "queue": snap, "message": fmt.Sprintf("Memutar sebelumnya: %s.", item.Title)}

	case "self.media.set_mode":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.library == nil {
			return map[string]any{"ok": false, "error": "library tidak tersedia"}
		}
		var shPtr *bool
		var rpPtr *RepeatMode
		if v, ok := args["shuffle"].(bool); ok {
			shPtr = &v
		}
		if s, ok := args["repeat"].(string); ok && strings.TrimSpace(s) != "" {
			rm, valid := parseRepeatMode(s)
			if !valid {
				return map[string]any{"ok": false, "error": "mode repeat harus off, one, atau all"}
			}
			rpPtr = &rm
		}
		snap := a.library.SetMode(shPtr, rpPtr)
		return map[string]any{"ok": true, "queue": snap, "message": fmt.Sprintf("Mode antrean: shuffle=%v, repeat=%s.", snap.Shuffle, snap.Repeat)}

	case "self.media.favorite":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.library == nil {
			return map[string]any{"ok": false, "error": "library tidak tersedia"}
		}
		act := strings.ToLower(strings.TrimSpace(fmt.Sprint(args["action"])))
		kind, _ := args["kind"].(string)
		switch act {
		case "list":
			favs := a.library.ListFavorites(kind)
			return map[string]any{"ok": true, "count": len(favs), "favorites": favs}
		case "add":
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				return map[string]any{"ok": false, "error": "tidak ada lagu atau radio yang sedang diputar"}
			}
			saved, added, err := a.library.AddFavorite(cur)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "added": added, "item": saved, "message": fmt.Sprintf("%s disimpan ke favorit.", saved.Title)}
		case "remove":
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				return map[string]any{"ok": false, "error": "tidak ada media aktif untuk dihapus dari favorit"}
			}
			removed, found := a.library.RemoveFavorite(cur.ID)
			return map[string]any{"ok": found, "removed": found, "item": removed}
		case "play":
			ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
			defer cancel()
			item, snap, err := a.playFavoritesQueue(ctx, kind, nil)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "item": item, "queue": snap, "message": fmt.Sprintf("Memutar daftar favorit: %s.", item.Title)}
		default:
			return map[string]any{"ok": false, "error": "action harus add, remove, play, atau list"}
		}

	case "self.media.playlist":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.library == nil {
			return map[string]any{"ok": false, "error": "library tidak tersedia"}
		}
		act := strings.ToLower(strings.TrimSpace(fmt.Sprint(args["action"])))
		plName, _ := args["name"].(string)
		q, _ := args["query"].(string)
		switch act {
		case "list":
			pls := a.library.ListPlaylists()
			return map[string]any{"ok": true, "count": len(pls), "playlists": pls}
		case "create":
			pl, created, err := a.library.CreatePlaylist(plName)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "created": created, "playlist": pl}
		case "add_current":
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				return map[string]any{"ok": false, "error": "tidak ada lagu yang sedang diputar"}
			}
			pl, saved, err := a.library.AddItemToPlaylist(plName, cur, true)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "playlist": pl, "item": saved}
		case "add_song":
			ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
			defer cancel()
			resolved, _, err := a.resolveYouTubeMetadata(ctx, q, false)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			pl, saved, err := a.library.AddItemToPlaylist(plName, resolved, true)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "playlist": pl, "item": saved}
		case "play":
			ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
			defer cancel()
			pl, item, snap, err := a.playPlaylistByName(ctx, plName, 0, nil)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "playlist": pl.Name, "item": item, "queue": snap, "message": fmt.Sprintf("Memutar playlist %s: %s.", pl.Name, item.Title)}
		default:
			return map[string]any{"ok": false, "error": "action harus list, create, add_current, add_song, atau play"}
		}

	case "self.media.queue_add":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.library == nil {
			return map[string]any{"ok": false, "error": "library tidak tersedia"}
		}
		q, _ := args["query"].(string)
		playNext, _ := args["play_next"].(bool)
		ctx, cancel := context.WithTimeout(context.Background(), ytExtractTimeout)
		defer cancel()
		resolved, _, err := a.resolveYouTubeMetadata(ctx, q, false)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		snap, err := a.library.Enqueue(resolved, playNext)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		return map[string]any{"ok": true, "item": resolved, "queue": snap, "message": fmt.Sprintf("%s ditambahkan ke antrean.", resolved.Title)}

	case "self.audio_eq.set":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			return map[string]any{"ok": false, "error": "EQ tidak tersedia"}
		}
		if preset, ok := args["preset"].(string); ok && strings.TrimSpace(preset) != "" {
			cfg, err := a.player.mixer.eq.SetPreset(preset)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			return map[string]any{"ok": true, "eq": cfg, "message": fmt.Sprintf("Equalizer diatur ke preset %s.", cfg.Preset)}
		}
		var bPtr, mPtr, tPtr *float64
		var enPtr *bool
		if v, ok := args["bass_db"].(float64); ok {
			bPtr = &v
		}
		if v, ok := args["mid_db"].(float64); ok {
			mPtr = &v
		}
		if v, ok := args["treble_db"].(float64); ok {
			tPtr = &v
		}
		if v, ok := args["enabled"].(bool); ok {
			enPtr = &v
		}
		cfg := a.player.mixer.eq.Update(bPtr, mPtr, tPtr, enPtr, "")
		return map[string]any{"ok": true, "eq": cfg, "message": fmt.Sprintf("Equalizer diperbarui (%s: bass %.1f, mid %.1f, treble %.1f dB).", cfg.Preset, cfg.BassDB, cfg.MidDB, cfg.TrebleDB)}

	case "self.audio_eq.get":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			return map[string]any{"ok": false, "error": "EQ tidak tersedia"}
		}
		return map[string]any{"ok": true, "eq": a.player.mixer.eq.StatusMap()}

	case "self.get_device_status":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		return a.getDeviceStatus()

	default:
		if res, handled := a.executeV150MCPTool(name, args); handled {
			return res
		}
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

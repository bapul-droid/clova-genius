package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	labHeartbeatPath = "/tmp/clova-mini-media-lab/heartbeat"
	labVolumePath    = "/tmp/clova-mini-media-lab/volume"
	labCtlListenAddr = "127.0.0.1:18080"
)

var (
	cpuSampleMu    sync.Mutex
	prevCPUTotal   uint64
	prevCPUIdle    uint64
	lastCPUPercent float64
)

type labProcSnap struct {
	MemTotalKB     int64   `json:"mem_total_kb"`
	MemFreeKB      int64   `json:"mem_free_kb"`
	MemAvailableKB int64   `json:"mem_available_kb"`
	SelfRSSKB      int64   `json:"self_rss_kb"`
	SelfHWMKB      int64   `json:"self_hwm_kb"`
	SelfCPUTicks   uint64  `json:"self_cpu_ticks"`
	DecRSSKB       int64   `json:"dec_rss_kb"`
	DecCPUTicks    uint64  `json:"dec_cpu_ticks"`
	SysCPUTotal    uint64  `json:"sys_cpu_total"`
	SysCPUIdle     uint64  `json:"sys_cpu_idle"`
	CPUPercent     float64 `json:"cpu_percent"`
	UptimeSec      int64   `json:"uptime_sec"`
	Load1m         float64 `json:"load_1m"`
	WiFiRSSIDBm    int     `json:"wifi_rssi_dbm"`
	Health         string  `json:"health"`
	KWSPID         int     `json:"kws_pid"`
	KWSRSSKB       int64   `json:"kws_rss_kb"`
	ArecordPID     int     `json:"arecord_pid"`
}

func readLabProcMem(pid int) (rssKB, hwmKB int64, cpuTicks uint64) {
	if pid <= 0 {
		return 0, 0, 0
	}
	if raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			f := strings.Fields(ln)
			if len(f) < 2 {
				continue
			}
			switch f[0] {
			case "VmRSS:":
				rssKB, _ = strconv.ParseInt(f[1], 10, 64)
			case "VmHWM:":
				hwmKB, _ = strconv.ParseInt(f[1], 10, 64)
			}
		}
	}
	if raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(raw)
		if end := strings.LastIndexByte(s, ')'); end >= 0 && end+2 < len(s) {
			rest := strings.Fields(s[end+2:])
			if len(rest) > 12 {
				u, _ := strconv.ParseUint(rest[11], 10, 64)
				sy, _ := strconv.ParseUint(rest[12], 10, 64)
				cpuTicks = u + sy
			}
		}
	}
	return rssKB, hwmKB, cpuTicks
}

func readLabSystemSnapshot(decPID int) labProcSnap {
	var sn labProcSnap
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var cached, buffers int64
		for _, ln := range strings.Split(string(raw), "\n") {
			f := strings.Fields(ln)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				sn.MemTotalKB = v
			case "MemFree:":
				sn.MemFreeKB = v
			case "MemAvailable:":
				sn.MemAvailableKB = v
			case "Cached:":
				cached = v
			case "Buffers:":
				buffers = v
			}
		}
		if sn.MemAvailableKB == 0 {
			sn.MemAvailableKB = sn.MemFreeKB + cached + buffers
		}
	}
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		first := strings.SplitN(string(raw), "\n", 2)[0]
		f := strings.Fields(first)
		if len(f) >= 5 && f[0] == "cpu" {
			for i := 1; i < len(f); i++ {
				v, _ := strconv.ParseUint(f[i], 10, 64)
				sn.SysCPUTotal += v
				if i == 4 || i == 5 {
					sn.SysCPUIdle += v
				}
			}
		}
	}
	cpuSampleMu.Lock()
	if prevCPUTotal > 0 && sn.SysCPUTotal > prevCPUTotal {
		dt := sn.SysCPUTotal - prevCPUTotal
		di := uint64(0)
		if sn.SysCPUIdle > prevCPUIdle {
			di = sn.SysCPUIdle - prevCPUIdle
		}
		if dt > 0 {
			busy := float64(dt-di) * 100.0 / float64(dt)
			if busy < 0 {
				busy = 0
			}
			if busy > 100 {
				busy = 100
			}
			lastCPUPercent = math.Round(busy*10.0) / 10.0
		}
	}
	prevCPUTotal = sn.SysCPUTotal
	prevCPUIdle = sn.SysCPUIdle
	sn.CPUPercent = lastCPUPercent
	cpuSampleMu.Unlock()

	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(raw))
		if len(f) >= 1 {
			if up, err := strconv.ParseFloat(f[0], 64); err == nil {
				sn.UptimeSec = int64(up)
			}
		}
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(raw))
		if len(f) >= 1 {
			if ld, err := strconv.ParseFloat(f[0], 64); err == nil {
				sn.Load1m = ld
			}
		}
	}
	if raw, err := os.ReadFile("/proc/net/wireless"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.Contains(ln, "wlan0:") {
				f := strings.Fields(ln)
				if len(f) >= 4 {
					lvl := strings.TrimSuffix(f[3], ".")
					if v, err := strconv.Atoi(lvl); err == nil {
						if v > 0 {
							v = v - 256
						}
						sn.WiFiRSSIDBm = v
					}
				}
			}
		}
	}
	sn.Health = "healthy"
	if sn.MemAvailableKB > 0 && sn.MemAvailableKB < 20480 {
		sn.Health = "low_memory"
	}
	sn.SelfRSSKB, sn.SelfHWMKB, sn.SelfCPUTicks = readLabProcMem(os.Getpid())
	sn.DecRSSKB, _, sn.DecCPUTicks = readLabProcMem(decPID)
	if entries, err := os.ReadDir("/proc"); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
			if err != nil || len(b) == 0 {
				continue
			}
			cmd := strings.ReplaceAll(string(b), "\x00", " ")
			if strings.Contains(cmd, "/opt/mww/bin/kws_stdin") && !strings.Contains(cmd, "grep") {
				sn.KWSPID = pid
				sn.KWSRSSKB, _, _ = readLabProcMem(pid)
			} else if strings.Contains(cmd, "/opt/xiaozhi/bin/arecord") {
				sn.ArecordPID = pid
			}
		}
	}
	return sn
}

func (a *ClovaApp) labStatusPayload() map[string]any {
	var ms MediaStatus
	if a.media != nil {
		ms = a.media.Status()
	}
	var duckTarget, duckCur float64
	var outBytes, dropBytes int64
	var aplayActive bool
	if a.player != nil && a.player.mixer != nil {
		duckTarget = a.player.mixer.DuckTarget()
		duckCur = a.player.mixer.DuckCurrent()
		outBytes = a.player.mixer.outBytes.Load()
		dropBytes = a.player.mixer.droppedLiveBytes.Load()
		aplayActive = a.player.mixer.aplayActive.Load()
	}
	var gConnected bool
	var gReconnects int64
	if a.genius != nil {
		gConnected = a.genius.connected.Load()
		gReconnects = a.genius.reconnects.Load()
	}
	vol := 0
	if a.player != nil {
		vol = a.player.Volume()
	}
	var ytStats map[string]any
	if a.yt != nil {
		ytStats = a.yt.Stats()
	}
	var eqStats map[string]any
	var balStats map[string]any
	if a.player != nil && a.player.mixer != nil && a.player.mixer.eq != nil {
		eqStats = a.player.mixer.eq.StatusMap()
		balStats = a.player.mixer.eq.BalanceStatusMap(vol, a.player.gainFactor(), duckTarget, duckCur)
	}
	var libStats map[string]any
	if a.library != nil {
		libStats = a.library.SummaryMap()
	}
	return map[string]any{
		"ok":                      true,
		"api_version":             "v1",
		"pending_activation_code": a.pendingActivationCode,
		"stage":               "hybrid",
		"device_id":           a.deviceID,
		"name":                "Clova ON+",
		"model":               "clova-on-plus",
		"tls":                 a.apiTLS != nil,
		"tls_port":            lanTLSPort,
		"tls_sha256":          func() string { if a.apiTLS != nil { return a.apiTLS.SHA256Hex }; return "" }(),
		"lab":                 labRAMOnly,
		"ram_only":            labRAMOnly,
		"pid":                 os.Getpid(),
		"version":             clovaVersion(),
		"state":               a.State().String(),
		"volume":              vol,
		"mic_muted":           a.micMuted.Load(),
		"bluetooth":           a.btActive.Load(),
		"duck_target":         duckTarget,
		"duck_current":        duckCur,
		"out_bytes":           outBytes,
		"dropped_live_bytes":  dropBytes,
		"aplay_active":        aplayActive,
		"ws_connected":        a.wsConnected.Load(),
		"genius_ws_connected": gConnected,
		"genius_ws_reconnect": gReconnects,
		"media":               ms,
		"now_playing":         a.nowPlayingMetadata(),
		"library":             libStats,
		"youtube":             ytStats,
		"eq":                  eqStats,
		"audio_balance":       balStats,
		"radio_station_count": len(standaloneRadioStations),
		"sys":                 readLabSystemSnapshot(ms.DecoderPID),
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *ClovaApp) newLabControlMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"pid":    os.Getpid(),
			"state":  a.State().String(),
			"ts":     time.Now().Unix(),
			"ffmpeg": resolveNativeDecoderBin() != "",
		})
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.labStatusPayload())
	})
	mux.HandleFunc("/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			URL    string `json:"url"`
			Title  string `json:"title"`
			Kind   string `json:"kind"`
			Engine string `json:"engine"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		u, err := validateNativeStreamURL(req.URL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.Kind == "" {
			req.Kind = "radio"
		}
		if req.Title == "" {
			req.Title = u.Host + u.Path
		}
		if req.Engine == "" {
			req.Engine = "auto"
		}
		if err := a.startGeniusMediaWithEngine(u.String(), req.Title, req.Kind, req.Engine); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "playing", "title": req.Title, "kind": req.Kind, "engine": req.Engine})
	})
	mux.HandleFunc("/pause", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		ok := a.pauseGeniusMedia()
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "state": "paused"})
	})
	mux.HandleFunc("/resume", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		ok := a.resumeGeniusMedia()
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "state": "playing"})
	})
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		a.stopGeniusMedia(true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "stopped"})
	})
	mux.HandleFunc("/volume", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Volume *int `json:"volume"`
			Delta  *int `json:"delta"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.Volume != nil {
			nv := a.setMasterVolume(*req.Volume)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volume": nv})
			return
		}
		if req.Delta != nil {
			nv := a.adjustMasterVolume(*req.Delta)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volume": nv})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "volume or delta required"})
	})
	mux.HandleFunc("/play-yt", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Query   string `json:"query"`
			VideoID string `json:"video_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		input, isID := strings.TrimSpace(req.Query), false
		if input == "" && strings.TrimSpace(req.VideoID) != "" {
			input, isID = strings.TrimSpace(req.VideoID), true
		}
		if input == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "query or video_id required"})
			return
		}
		res, err := a.playYouTubeStandalone(r.Context(), input, isID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "state": "playing", "video_id": res.VideoID, "title": res.Title,
			"channel": res.Channel, "duration_sec": res.DurationSec, "client": res.Client,
			"itag": res.ITag, "expire_ts": res.ExpireTS, "ttl_sec": res.TTLSec,
			"search_ms": res.SearchMs, "extract_ms": res.ExtractMs,
		})
	})
	mux.HandleFunc("/play-radio", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Station string `json:"station"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		name, u, err := a.playRadioStandalone(req.Station)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "playing", "title": name, "url": u, "kind": "radio"})
	})
	mux.HandleFunc("/voice-intent", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		res := a.executeIndonesianVoiceIntent(r.Context(), req.Text)
		code := http.StatusOK
		if ok, _ := res["ok"].(bool); !ok {
			if handled, _ := res["handled"].(bool); handled {
				code = http.StatusBadGateway
			}
		}
		writeJSON(w, code, res)
	})
	mux.HandleFunc("/voice-cycle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Phase string `json:"phase"` // wake, speaking, followup, idle
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		switch strings.ToLower(strings.TrimSpace(req.Phase)) {
		case "wake", "listening":
			if a.media.IsActive() && !a.media.IsUserPaused() {
				a.media.InterruptPause()
			}
			a.setState(StateListening)
		case "speaking":
			a.setState(StateSpeaking)
		case "followup":
			if a.media != nil && a.media.IsInterruptPaused() {
				a.player.mixer.SetDuckTarget(0.0)
				a.media.SetDuckSpeaking(false)
			}
			a.setState(StateFollowUp)
		case "idle", "resume":
			a.returnToIdleState()
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "phase must be wake|speaking|followup|idle"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "phase": req.Phase, "state": a.State().String(),
			"duck_target": a.player.mixer.DuckTarget(), "interrupt_paused": a.media.IsInterruptPaused(),
			"media_audible": a.media.IsAudible(),
		})
	})
	mux.HandleFunc("/play-opts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			URL      string `json:"url"`
			Title    string `json:"title"`
			Kind     string `json:"kind"`
			VideoID  string `json:"video_id"`
			ExpireTS int64  `json:"expire_ts"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		u, err := validateNativeStreamURL(req.URL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.Kind == "" {
			req.Kind = "music"
		}
		var refreshFn func(context.Context) (string, int64, error)
		if req.VideoID != "" && a.yt != nil {
			vid := req.VideoID
			refreshFn = func(rctx context.Context) (string, int64, error) {
				fresh, rerr := a.yt.ExtractByID(rctx, vid)
				if rerr != nil {
					return "", 0, rerr
				}
				return fresh.URL, fresh.ExpireTS, nil
			}
		}
		opts := MediaPlayOpts{
			URL: u.String(), Title: req.Title, Kind: req.Kind, Engine: "auto",
			VideoID: req.VideoID, ExpireTS: req.ExpireTS, RefreshFn: refreshFn,
		}
		if err := a.startGeniusMediaWithOpts(opts); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "playing", "video_id": req.VideoID, "expire_ts": req.ExpireTS})
	})
	eqHandler := func(w http.ResponseWriter, r *http.Request) {
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "EQ unavailable"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"eq":      a.player.mixer.eq.StatusMap(),
				"presets": eqPresets,
			})
		case http.MethodPost:
			var req struct {
				Preset   string   `json:"preset"`
				BassDB   *float64 `json:"bass_db"`
				MidDB    *float64 `json:"mid_db"`
				TrebleDB *float64 `json:"treble_db"`
				Enabled  *bool    `json:"enabled"`
				Reset    bool     `json:"reset"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			if req.Reset {
				cfg, _ := a.player.mixer.eq.SetPreset("flat")
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "eq": cfg, "stats": a.player.mixer.eq.StatusMap()})
				return
			}
			if strings.TrimSpace(req.Preset) != "" && req.BassDB == nil && req.MidDB == nil && req.TrebleDB == nil {
				cfg, err := a.player.mixer.eq.SetPreset(req.Preset)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				if req.Enabled != nil {
					cfg = a.player.mixer.eq.Update(nil, nil, nil, req.Enabled, cfg.Preset)
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "eq": cfg, "stats": a.player.mixer.eq.StatusMap()})
				return
			}
			cfg := a.player.mixer.eq.Update(req.BassDB, req.MidDB, req.TrebleDB, req.Enabled, "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "eq": cfg, "stats": a.player.mixer.eq.StatusMap()})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
		}
	}
	gainHandler := func(w http.ResponseWriter, r *http.Request) {
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "audio balance unavailable"})
			return
		}
		build := func() map[string]any {
			return a.player.mixer.eq.BalanceStatusMap(
				a.player.Volume(),
				a.player.gainFactor(),
				a.player.mixer.DuckTarget(),
				a.player.mixer.DuckCurrent(),
			)
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audio_balance": build()})
		case http.MethodPost:
			var req struct {
				MediaGainDB     *float64 `json:"media_gain_db"`
				AssistantGainDB *float64 `json:"assistant_gain_db"`
				LoudnessNorm    *bool    `json:"loudness_norm"`
				TargetRMSDBFS   *float64 `json:"target_rms_dbfs"`
				Reset           bool     `json:"reset"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			cfg := a.player.mixer.eq.UpdateBalance(req.MediaGainDB, req.AssistantGainDB, req.LoudnessNorm, req.TargetRMSDBFS, req.Reset)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": cfg, "audio_balance": build()})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
		}
	}
	presetsHandler := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "presets": eqPresets})
	}
	stationsHandler := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(standaloneRadioStations), "stations": standaloneRadioStations})
	}
	mux.HandleFunc("/eq", eqHandler)
	mux.HandleFunc("/eq/presets", presetsHandler)
	mux.HandleFunc("/audio/gain", gainHandler)
	mux.HandleFunc("/radio/stations", stationsHandler)
	// Android-app-ready versioned local API (/api/v1/*)
	mux.HandleFunc("/api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.labStatusPayload())
	})
	mux.HandleFunc("/api/v1/eq", eqHandler)
	mux.HandleFunc("/api/v1/eq/presets", presetsHandler)
	mux.HandleFunc("/api/v1/audio/gain", gainHandler)
	mux.HandleFunc("/api/v1/radio/stations", stationsHandler)
	mux.HandleFunc("/api/v1/media/play", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/play"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/media/play-yt", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/play-yt"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/media/play-radio", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/play-radio"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/media/pause", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/pause"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/media/resume", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/resume"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/media/stop", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/stop"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/volume", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/volume"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/bt", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/bt"
		mux.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/v1/voice-intent", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/voice-intent"
		mux.ServeHTTP(w, r)
	})
	// Stage 5: Queue, Local YouTube Playlists, Favorites & Playback History API (/api/v1/*)
	mux.HandleFunc("/api/v1/queue", func(w http.ResponseWriter, r *http.Request) {
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"now_playing": a.nowPlayingMetadata(),
			"queue":       a.library.QueueSnapshot(),
		})
	})
	mux.HandleFunc("/api/v1/queue/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Kind        string `json:"kind"` // youtube | radio
			VideoID     string `json:"video_id"`
			Title       string `json:"title"`
			Artist      string `json:"artist"`
			DurationSec int64  `json:"duration_sec"`
			Query       string `json:"query"`
			Station     string `json:"station"`
			PlayNext    bool   `json:"play_next"`
			AutoPlay    bool   `json:"auto_play"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var item MediaItem
		if strings.EqualFold(req.Kind, "radio") || strings.TrimSpace(req.Station) != "" {
			cat, ok := findCatalogRadioItem(req.Station)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "stasiun radio tidak dikenal"})
				return
			}
			item = cat
		} else if strings.TrimSpace(req.VideoID) != "" && strings.TrimSpace(req.Title) != "" {
			item = MediaItem{
				ID:          "yt:" + strings.TrimSpace(req.VideoID),
				Kind:        "youtube",
				Title:       strings.TrimSpace(req.Title),
				Artist:      strings.TrimSpace(req.Artist),
				VideoID:     strings.TrimSpace(req.VideoID),
				DurationSec: req.DurationSec,
			}
		} else {
			in, isID := strings.TrimSpace(req.Query), false
			if in == "" && strings.TrimSpace(req.VideoID) != "" {
				in, isID = strings.TrimSpace(req.VideoID), true
			}
			if in == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "query, video_id, atau station diperlukan"})
				return
			}
			resolved, _, err := a.resolveYouTubeMetadata(r.Context(), in, isID)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			item = resolved
		}
		wasEmpty := a.library.QueueSnapshot().Total == 0
		snap, err := a.library.Enqueue(item, req.PlayNext)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.AutoPlay && (wasEmpty || (a.media != nil && !a.media.IsActive())) {
			if cur, ok := a.library.CurrentItem(); ok {
				_, _ = a.playMediaItemOnDemand(r.Context(), cur, snap.Source)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item.sanitizeForStorage(), "queue": a.library.QueueSnapshot()})
	})
	mux.HandleFunc("/api/v1/queue/next", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		item, snap, err := a.queuePlayNext(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "queue": snap})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "queue": snap, "now_playing": a.nowPlayingMetadata()})
	})
	mux.HandleFunc("/api/v1/queue/prev", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		item, snap, err := a.queuePlayPrev(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "queue": snap})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "queue": snap, "now_playing": a.nowPlayingMetadata()})
	})
	mux.HandleFunc("/api/v1/queue/jump", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Index int `json:"index"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		item, err := a.library.JumpTo(req.Index)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		played, perr := a.playMediaItemOnDemand(r.Context(), item, a.library.QueueSnapshot().Source)
		if perr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": perr.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": played, "queue": a.library.QueueSnapshot()})
	})
	mux.HandleFunc("/api/v1/queue/remove", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Index int `json:"index"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		removed, snap, err := a.library.RemoveFromQueue(req.Index)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed, "queue": snap})
	})
	mux.HandleFunc("/api/v1/queue/reorder", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			From int `json:"from"`
			To   int `json:"to"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		snap, err := a.library.ReorderQueue(req.From, req.To)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queue": snap, "now_playing": a.nowPlayingMetadata()})
	})
	mux.HandleFunc("/api/v1/queue/clear", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		snap := a.library.ClearQueue()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queue": snap})
	})
	mux.HandleFunc("/api/v1/queue/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Shuffle *bool  `json:"shuffle"`
			Repeat  string `json:"repeat"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var rp *RepeatMode
		if strings.TrimSpace(req.Repeat) != "" {
			mode, ok := parseRepeatMode(req.Repeat)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "repeat harus off, one, atau all"})
				return
			}
			rp = &mode
		}
		snap := a.library.SetMode(req.Shuffle, rp)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queue": snap})
	})
	mux.HandleFunc("/api/v1/playlists", func(w http.ResponseWriter, r *http.Request) {
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			pls := a.library.ListPlaylists()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(pls), "playlists": pls})
		case http.MethodPost:
			var req struct {
				Name string `json:"name"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			pl, created, err := a.library.CreatePlaylist(req.Name)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "created": created, "playlist": pl})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
		}
	})
	mux.HandleFunc("/api/v1/playlists/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		key := req.ID
		if key == "" {
			key = req.Name
		}
		removed, ok := a.library.DeletePlaylist(key)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "playlist tidak ditemukan"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	})
	mux.HandleFunc("/api/v1/playlists/items/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Playlist    string `json:"playlist"`
			Current     bool   `json:"current"`
			VideoID     string `json:"video_id"`
			Title       string `json:"title"`
			Artist      string `json:"artist"`
			DurationSec int64  `json:"duration_sec"`
			Query       string `json:"query"`
			AutoCreate  bool   `json:"auto_create"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var item MediaItem
		if req.Current {
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "tidak ada media yang sedang diputar"})
				return
			}
			item = cur
		} else if strings.TrimSpace(req.VideoID) != "" && strings.TrimSpace(req.Title) != "" {
			item = MediaItem{
				ID:          "yt:" + strings.TrimSpace(req.VideoID),
				Kind:        "youtube",
				Title:       strings.TrimSpace(req.Title),
				Artist:      strings.TrimSpace(req.Artist),
				VideoID:     strings.TrimSpace(req.VideoID),
				DurationSec: req.DurationSec,
			}
		} else {
			in, isID := strings.TrimSpace(req.Query), false
			if in == "" && strings.TrimSpace(req.VideoID) != "" {
				in, isID = strings.TrimSpace(req.VideoID), true
			}
			if in == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "current, query, atau video_id diperlukan"})
				return
			}
			resolved, _, err := a.resolveYouTubeMetadata(r.Context(), in, isID)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			item = resolved
		}
		pl, saved, err := a.library.AddItemToPlaylist(req.Playlist, item, req.AutoCreate)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": pl, "item": saved})
	})
	mux.HandleFunc("/api/v1/playlists/items/remove", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Playlist string `json:"playlist"`
			Index    *int   `json:"index"`
			ItemID   string `json:"item_id"`
			VideoID  string `json:"video_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		idx := -1
		if req.Index != nil {
			idx = *req.Index
		}
		idKey := req.ItemID
		if idKey == "" {
			idKey = req.VideoID
		}
		pl, removed, err := a.library.RemoveItemFromPlaylist(req.Playlist, idx, idKey)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": pl, "removed": removed})
	})
	mux.HandleFunc("/api/v1/playlists/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Playlist string `json:"playlist"`
			Name     string `json:"name"`
			Index    int    `json:"index"`
			Shuffle  *bool  `json:"shuffle"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		key := req.Playlist
		if key == "" {
			key = req.Name
		}
		pl, played, snap, err := a.playPlaylistByName(r.Context(), key, req.Index, req.Shuffle)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": pl.Name, "item": played, "queue": snap, "now_playing": a.nowPlayingMetadata()})
	})
	mux.HandleFunc("/api/v1/favorites", func(w http.ResponseWriter, r *http.Request) {
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		kind := r.URL.Query().Get("kind")
		favs := a.library.ListFavorites(kind)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(favs), "favorites": favs})
	})
	mux.HandleFunc("/api/v1/favorites/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Current     bool   `json:"current"`
			Kind        string `json:"kind"` // youtube | radio
			Station     string `json:"station"`
			VideoID     string `json:"video_id"`
			Title       string `json:"title"`
			Artist      string `json:"artist"`
			DurationSec int64  `json:"duration_sec"`
			Query       string `json:"query"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var item MediaItem
		if req.Current {
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "tidak ada lagu atau radio yang sedang diputar"})
				return
			}
			item = cur
		} else if strings.EqualFold(req.Kind, "radio") || strings.TrimSpace(req.Station) != "" {
			cat, ok := findCatalogRadioItem(req.Station)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "stasiun radio tidak dikenal"})
				return
			}
			item = cat
		} else if strings.TrimSpace(req.VideoID) != "" && strings.TrimSpace(req.Title) != "" {
			item = MediaItem{
				ID:          "yt:" + strings.TrimSpace(req.VideoID),
				Kind:        "youtube",
				Title:       strings.TrimSpace(req.Title),
				Artist:      strings.TrimSpace(req.Artist),
				VideoID:     strings.TrimSpace(req.VideoID),
				DurationSec: req.DurationSec,
			}
		} else {
			in, isID := strings.TrimSpace(req.Query), false
			if in == "" && strings.TrimSpace(req.VideoID) != "" {
				in, isID = strings.TrimSpace(req.VideoID), true
			}
			if in == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "current, station, video_id, atau query diperlukan"})
				return
			}
			resolved, _, err := a.resolveYouTubeMetadata(r.Context(), in, isID)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			item = resolved
		}
		saved, added, err := a.library.AddFavorite(item)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "added": added, "item": saved})
	})
	mux.HandleFunc("/api/v1/favorites/remove", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		var req struct {
			Current   bool   `json:"current"`
			ID        string `json:"id"`
			VideoID   string `json:"video_id"`
			StationID string `json:"station_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		key := req.ID
		if req.Current {
			if cur, ok := a.currentMediaItemSnapshot(); ok {
				key = cur.ID
			}
		}
		if key == "" {
			key = req.VideoID
		}
		if key == "" {
			key = req.StationID
		}
		removed, ok := a.library.RemoveFavorite(key)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "item favorit tidak ditemukan"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	})
	mux.HandleFunc("/api/v1/favorites/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Kind    string `json:"kind"` // all | youtube | radio
			Shuffle *bool  `json:"shuffle"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req)
		item, snap, err := a.playFavoritesQueue(r.Context(), req.Kind, req.Shuffle)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "queue": snap, "now_playing": a.nowPlayingMetadata()})
	})
	mux.HandleFunc("/api/v1/history", func(w http.ResponseWriter, r *http.Request) {
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		limit := 30
		if q := r.URL.Query().Get("limit"); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				limit = n
			}
		}
		hist := a.library.ListHistory(limit)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(hist), "history": hist})
	})
	mux.HandleFunc("/api/v1/history/clear", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.library == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "library unavailable"})
			return
		}
		a.library.ClearHistory()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": 0})
	})
	// Stage 6: Discovery, Secure Per-Device Pairing Auth & YouTube Search
	mux.HandleFunc("/api/v1/discovery/info", func(w http.ResponseWriter, r *http.Request) {
		pairedCount := 0
		pwActive, pwRem := false, 0
		if a.apiAuth != nil {
			pairedCount = a.apiAuth.PairedCount()
			pwActive, pwRem = a.apiAuth.PairingWindowStatus()
		}
		tlsOn := a.apiTLS != nil
		tlsFP := ""
		apiPort := 18080
		if a.apiTLS != nil {
			tlsFP = a.apiTLS.SHA256Hex
			apiPort = lanTLSPort
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                        true,
			"device_id":                 a.deviceID,
			"name":                      "Clova ON+",
			"model":                     "clova-on-plus",
			"version":                   clovaVersion(),
			"stage":                     "hybrid",
			"api_version":               "v1",
			"api_port":                  apiPort,
			"tls":                       tlsOn,
			"tls_port":                  lanTLSPort,
			"tls_sha256":                tlsFP,
			"discovery_port":            lanDiscoveryUDPPort,
			"pair_required":              true,
			"physical_confirm_supported": true,
			"pair_window_active":         pwActive,
			"pair_window_remaining_sec": pwRem,
			"paired_clients":            pairedCount,
			"state":                     a.State().String(),
		})
	})
	mux.HandleFunc("/api/v1/auth/pair-window", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Announce *bool `json:"announce"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req)
		announce := true
		if req.Announce != nil {
			announce = *req.Announce
		}
		pin, until := a.activatePhysicalPairing("api_trigger", announce)
		resp := map[string]any{
			"ok":            true,
			"expires_at":    until.Unix(),
			"remaining_sec": int(time.Until(until).Seconds()),
		}
		if isLoopbackRemote(r.RemoteAddr) {
			resp["pair_pin"] = pin
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("/api/v1/auth/info", func(w http.ResponseWriter, r *http.Request) {
		if a.apiAuth == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "auth unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auth": a.apiAuth.LoopbackInfo()})
	})
	mux.HandleFunc("/api/v1/auth/pair", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.apiAuth == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "auth unavailable"})
			return
		}
		var req struct {
			PIN             string `json:"pin"`
			ClientProof     string `json:"client_proof"`
			ClientNonce     string `json:"client_nonce"`
			TLSSHA256       string `json:"tls_sha256"`
			ClientName      string `json:"client_name"`
			PhysicalConfirm bool   `json:"physical_confirm"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		actualTLS := ""
		if a.apiTLS != nil {
			actualTLS = a.apiTLS.SHA256Hex
		}
		var (
			tok         PairedClientToken
			serverProof string
			code        int
			err         error
		)
		if req.PhysicalConfirm {
			tok, code, err = a.apiAuth.PairWithPhysicalConfirm(req.TLSSHA256, actualTLS, req.ClientName)
		} else {
			tok, serverProof, code, err = a.apiAuth.PairWithChannelBinding(
				req.PIN, req.ClientProof, req.ClientNonce, req.TLSSHA256, actualTLS, req.ClientName,
			)
		}
		if err != nil {
			writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.playPairingSuccessChime()
		setLED("idle")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"device_id":        a.deviceID,
			"name":             "Clova ON+",
			"model":            "clova-on-plus",
			"version":          clovaVersion(),
			"tls_sha256":       actualTLS,
			"server_proof":     serverProof,
			"physical_confirm": req.PhysicalConfirm,
			"token_id":         tok.ID,
			"token":            tok.Token,
			"client_name":      tok.ClientName,
			"created_at":       tok.CreatedAt,
		})
	})
	mux.HandleFunc("/api/v1/auth/verify", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"device_id": a.deviceID,
			"name":      "Clova ON+",
			"version":   clovaVersion(),
			"state":     a.State().String(),
		})
	})
	mux.HandleFunc("/api/v1/auth/rotate-pin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.apiAuth == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "auth unavailable"})
			return
		}
		newPIN := a.apiAuth.RotatePIN()
		resp := map[string]any{"ok": true}
		if isLoopbackRemote(r.RemoteAddr) {
			resp["pair_pin"] = newPIN
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("/api/v1/auth/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		if a.apiAuth == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "auth unavailable"})
			return
		}
		var req struct {
			TokenID string `json:"token_id"`
			Token   string `json:"token"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req)
		key := req.TokenID
		if key == "" {
			key = req.Token
		}
		if key == "" {
			key = extractBearerToken(r)
		}
		revoked := a.apiAuth.RevokeToken(key)
		writeJSON(w, http.StatusOK, map[string]any{"ok": revoked, "revoked": revoked})
	})
	mux.HandleFunc("/api/v1/youtube/search", func(w http.ResponseWriter, r *http.Request) {
		if a.yt == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "youtube search unavailable"})
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		limit := 8
		if l := strings.TrimSpace(r.URL.Query().Get("limit")); l != "" {
			if n, err := strconv.Atoi(l); err == nil && n > 0 {
				limit = n
			}
		}
		if q == "" && r.Method == http.MethodPost {
			var req struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req)
			q = strings.TrimSpace(req.Query)
			if req.Limit > 0 {
				limit = req.Limit
			}
		}
		if q == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "parameter q / query diperlukan"})
			return
		}
		res, err := a.yt.Search(r.Context(), q, limit)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("/bt", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Enabled  bool `json:"enabled"`
			Announce bool `json:"announce"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		go a.setBluetoothModeWithFeedback(req.Enabled, req.Announce)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "enabled": req.Enabled})
	})
	a.registerV150Routes(mux)
	return mux
}

func (a *ClovaApp) startLabControlServer(addr string) {
	if addr == "" {
		addr = labCtlListenAddr
	}
	baseMux := a.newLabControlMux()
	var handler http.Handler = baseMux
	if a.apiAuth != nil {
		handler = a.apiAuth.WrapHandler(baseMux)
	}

	// 1. Strictly loopback-only HTTP on 127.0.0.1:18080 (local watchdog & admin CLI only)
	loopSrv := &http.Server{
		Addr:              labCtlListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		fmt.Printf("[LOCAL-API] Loopback admin HTTP aktif di http://%s\n", labCtlListenAddr)
		if err := loopSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Printf("[LOCAL-API] Loopback HTTP error: %v\n", err)
		}
	}()

	// 2. Stage 7 Encrypted LAN HTTPS on 0.0.0.0:18443 (NEVER expose plaintext HTTP on LAN!)
	if a.apiAuth != nil && a.apiTLS != nil {
		tlsSrv := &http.Server{
			Addr:              lanTLSListenAddr,
			Handler:           handler,
			TLSConfig:         a.apiTLS.TLSConfig,
			ReadHeaderTimeout: 5 * time.Second,
		}
		a.startLANDiscoveryResponder(lanDiscoveryUDPPort)
		go func() {
			fmt.Printf("[LOCAL-API] LAN HTTPS (TLS 1.2+, ECDSA P-256) aktif di https://%s (sha256=%s...)\n",
				lanTLSListenAddr, a.apiTLS.SHA256Hex[:16])
			if err := tlsSrv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
				fmt.Printf("[LOCAL-API] LAN HTTPS error: %v\n", err)
			}
		}()
	} else {
		fmt.Println("[LOCAL-API] LAN HTTPS dinonaktifkan (apiAuth atau apiTLS belum siap)")
	}
	go func() {
		_ = os.MkdirAll(filepath.Dir(labHeartbeatPath), 0o755)
		for {
			line := fmt.Sprintf("%d %d %s\n", os.Getpid(), time.Now().Unix(), a.State().String())
			_ = os.WriteFile(labHeartbeatPath, []byte(line), 0o600)
			time.Sleep(2 * time.Second)
		}
	}()
}

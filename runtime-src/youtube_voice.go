package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultLabYouTubeBin  = "/tmp/clova-mini-media-lab/clova-yt-rust-arm64"
	altLabYouTubeBin      = "/tmp/clova-rust-youtube-lab/clova-yt-rust-arm64"
	prodYouTubeBin        = "/usr/local/bin/clova-yt-rust"
	ytExtractTimeout      = 22 * time.Second
	ytMinMemAvailableKB   = 16384 // 16 MiB OOM floor before spawning Rust helper
	ytMaxRefreshesPerPlay = 2
)

// YouTubeExtractResult mirrors the JSON stdout of clova-yt-rust.
type YouTubeExtractResult struct {
	OK            bool   `json:"ok"`
	VideoID       string `json:"video_id"`
	Title         string `json:"title"`
	Channel       string `json:"channel"`
	DurationSec   int64  `json:"duration_sec"`
	Client        string `json:"client"`
	ITag          int    `json:"itag"`
	Mime          string `json:"mime"`
	Bitrate       int64  `json:"bitrate"`
	ContentLength int64  `json:"content_length"`
	CipherUsed    bool   `json:"cipher_used"`
	HasNParam     bool   `json:"has_n_param"`
	ExpireTS      int64  `json:"expire_ts"`
	TTLSec        int64  `json:"ttl_sec"`
	SearchMs      int64  `json:"search_ms"`
	ExtractMs     int64  `json:"extract_ms"`
	URL           string `json:"url"`
	UserAgent     string `json:"user_agent"`
	Error         string `json:"error,omitempty"`
}

// YouTubeRunner invokes clova-yt-rust strictly on-demand (never as a daemon).
// Single-flight cancellation ensures rapid back-to-back voice requests cancel stale lookups.
type YouTubeRunner struct {
	binOverride string
	memCheckFn  func() int64 // returns MemAvailable KB; <=0 skips check (non-Linux tests)

	mu            sync.Mutex
	activeCancel  context.CancelFunc
	activePID     atomic.Int32
	totalCalls    atomic.Int64
	successCalls  atomic.Int64
	failedCalls   atomic.Int64
	refreshCalls  atomic.Int64
	lastWallMs    atomic.Int64
	lastVideoID   atomic.Value
	lastTitle     atomic.Value
	lastErr       atomic.Value
	lastExpireTS  atomic.Int64
}

func NewYouTubeRunner() *YouTubeRunner {
	return &YouTubeRunner{
		memCheckFn: readMemAvailableKB,
	}
}

func readMemAvailableKB() int64 {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var avail, free, cached, buffers int64
	for _, ln := range strings.Split(string(raw), "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemAvailable:":
			avail = v
		case "MemFree:":
			free = v
		case "Cached:":
			cached = v
		case "Buffers:":
			buffers = v
		}
	}
	if avail == 0 {
		avail = free + cached + buffers
	}
	return avail
}

func (y *YouTubeRunner) ResolveBin() string {
	candidates := []string{
		strings.TrimSpace(y.binOverride),
		strings.TrimSpace(os.Getenv("CLOVA_YT_BIN")),
		defaultLabYouTubeBin,
		altLabYouTubeBin,
		prodYouTubeBin,
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func (y *YouTubeRunner) runOnce(ctx context.Context, subcmd, input string, isRefresh bool) (YouTubeExtractResult, error) {
	var res YouTubeExtractResult
	input = strings.TrimSpace(input)
	if input == "" {
		return res, fmt.Errorf("query/video_id YouTube kosong")
	}
	bin := y.ResolveBin()
	if bin == "" {
		err := fmt.Errorf("binary clova-yt-rust tidak ditemukan")
		y.failedCalls.Add(1)
		y.lastErr.Store(err.Error())
		return res, err
	}
	if y.memCheckFn != nil {
		if avail := y.memCheckFn(); avail > 0 && avail < ytMinMemAvailableKB {
			err := fmt.Errorf("RAM tersedia terlalu rendah (%d KiB < %d KiB)", avail, ytMinMemAvailableKB)
			y.failedCalls.Add(1)
			y.lastErr.Store(err.Error())
			return res, err
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, ytExtractTimeout)
	y.mu.Lock()
	if y.activeCancel != nil {
		y.activeCancel()
	}
	y.activeCancel = cancel
	y.mu.Unlock()
	defer func() {
		cancel()
		y.mu.Lock()
		y.activeCancel = nil
		y.mu.Unlock()
	}()

	y.totalCalls.Add(1)
	if isRefresh {
		y.refreshCalls.Add(1)
	}
	t0 := time.Now()
	cmd := exec.CommandContext(runCtx, bin, subcmd, input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		y.failedCalls.Add(1)
		y.lastErr.Store(err.Error())
		return res, fmt.Errorf("gagal menjalankan clova-yt-rust: %w", err)
	}
	y.activePID.Store(int32(cmd.Process.Pid))
	waitErr := cmd.Wait()
	y.activePID.Store(0) // Guaranteed process exit: zero daemon/residual process
	y.lastWallMs.Store(time.Since(t0).Milliseconds())

	rawOut := strings.TrimSpace(stdout.String())
	if rawOut != "" {
		_ = json.Unmarshal([]byte(rawOut), &res)
	}
	if waitErr != nil {
		errMsg := res.Error
		if errMsg == "" {
			errMsg = strings.TrimSpace(stderr.String())
		}
		if errMsg == "" {
			errMsg = waitErr.Error()
		}
		if runCtx.Err() == context.DeadlineExceeded {
			errMsg = "timeout ekstraksi YouTube (" + ytExtractTimeout.String() + ")"
		}
		y.failedCalls.Add(1)
		y.lastErr.Store(errMsg)
		return res, fmt.Errorf("ekstraksi YouTube gagal: %s", errMsg)
	}
	if !res.OK || strings.TrimSpace(res.URL) == "" {
		errMsg := res.Error
		if errMsg == "" {
			errMsg = "respons JSON clova-yt-rust tidak valid atau URL kosong"
		}
		y.failedCalls.Add(1)
		y.lastErr.Store(errMsg)
		return res, fmt.Errorf("ekstraksi YouTube gagal: %s", errMsg)
	}
	if _, err := validateNativeStreamURL(res.URL); err != nil {
		y.failedCalls.Add(1)
		y.lastErr.Store(err.Error())
		return res, fmt.Errorf("URL hasil ekstraksi tidak valid: %w", err)
	}

	y.successCalls.Add(1)
	y.lastErr.Store("")
	y.lastVideoID.Store(res.VideoID)
	y.lastTitle.Store(res.Title)
	y.lastExpireTS.Store(res.ExpireTS)
	fmt.Printf("[YT-RUST] %s OK vid=%s title=%q client=%s itag=%d ttl=%ds wall=%dms (exited)\n",
		subcmd, res.VideoID, res.Title, res.Client, res.ITag, res.TTLSec, time.Since(t0).Milliseconds())
	return res, nil
}

type YouTubeSearchItem struct {
	VideoID      string `json:"video_id"`
	Title        string `json:"title"`
	Channel      string `json:"channel"`
	DurationSec  int64  `json:"duration_sec"`
	DurationText string `json:"duration_text"`
}

type YouTubeSearchResult struct {
	OK       bool                `json:"ok"`
	Query    string              `json:"query"`
	Results  []YouTubeSearchItem `json:"results"`
	SearchMs int64               `json:"search_ms"`
	Error    string              `json:"error,omitempty"`
}

func (y *YouTubeRunner) Search(ctx context.Context, query string, limit int) (YouTubeSearchResult, error) {
	var res YouTubeSearchResult
	query = strings.TrimSpace(query)
	if query == "" {
		return res, fmt.Errorf("query pencarian YouTube kosong")
	}
	if limit <= 0 {
		limit = 8
	}
	if limit > 15 {
		limit = 15
	}
	bin := y.ResolveBin()
	if bin == "" {
		return res, fmt.Errorf("binary clova-yt-rust tidak ditemukan")
	}
	if y.memCheckFn != nil {
		if avail := y.memCheckFn(); avail > 0 && avail < ytMinMemAvailableKB {
			return res, fmt.Errorf("RAM tersedia terlalu rendah (%d KiB < %d KiB)", avail, ytMinMemAvailableKB)
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, ytExtractTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, "search", query, "--limit", strconv.Itoa(limit))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return res, fmt.Errorf("gagal menjalankan clova-yt-rust search: %w", err)
	}
	y.activePID.Store(int32(cmd.Process.Pid))
	waitErr := cmd.Wait()
	y.activePID.Store(0)
	rawOut := strings.TrimSpace(stdout.String())
	if rawOut != "" {
		_ = json.Unmarshal([]byte(rawOut), &res)
	}
	if waitErr != nil || !res.OK {
		msg := res.Error
		if msg == "" {
			msg = strings.TrimSpace(stderr.String())
		}
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		if msg == "" {
			msg = "pencarian YouTube gagal"
		}
		return res, fmt.Errorf("%s", msg)
	}
	if res.Results == nil {
		res.Results = []YouTubeSearchItem{}
	}
	return res, nil
}

func (y *YouTubeRunner) Resolve(ctx context.Context, query string) (YouTubeExtractResult, error) {
	return y.runOnce(ctx, "resolve", query, false)
}

func (y *YouTubeRunner) ExtractByID(ctx context.Context, videoID string) (YouTubeExtractResult, error) {
	return y.runOnce(ctx, "extract", videoID, true)
}

func (y *YouTubeRunner) Stats() map[string]any {
	vid, _ := y.lastVideoID.Load().(string)
	title, _ := y.lastTitle.Load().(string)
	lerr, _ := y.lastErr.Load().(string)
	return map[string]any{
		"bin":            y.ResolveBin(),
		"on_demand_only": true,
		"active_pid":     y.activePID.Load(),
		"total_calls":    y.totalCalls.Load(),
		"success_calls":  y.successCalls.Load(),
		"failed_calls":   y.failedCalls.Load(),
		"refresh_calls":  y.refreshCalls.Load(),
		"last_wall_ms":   y.lastWallMs.Load(),
		"last_video_id":  vid,
		"last_title":     title,
		"last_expire_ts": y.lastExpireTS.Load(),
		"last_err":       lerr,
	}
}

// ---------- Standalone Indonesian Radio Directory (Live-Verified Stage 4) ----------

type radioStation struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	City    string   `json:"city"`
	Genre   string   `json:"genre"`
	Aliases []string `json:"aliases"`
	URL     string   `json:"url"`
}

var standaloneRadioStations = []radioStation{
	{
		ID:      "iradio_jakarta",
		Name:    "iRadio 101.4 FM Jakarta",
		City:    "Jakarta",
		Genre:   "Musik Indonesia",
		Aliases: []string{"iradio jakarta", "i radio jakarta", "i-radio jakarta", "iradio fm", "iradio", "i radio", "i-radio", "eye radio", "ai radio", "radiojar"},
		URL:     "https://stream.radiojar.com/4ywdgup3bnzuv",
	},
	{
		ID:      "gen_fm_surabaya",
		Name:    "Gen FM Surabaya",
		City:    "Surabaya",
		Genre:   "Pop & Hits",
		Aliases: []string{"gen fm surabaya", "genfm surabaya", "gen surabaya", "gen fm", "genfm"},
		URL:     "http://ic.mari.co.id:8000/gensbyfm",
	},
	{
		ID:      "gen_fm_jakarta",
		Name:    "Gen FM Jakarta",
		City:    "Jakarta",
		Genre:   "Pop & Hits",
		Aliases: []string{"gen fm jakarta", "genfm jakarta", "gen jakarta"},
		URL:     "http://wz.mari.co.id:1935/mpa_genfm/genfm/playlist.m3u8",
	},
	{
		ID:      "prambors_jakarta",
		Name:    "Prambors 102.2 FM",
		City:    "Jakarta",
		Genre:   "Top 40 & Anak Muda",
		Aliases: []string{"prambors fm", "prambors jakarta", "prambors", "revma", "revma radio"},
		URL:     "https://stream.rcs.revma.com/h77wwp48kxcwv",
	},
	{
		ID:      "hardrock_fm",
		Name:    "Hard Rock 87.6 FM Jakarta",
		City:    "Jakarta",
		Genre:   "Lifestyle & Hits",
		Aliases: []string{"hard rock fm", "hardrock fm", "hard rock", "hardrock"},
		URL:     "https://stream.radiojar.com/7csmg90fuqruv",
	},
	{
		ID:      "jak_fm",
		Name:    "Jak 101 FM",
		City:    "Jakarta",
		Genre:   "Adult Contemporary",
		Aliases: []string{"jak fm jakarta", "jak fm", "jakfm", "jack fm"},
		URL:     "http://wz.mari.co.id:1935/web_jakfm/jakfm/playlist.m3u8",
	},
	{
		ID:      "kis_fm",
		Name:    "Kis 95.1 FM",
		City:    "Jakarta",
		Genre:   "Pop & Easy Listening",
		Aliases: []string{"kis fm", "kisfm", "kiss fm"},
		URL:     "https://ic2.mari.co.id:8443/kisfm",
	},
	{
		ID:      "mustang_fm",
		Name:    "Mustang 88 FM",
		City:    "Jakarta",
		Genre:   "Pop & Hits",
		Aliases: []string{"mustang fm", "mustang 88", "mustang"},
		URL:     "https://ic2.mari.co.id:8443/mustangfm",
	},
	{
		ID:      "most_radio",
		Name:    "Most Radio 105.8 FM",
		City:    "Jakarta",
		Genre:   "Classic Hits 80s-90s",
		Aliases: []string{"most radio", "most fm", "mostfm"},
		URL:     "http://wz.mari.co.id:1935/web_mostfm/mostfm/playlist.m3u8",
	},
	{
		ID:      "hot_fm",
		Name:    "Hot 93.2 FM",
		City:    "Jakarta",
		Genre:   "Dangdut & Pop Melayu",
		Aliases: []string{"hot fm", "hotfm", "hot 93.2"},
		URL:     "http://wz.mari.co.id:1935/web_hotfm/hotfm/playlist.m3u8",
	},
	{
		ID:      "delta_fm",
		Name:    "Delta 99.1 FM",
		City:    "Jakarta",
		Genre:   "Lagu Enak & Nostalgia",
		Aliases: []string{"delta fm", "deltafm", "delta 99"},
		URL:     "https://stream.rcs.revma.com/k02rmq48kxcwv",
	},
	{
		ID:      "female_radio",
		Name:    "FeMale Radio 97.9 FM",
		City:    "Jakarta",
		Genre:   "Adult Contemporary",
		Aliases: []string{"female radio", "female fm", "femalefm"},
		URL:     "https://stream.rcs.revma.com/9thenqqd2ncwv",
	},
	{
		ID:      "bahana_fm",
		Name:    "Bahana 101.8 FM",
		City:    "Jakarta",
		Genre:   "Pop & Easy Listening",
		Aliases: []string{"bahana fm", "bahanafm", "radio bahana"},
		URL:     "https://c3.siar.us/proxy/bahanafm/stream",
	},
	{
		ID:      "trax_fm",
		Name:    "Trax FM",
		City:    "Jakarta",
		Genre:   "Indie & Anak Muda",
		Aliases: []string{"trax fm", "traxfm", "tracks fm"},
		URL:     "https://traxfm.radioca.st/live",
	},
	{
		ID:      "elshinta_jakarta",
		Name:    "Elshinta 90.0 FM Jakarta",
		City:    "Jakarta",
		Genre:   "Berita & Informasi",
		Aliases: []string{"elshinta jakarta", "elshinta fm", "elshinta", "elsinta"},
		URL:     "https://stream-ssl.arenastreaming.com:8000/jakarta",
	},
	{
		ID:      "elshinta_surabaya",
		Name:    "Elshinta Surabaya",
		City:    "Surabaya",
		Genre:   "Berita & Informasi",
		Aliases: []string{"elshinta surabaya", "elsinta surabaya"},
		URL:     "https://stream-ssl.arenastreaming.com:8030/surabaya",
	},
	{
		ID:      "elshinta_bandung",
		Name:    "Elshinta Bandung",
		City:    "Bandung",
		Genre:   "Berita & Informasi",
		Aliases: []string{"elshinta bandung", "elsinta bandung"},
		URL:     "https://stream-ssl.arenastreaming.com:8005/bandung",
	},
	{
		ID:      "suara_surabaya",
		Name:    "Suara Surabaya 100 FM",
		City:    "Surabaya",
		Genre:   "Berita & Lalu Lintas",
		Aliases: []string{"suara surabaya fm", "suara surabaya", "ssfm", "ss fm"},
		URL:     "http://c5.siar.us/proxy/ssfm/stream",
	},
	{
		ID:      "sonora_jakarta",
		Name:    "Sonora 92.0 FM Jakarta",
		City:    "Jakarta",
		Genre:   "Berita & Musik",
		Aliases: []string{"sonora fm jakarta", "sonora fm", "sonora jakarta", "sonora"},
		URL:     "https://sonora-radio.arenastreaming.com/8130/stream",
	},
	{
		ID:      "rri_pro3",
		Name:    "RRI Pro 3 KBRN",
		City:    "Nasional",
		Genre:   "Berita Nasional",
		Aliases: []string{"rri pro 3", "rri pro3", "rri kbrn", "kbrn", "rri"},
		URL:     "https://stream-node0.rri.co.id/streaming/14/9014/kbrn.mp3",
	},
	{
		ID:      "rri_pro1_bandung",
		Name:    "RRI Pro 1 Bandung",
		City:    "Bandung",
		Genre:   "Berita & Budaya",
		Aliases: []string{"rri pro 1 bandung", "rri pro 1", "rri pro1"},
		URL:     "https://stream-node0.rri.co.id/streaming/15/9015/rribandungpro1.mp3",
	},
	{
		ID:      "rri_pro2_makassar",
		Name:    "RRI Pro 2 Makassar",
		City:    "Makassar",
		Genre:   "Musik & Kreativitas",
		Aliases: []string{"rri pro 2 makassar", "rri pro 2", "rri pro2"},
		URL:     "https://stream-node0.rri.co.id/streaming/22/9022/rrimakasarpro2.mp3",
	},
	{
		ID:      "bens_radio",
		Name:    "Bens Radio 106.2 FM",
		City:    "Jakarta",
		Genre:   "Budaya Betawi & Dangdut",
		Aliases: []string{"bens radio", "bens fm", "bensradio"},
		URL:     "https://streaming.bensradio.com:8522/stream",
	},
}

func matchStandaloneRadio(input string) (name, streamURL string, ok bool) {
	q := strings.TrimSpace(input)
	if q == "" {
		return standaloneRadioStations[1].Name, standaloneRadioStations[1].URL, true
	}
	if strings.HasPrefix(strings.ToLower(q), "http://") || strings.HasPrefix(strings.ToLower(q), "https://") {
		if u, err := validateNativeStreamURL(q); err == nil {
			return u.Host, u.String(), true
		}
	}
	norm := strings.TrimRight(normalizeIndonesianText(q), ".,!?")
	// Match by ID or longest alias (word-boundary safe so "most" doesn't collide inside random song titles)
	bestLen := 0
	padded := " " + norm + " "
	for _, st := range standaloneRadioStations {
		if norm == st.ID {
			return st.Name, st.URL, true
		}
		for _, alias := range st.Aliases {
			if strings.Contains(padded, " "+alias+" ") && len(alias) > bestLen {
				bestLen = len(alias)
				name = st.Name
				streamURL = st.URL
				ok = true
			}
		}
	}
	if ok {
		return name, streamURL, true
	}
	// Bare "radio" defaults to verified Stage 2 Gen FM Surabaya
	if norm == "radio" || norm == "stasiun radio" {
		return standaloneRadioStations[1].Name, standaloneRadioStations[1].URL, true
	}
	return "", "", false
}

// ---------- Deterministic Indonesian Voice Intent Parser ----------

type VoiceIntentKind string

const (
	IntentNone           VoiceIntentKind = ""
	IntentPlayYouTube    VoiceIntentKind = "play_youtube"
	IntentPlayRadio      VoiceIntentKind = "play_radio"
	IntentPause          VoiceIntentKind = "pause"
	IntentResume         VoiceIntentKind = "resume"
	IntentStop           VoiceIntentKind = "stop"
	IntentSetVolume      VoiceIntentKind = "set_volume"
	IntentAdjustVolume   VoiceIntentKind = "adjust_volume"
	IntentSetEQPreset    VoiceIntentKind = "set_eq_preset"
	IntentAdjustEQ       VoiceIntentKind = "adjust_eq"
	IntentToggleEQ       VoiceIntentKind = "toggle_eq"
	IntentNext           VoiceIntentKind = "queue_next"
	IntentPrevious       VoiceIntentKind = "queue_prev"
	IntentShuffle        VoiceIntentKind = "queue_shuffle"
	IntentRepeat         VoiceIntentKind = "queue_repeat"
	IntentFavoriteAdd    VoiceIntentKind = "favorite_add"
	IntentFavoriteRemove VoiceIntentKind = "favorite_remove"
	IntentFavoritePlay   VoiceIntentKind = "favorite_play"
	IntentPlaylistCreate VoiceIntentKind = "playlist_create"
	IntentPlaylistAdd    VoiceIntentKind = "playlist_add"
	IntentPlaylistPlay   VoiceIntentKind = "playlist_play"
	IntentQueueAdd       VoiceIntentKind = "queue_add"
)

type VoiceIntent struct {
	Kind     VoiceIntentKind
	Query    string
	Playlist string
	Band     string
	Value    int
	RawSTT   string
}

func normalizeIndonesianText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '/' || r == ':' || r == '.' {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func stripPolitePrefixes(s string) string {
	prefixes := []string{
		"alexa ", "clova ", "hai ", "halo ", "hei ", "hey ",
		"tolong ", "coba ", "bisa ", "minta ", "mohon ", "silakan ",
	}
	changed := true
	for changed {
		changed = false
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				s = strings.TrimSpace(strings.TrimPrefix(s, p))
				changed = true
			}
		}
	}
	for _, suf := range []string{" dong", " ya", " deh", " sekarang", " dulu"} {
		if strings.HasSuffix(s, suf) {
			cand := strings.TrimSpace(strings.TrimSuffix(s, suf))
			if cand != "" {
				s = cand
			}
		}
	}
	return s
}

func parseIndonesianVoiceIntent(raw string) VoiceIntent {
	norm := strings.TrimRight(stripPolitePrefixes(normalizeIndonesianText(raw)), ".,!?")
	if norm == "" {
		return VoiceIntent{RawSTT: raw}
	}

	// Ignore informational questions ("siapa penyanyi lagu...", "apa judul lagu...", "ceritakan...")
	for _, qword := range []string{"siapa ", "apa ", "berapa ", "kapan ", "dimana ", "mengapa ", "kenapa ", "ceritakan ", "jelaskan "} {
		if strings.HasPrefix(norm, qword) {
			return VoiceIntent{RawSTT: raw}
		}
	}

	// 1. Explicit Pause / Resume / Stop
	pauseExact := []string{
		"jeda", "jeda lagu", "jeda musik", "jeda radio", "jeda pemutaran",
		"pause", "pause lagu", "pause musik", "pause radio", "tahan musik", "tahan lagu",
	}
	for _, p := range pauseExact {
		if norm == p {
			return VoiceIntent{Kind: IntentPause, RawSTT: raw}
		}
	}
	resumeExact := []string{
		"lanjut", "lanjutkan", "lanjutkan lagu", "lanjutkan musik", "lanjutkan radio",
		"lanjutkan pemutaran", "resume", "resume lagu", "resume musik", "teruskan", "teruskan lagu", "putar lagi",
	}
	for _, r := range resumeExact {
		if norm == r {
			return VoiceIntent{Kind: IntentResume, RawSTT: raw}
		}
	}
	stopExact := []string{
		"stop", "stop lagu", "stop musik", "stop radio", "stop youtube",
		"berhenti", "berhenti putar", "hentikan", "hentikan lagu", "hentikan musik", "hentikan radio",
		"matikan lagu", "matikan musik", "matikan radio", "matikan pemutaran",
	}
	for _, st := range stopExact {
		if norm == st {
			return VoiceIntent{Kind: IntentStop, RawSTT: raw}
		}
	}

	// 1b. Queue Navigation (Next / Previous / Shuffle / Repeat)
	nextExact := []string{
		"next", "next lagu", "skip", "skip lagu", "lewati", "lewati lagu",
		"selanjutnya", "lagu selanjutnya", "berikutnya", "lagu berikutnya",
		"putar lagu berikutnya", "putar lagu selanjutnya", "ganti lagu berikutnya", "ganti lagu selanjutnya",
	}
	for _, nx := range nextExact {
		if norm == nx {
			return VoiceIntent{Kind: IntentNext, RawSTT: raw}
		}
	}
	prevExact := []string{
		"prev", "previous", "sebelumnya", "lagu sebelumnya",
		"putar lagu sebelumnya", "kembali ke lagu sebelumnya", "kembali lagu sebelumnya", "mundur lagu",
	}
	for _, pv := range prevExact {
		if norm == pv {
			return VoiceIntent{Kind: IntentPrevious, RawSTT: raw}
		}
	}
	if strings.Contains(norm, "shuffle") || strings.Contains(norm, "acak") {
		if strings.Contains(norm, "matikan") || strings.Contains(norm, "nonaktifkan") || strings.Contains(norm, "off") || strings.Contains(norm, "berhenti") {
			return VoiceIntent{Kind: IntentShuffle, Value: 0, RawSTT: raw}
		}
		return VoiceIntent{Kind: IntentShuffle, Value: 1, RawSTT: raw}
	}
	if strings.Contains(norm, "repeat") || strings.HasPrefix(norm, "ulang") || strings.Contains(norm, "ulangi ") || strings.Contains(norm, "matikan ulang") {
		if strings.Contains(norm, "matikan") || strings.Contains(norm, "nonaktifkan") || strings.Contains(norm, "off") || strings.Contains(norm, "berhenti") {
			return VoiceIntent{Kind: IntentRepeat, Query: string(RepeatOff), RawSTT: raw}
		}
		if strings.Contains(norm, "semua") || strings.Contains(norm, "all") || strings.Contains(norm, "playlist") || strings.Contains(norm, "antrean") {
			return VoiceIntent{Kind: IntentRepeat, Query: string(RepeatAll), RawSTT: raw}
		}
		if strings.Contains(norm, "satu") || strings.Contains(norm, "one") || strings.Contains(norm, "lagu ini") || norm == "ulang" || norm == "ulangi" {
			return VoiceIntent{Kind: IntentRepeat, Query: string(RepeatOne), RawSTT: raw}
		}
	}

	// 1c. Favorites & Local Playlists & Enqueue
	if strings.Contains(norm, "favorit") || norm == "suka lagu ini" || norm == "suka radio ini" {
		for _, rm := range []string{"hapus ", "batal ", "buang ", "keluarkan "} {
			if strings.HasPrefix(norm, rm) {
				return VoiceIntent{Kind: IntentFavoriteRemove, RawSTT: raw}
			}
		}
		for _, pl := range []string{"putarkan ", "putar ", "mainkan ", "nyalakan ", "dengarkan ", "dengar "} {
			if strings.HasPrefix(norm, pl) {
				kind := "all"
				if strings.Contains(norm, "radio") {
					kind = "radio"
				} else if strings.Contains(norm, "lagu") || strings.Contains(norm, "musik") || strings.Contains(norm, "youtube") {
					kind = "youtube"
				}
				return VoiceIntent{Kind: IntentFavoritePlay, Query: kind, RawSTT: raw}
			}
		}
		return VoiceIntent{Kind: IntentFavoriteAdd, RawSTT: raw}
	}
	for _, pre := range []string{"buat playlist ", "bikin playlist ", "buatkan playlist ", "tambah playlist baru "} {
		if strings.HasPrefix(norm, pre) {
			name := strings.TrimSpace(strings.TrimPrefix(norm, pre))
			if name != "" {
				return VoiceIntent{Kind: IntentPlaylistCreate, Playlist: name, RawSTT: raw}
			}
		}
	}
	if strings.Contains(norm, " ke playlist ") {
		parts := strings.SplitN(norm, " ke playlist ", 2)
		plName := strings.TrimSpace(parts[1])
		left := strings.TrimSpace(parts[0])
		if plName != "" {
			// Check if user specified a song title ("tambah lagu X ke playlist Y") vs current song ("simpan ke playlist Y")
			songQ := ""
			for _, v := range []string{"tambahkan lagu ", "tambah lagu ", "masukkan lagu ", "simpan lagu "} {
				if strings.HasPrefix(left, v) {
					cand := strings.TrimSpace(strings.TrimPrefix(left, v))
					if cand != "" && cand != "ini" {
						songQ = cleanYouTubeQuery(cand)
					}
					break
				}
			}
			return VoiceIntent{Kind: IntentPlaylistAdd, Playlist: plName, Query: songQ, RawSTT: raw}
		}
	}
	for _, pre := range []string{"putarkan playlist ", "putar playlist ", "mainkan playlist ", "nyalakan playlist ", "dengarkan playlist ", "buka playlist "} {
		if strings.HasPrefix(norm, pre) {
			plName := strings.TrimSpace(strings.TrimPrefix(norm, pre))
			if plName != "" {
				return VoiceIntent{Kind: IntentPlaylistPlay, Playlist: plName, RawSTT: raw}
			}
		}
	}
	for _, sep := range []string{" ke antrean", " ke antrian", " ke queue"} {
		if strings.HasSuffix(norm, sep) {
			left := strings.TrimSpace(strings.TrimSuffix(norm, sep))
			for _, v := range []string{"tambahkan lagu ", "tambah lagu ", "masukkan lagu ", "antrekan lagu ", "tambahkan ", "tambah ", "masukkan ", "antrekan "} {
				if strings.HasPrefix(left, v) {
					q := cleanYouTubeQuery(strings.TrimPrefix(left, v))
					if q != "" {
						return VoiceIntent{Kind: IntentQueueAdd, Query: q, RawSTT: raw}
					}
				}
			}
		}
	}
	for _, pre := range []string{"antrekan lagu ", "antrikan lagu ", "antrekan ", "tambah ke antrean ", "tambahkan ke antrean ", "tambah ke antrian "} {
		if strings.HasPrefix(norm, pre) {
			q := cleanYouTubeQuery(strings.TrimPrefix(norm, pre))
			if q != "" {
				return VoiceIntent{Kind: IntentQueueAdd, Query: q, RawSTT: raw}
			}
		}
	}

	// 2. Volume commands
	if strings.Contains(norm, "volume") || strings.Contains(norm, "suara") {
		for _, up := range []string{"besarkan", "naikkan", "keraskan", "tambah", "tinggikan"} {
			if strings.HasPrefix(norm, up+" ") || strings.Contains(norm, " "+up) {
				return VoiceIntent{Kind: IntentAdjustVolume, Value: 15, RawSTT: raw}
			}
		}
		for _, dn := range []string{"kecilkan", "turunkan", "pelankan", "kurangi", "rendahkan"} {
			if strings.HasPrefix(norm, dn+" ") || strings.Contains(norm, " "+dn) {
				return VoiceIntent{Kind: IntentAdjustVolume, Value: -15, RawSTT: raw}
			}
		}
		// Extract explicit numeric volume 0..100
		for _, tok := range strings.Fields(norm) {
			tok = strings.TrimSuffix(tok, "persen")
			if v, err := strconv.Atoi(tok); err == nil && v >= 0 && v <= 100 {
				return VoiceIntent{Kind: IntentSetVolume, Value: v, RawSTT: raw}
			}
		}
	}

	// 2b. Equalizer presets & band controls
	if strings.Contains(norm, "equalizer") || strings.Contains(norm, "ekualiser") || strings.Contains(norm, "preset ") || strings.HasPrefix(norm, "eq ") || strings.HasPrefix(norm, "mode ") {
		if strings.Contains(norm, "matikan") || strings.Contains(norm, "nonaktifkan") || strings.Contains(norm, "off") {
			return VoiceIntent{Kind: IntentToggleEQ, Value: 0, RawSTT: raw}
		}
		paddedEQ := " " + norm + " "
		if strings.Contains(paddedEQ, " reset ") || strings.Contains(paddedEQ, " normal ") || strings.Contains(paddedEQ, " flat ") || strings.Contains(paddedEQ, " netral ") {
			return VoiceIntent{Kind: IntentSetEQPreset, Query: "flat", RawSTT: raw}
		}
		for _, pname := range []string{"bass boost", "bassboost", "vocal", "vokal", "pop", "rock", "jazz"} {
			if strings.Contains(norm, pname) {
				if p, ok := lookupEQPreset(pname); ok {
					return VoiceIntent{Kind: IntentSetEQPreset, Query: p.ID, RawSTT: raw}
				}
			}
		}
		if strings.Contains(norm, "aktifkan") || strings.Contains(norm, "nyalakan") || strings.Contains(norm, " on") {
			return VoiceIntent{Kind: IntentToggleEQ, Value: 1, RawSTT: raw}
		}
	}
	for _, band := range []string{"bass", "bas", "mid", "treble", "trebel"} {
		if strings.Contains(norm, " "+band) || strings.HasPrefix(norm, band+" ") {
			for _, up := range []string{"tambah", "naikkan", "besarkan", "tingkatkan"} {
				if strings.HasPrefix(norm, up+" ") {
					return VoiceIntent{Kind: IntentAdjustEQ, Band: band, Value: 3, RawSTT: raw}
				}
			}
			for _, dn := range []string{"kurangi", "turunkan", "kecilkan"} {
				if strings.HasPrefix(norm, dn+" ") {
					return VoiceIntent{Kind: IntentAdjustEQ, Band: band, Value: -3, RawSTT: raw}
				}
			}
		}
	}

	// 3. Radio commands (STRICT PRIORITY before YouTube so radio NEVER misroutes to YouTube!)
	radioPrefixes := []string{
		"putarkan radio ", "putar radio ", "nyalakan radio ", "mainkan radio ",
		"stel radio ", "dengarkan radio ", "dengar radio ", "buka radio ",
		"ganti ke radio ", "pindah ke radio ", "pindah radio ", "ganti radio ",
		"cari radio ", "carikan radio ",
	}
	for _, p := range radioPrefixes {
		if strings.HasPrefix(norm, p) {
			station := strings.TrimSpace(strings.TrimPrefix(norm, p))
			return VoiceIntent{Kind: IntentPlayRadio, Query: station, RawSTT: raw}
		}
	}
	if norm == "putar radio" || norm == "nyalakan radio" || norm == "pindah ke radio" || norm == "ganti ke radio" || norm == "dengar radio" {
		return VoiceIntent{Kind: IntentPlayRadio, Query: "gen fm surabaya", RawSTT: raw}
	}
	// Match known radio station even WITHOUT the word "radio" (e.g. "putar iRadio", "putar Prambors", "ganti ke Gen FM", "putar Suara Surabaya")
	playVerbs := []string{
		"putarkan ", "putar ", "nyalakan ", "mainkan ", "stel ",
		"dengarkan ", "dengar ", "buka ", "ganti ke ", "pindah ke ", "ganti ", "pindah ",
	}
	for _, v := range playVerbs {
		if strings.HasPrefix(norm, v) {
			target := strings.TrimSpace(strings.TrimPrefix(norm, v))
			if target != "" && !strings.Contains(target, "youtube") {
				if _, _, isRadio := matchStandaloneRadio(target); isRadio {
					return VoiceIntent{Kind: IntentPlayRadio, Query: target, RawSTT: raw}
				}
				// Explicit "... fm" station request (never send FM station names to YouTube)
				if strings.HasSuffix(target, " fm") && !strings.HasPrefix(target, "lagu ") {
					return VoiceIntent{Kind: IntentPlayRadio, Query: target, RawSTT: raw}
				}
			}
		}
	}

	// 4. YouTube / Song search & play commands
	ytPrefixes := []string{
		"putarkan lagu ", "putar lagu ", "mainkan lagu ", "nyalakan lagu ",
		"carikan lagu ", "cari lagu ", "stel lagu ", "dengarkan lagu ", "dengar lagu ",
		"ganti lagu ", "pindah lagu ", "ganti ke lagu ", "pindah ke lagu ",
		"putarkan musik ", "putar musik ", "mainkan musik ", "nyalakan musik ", "cari musik ",
		"putarkan youtube ", "putar youtube ", "putar di youtube ", "cari di youtube ", "cari youtube ",
		"ganti ke youtube ", "pindah ke youtube ",
	}
	for _, p := range ytPrefixes {
		if strings.HasPrefix(norm, p) {
			q := cleanYouTubeQuery(strings.TrimPrefix(norm, p))
			if q != "" {
				return VoiceIntent{Kind: IntentPlayYouTube, Query: q, RawSTT: raw}
			}
		}
	}
	// Pattern: "putar <query> di youtube"
	for _, verb := range []string{"putarkan ", "putar ", "mainkan ", "cari "} {
		if strings.HasPrefix(norm, verb) && strings.HasSuffix(norm, " di youtube") {
			q := strings.TrimSuffix(strings.TrimPrefix(norm, verb), " di youtube")
			q = cleanYouTubeQuery(q)
			if q != "" {
				return VoiceIntent{Kind: IntentPlayYouTube, Query: q, RawSTT: raw}
			}
		}
	}

	return VoiceIntent{RawSTT: raw}
}

func cleanYouTubeQuery(q string) string {
	q = strings.TrimRight(strings.TrimSpace(q), ".,!?")
	for _, suf := range []string{" di youtube", " dari youtube", " lewat youtube", " dong", " ya"} {
		q = strings.TrimSpace(strings.TrimSuffix(q, suf))
	}
	for _, pre := range []string{"berjudul ", "judul ", "yang berjudul "} {
		q = strings.TrimSpace(strings.TrimPrefix(q, pre))
	}
	if q == "" || q == "lagu" || q == "musik" || q == "youtube" {
		return ""
	}
	return q
}

// ---------- ClovaApp Integration Methods ----------

func (a *ClovaApp) playYouTubeStandalone(ctx context.Context, queryOrID string, isVideoID bool) (YouTubeExtractResult, error) {
	if a.yt == nil {
		return YouTubeExtractResult{}, fmt.Errorf("YouTubeRunner belum diinisialisasi")
	}
	var (
		res YouTubeExtractResult
		err error
	)
	if isVideoID {
		res, err = a.yt.ExtractByID(ctx, queryOrID)
	} else {
		res, err = a.yt.Resolve(ctx, queryOrID)
	}
	if err != nil {
		return res, err
	}

	title := res.Title
	if title == "" {
		title = queryOrID
	}
	vid := res.VideoID
	refreshFn := func(rctx context.Context) (string, int64, error) {
		if vid == "" {
			return "", 0, fmt.Errorf("video_id kosong, tidak bisa refresh URL")
		}
		fresh, rerr := a.yt.ExtractByID(rctx, vid)
		if rerr != nil {
			return "", 0, rerr
		}
		return fresh.URL, fresh.ExpireTS, nil
	}

	opts := MediaPlayOpts{
		URL:       res.URL,
		Title:     title,
		Kind:      "music",
		Engine:    "auto",
		VideoID:   vid,
		ExpireTS:  res.ExpireTS,
		RefreshFn: refreshFn,
	}
	if a.library != nil {
		a.library.playGen.Add(1)
	}
	if err := a.startGeniusMediaWithOpts(opts); err != nil {
		return res, err
	}
	if a.library != nil {
		item := MediaItem{
			ID:          "yt:" + vid,
			Kind:        "youtube",
			Title:       title,
			Artist:      strings.TrimSpace(res.Channel),
			VideoID:     vid,
			DurationSec: res.DurationSec,
			AddedAt:     time.Now().Unix(),
		}
		a.library.SetSingleActive(item, "youtube")
		a.library.RecordHistory(item, "youtube", "")
	}
	return res, nil
}

func (a *ClovaApp) playRadioStandalone(station string) (string, string, error) {
	name, streamURL, ok := matchStandaloneRadio(station)
	if !ok {
		return "", "", fmt.Errorf("stasiun radio '%s' tidak dikenal (tersedia: iRadio, Prambors, Gen FM, Hard Rock FM, Elshinta, Suara Surabaya, Delta FM, FeMale Radio, Jak FM, Kis FM, Mustang FM, Most Radio, Hot FM, Bahana FM, Trax FM, Sonora, RRI, Bens Radio)", station)
	}
	opts := MediaPlayOpts{
		URL:    streamURL,
		Title:  name,
		Kind:   "radio",
		Engine: "auto",
	}
	if a.library != nil {
		a.library.playGen.Add(1)
	}
	if err := a.startGeniusMediaWithOpts(opts); err != nil {
		return name, streamURL, err
	}
	if a.library != nil {
		item, found := findCatalogRadioItem(station)
		if !found {
			item = MediaItem{
				ID:         "radio:" + slugifyID(name),
				Kind:       "radio",
				Title:      name,
				StationID:  slugifyID(name),
				StationURL: streamURL,
			}
		}
		a.library.SetSingleActive(item, "radio")
		a.library.RecordHistory(item, "radio", "")
	}
	return name, streamURL, nil
}

func (a *ClovaApp) executeIndonesianVoiceIntent(ctx context.Context, rawText string) map[string]any {
	intent := parseIndonesianVoiceIntent(rawText)
	if intent.Kind == IntentNone {
		return map[string]any{"ok": false, "handled": false, "intent": "none", "text": rawText}
	}
	fmt.Printf("[VOICE-INTENT] matched=%s query=%q val=%d raw=%q\n", intent.Kind, intent.Query, intent.Value, rawText)
	switch intent.Kind {
	case IntentPlayYouTube:
		res, err := a.playYouTubeStandalone(ctx, intent.Query, false)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "query": intent.Query, "error": err.Error()}
		}
		return map[string]any{
			"ok":           true,
			"handled":      true,
			"intent":       string(intent.Kind),
			"query":        intent.Query,
			"video_id":     res.VideoID,
			"title":        res.Title,
			"channel":      res.Channel,
			"duration_sec": res.DurationSec,
			"expire_ts":    res.ExpireTS,
			"search_ms":    res.SearchMs,
			"extract_ms":   res.ExtractMs,
			"state":        "playing",
			"message":      fmt.Sprintf("Memutar lagu %s dari YouTube.", res.Title),
		}
	case IntentPlayRadio:
		name, u, err := a.playRadioStandalone(intent.Query)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "station": intent.Query, "error": err.Error()}
		}
		return map[string]any{
			"ok":      true,
			"handled": true,
			"intent":  string(intent.Kind),
			"title":   name,
			"url":     u,
			"state":   "playing",
			"message": fmt.Sprintf("Memutar radio %s.", name),
		}
	case IntentPause:
		ok := a.pauseGeniusMedia()
		return map[string]any{"ok": ok, "handled": true, "intent": string(intent.Kind), "state": "paused"}
	case IntentResume:
		ok := a.resumeGeniusMedia()
		return map[string]any{"ok": ok, "handled": true, "intent": string(intent.Kind), "state": "playing"}
	case IntentStop:
		a.stopGeniusMedia(true)
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "state": "stopped"}
	case IntentSetVolume:
		nv := a.setMasterVolume(intent.Value)
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "volume": nv}
	case IntentAdjustVolume:
		nv := a.adjustMasterVolume(intent.Value)
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "volume": nv}
	case IntentSetEQPreset:
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "EQ tidak tersedia"}
		}
		cfg, err := a.player.mixer.eq.SetPreset(intent.Query)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "eq": cfg, "message": fmt.Sprintf("Equalizer diatur ke preset %s.", cfg.Preset)}
	case IntentAdjustEQ:
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "EQ tidak tersedia"}
		}
		cfg, err := a.player.mixer.eq.AdjustBand(intent.Band, float64(intent.Value))
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "eq": cfg, "message": fmt.Sprintf("Equalizer %s disesuaikan.", intent.Band)}
	case IntentToggleEQ:
		if a.player == nil || a.player.mixer == nil || a.player.mixer.eq == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "EQ tidak tersedia"}
		}
		en := intent.Value != 0
		cfg := a.player.mixer.eq.Update(nil, nil, nil, &en, "")
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "eq": cfg}
	case IntentNext:
		item, snap, err := a.queuePlayNext(ctx)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error(), "queue": snap}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "item": item, "queue": snap, "message": fmt.Sprintf("Memutar berikutnya: %s.", item.Title)}
	case IntentPrevious:
		item, snap, err := a.queuePlayPrev(ctx)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error(), "queue": snap}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "item": item, "queue": snap, "message": fmt.Sprintf("Memutar sebelumnya: %s.", item.Title)}
	case IntentShuffle:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		en := intent.Value != 0
		snap := a.library.SetMode(&en, nil)
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "queue": snap, "message": fmt.Sprintf("Mode acak (shuffle) %v.", en)}
	case IntentRepeat:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		rm, ok := parseRepeatMode(intent.Query)
		if !ok {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "mode repeat tidak valid"}
		}
		snap := a.library.SetMode(nil, &rm)
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "queue": snap, "message": fmt.Sprintf("Mode ulang (repeat) diatur ke %s.", rm)}
	case IntentFavoriteAdd:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		cur, ok := a.currentMediaItemSnapshot()
		if !ok {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "tidak ada lagu atau radio yang sedang diputar"}
		}
		saved, added, err := a.library.AddFavorite(cur)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "added": added, "item": saved, "message": fmt.Sprintf("%s disimpan ke favorit.", saved.Title)}
	case IntentFavoriteRemove:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		cur, ok := a.currentMediaItemSnapshot()
		if !ok {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "tidak ada lagu atau radio yang sedang diputar"}
		}
		removed, found := a.library.RemoveFavorite(cur.ID)
		return map[string]any{"ok": found, "handled": true, "intent": string(intent.Kind), "removed": found, "item": removed}
	case IntentFavoritePlay:
		item, snap, err := a.playFavoritesQueue(ctx, intent.Query, nil)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "item": item, "queue": snap, "message": fmt.Sprintf("Memutar daftar favorit: %s.", item.Title)}
	case IntentPlaylistCreate:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		pl, created, err := a.library.CreatePlaylist(intent.Playlist)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "created": created, "playlist": pl, "message": fmt.Sprintf("Playlist %s siap.", pl.Name)}
	case IntentPlaylistAdd:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		var item MediaItem
		if intent.Query != "" {
			resolved, _, err := a.resolveYouTubeMetadata(ctx, intent.Query, false)
			if err != nil {
				return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
			}
			item = resolved
		} else {
			cur, ok := a.currentMediaItemSnapshot()
			if !ok {
				return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "tidak ada lagu yang sedang diputar untuk ditambahkan"}
			}
			item = cur
		}
		pl, saved, err := a.library.AddItemToPlaylist(intent.Playlist, item, true)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "playlist": pl, "item": saved, "message": fmt.Sprintf("%s ditambahkan ke playlist %s.", saved.Title, pl.Name)}
	case IntentPlaylistPlay:
		pl, item, snap, err := a.playPlaylistByName(ctx, intent.Playlist, 0, nil)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "playlist": pl.Name, "item": item, "queue": snap, "message": fmt.Sprintf("Memutar playlist %s: %s.", pl.Name, item.Title)}
	case IntentQueueAdd:
		if a.library == nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": "library tidak tersedia"}
		}
		resolved, _, err := a.resolveYouTubeMetadata(ctx, intent.Query, false)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		snap, err := a.library.Enqueue(resolved, false)
		if err != nil {
			return map[string]any{"ok": false, "handled": true, "intent": string(intent.Kind), "error": err.Error()}
		}
		return map[string]any{"ok": true, "handled": true, "intent": string(intent.Kind), "item": resolved, "queue": snap, "message": fmt.Sprintf("%s ditambahkan ke antrean.", resolved.Title)}
	default:
		return map[string]any{"ok": false, "handled": false, "intent": "none"}
	}
}

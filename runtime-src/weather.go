package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultLocationNANDPath = "/etc/xiaozhi/location.json"
	defaultLocationRAMPath  = "/tmp/clova-mini-media-lab/location.json"
	weatherCacheTTL         = 15 * time.Minute
	weatherStaleMaxAge      = 6 * time.Hour
	weatherDefaultTimeoutMs = 8000
	weatherMaxOutputBytes   = 64 * 1024
)

// WeatherLocation stores the user's configured default city/coordinates
// (shared by Weather Intelligence and local Prayer Time calculation).
type WeatherLocation struct {
	Name      string  `json:"name"`
	Admin1    string  `json:"admin1,omitempty"`
	Country   string  `json:"country,omitempty"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Timezone  string  `json:"timezone"`
}

func defaultIndonesianLocation() WeatherLocation {
	return WeatherLocation{
		Name:      "Jakarta",
		Admin1:    "DKI Jakarta",
		Country:   "Indonesia",
		Latitude:  -6.2088,
		Longitude: 106.8456,
		Timezone:  "Asia/Jakarta",
	}
}

func resolveLocationConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_LOCATION_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultLocationRAMPath
	}
	return defaultLocationNANDPath
}

type weatherCacheItem struct {
	fetchedAt time.Time
	payload   map[string]any
}

type weatherRunnerFn func(ctx context.Context, bin string, args []string) (stdout, stderr []byte, err error)

// WeatherService wraps clova-web-rust weather/geocode subcommands with
// TTL caching, stale fallback on network failure, timeout guards, and
// persistent default location.
type WeatherService struct {
	mu          sync.RWMutex
	binPath     string
	caFile      string
	timeoutMs   int
	location    WeatherLocation
	writer      *DebouncedAtomicWriter
	cache       map[string]weatherCacheItem
	runner      weatherRunnerFn
	nowFn       func() time.Time
	onLocChange func(WeatherLocation)
}

func NewWeatherService(cfg *ClovaConfig) *WeatherService {
	binPath := "/usr/local/bin/clova-web-rust"
	caFile := "/etc/ssl/certs/ca-certificates.crt"
	timeoutMs := weatherDefaultTimeoutMs
	if cfg != nil {
		if strings.TrimSpace(cfg.WebIntelBin) != "" {
			binPath = strings.TrimSpace(cfg.WebIntelBin)
		}
		if strings.TrimSpace(cfg.WebIntelCAFile) != "" {
			caFile = strings.TrimSpace(cfg.WebIntelCAFile)
		}
		if cfg.WebIntelTimeoutMs > 0 {
			timeoutMs = cfg.WebIntelTimeoutMs
		}
	}
	if v := strings.TrimSpace(os.Getenv("CLOVA_WEB_INTEL_BIN")); v != "" {
		binPath = v
	}
	if v := strings.TrimSpace(os.Getenv("CLOVA_WEB_INTEL_CA_FILE")); v != "" {
		caFile = v
	}
	locPath := resolveLocationConfigPath()
	ws := &WeatherService{
		binPath:   binPath,
		caFile:    caFile,
		timeoutMs: timeoutMs,
		location:  defaultIndonesianLocation(),
		writer:    NewDebouncedAtomicWriter(locPath, 0o644, 0),
		cache:     make(map[string]weatherCacheItem),
		runner:    execWeatherRunner,
		nowFn:     time.Now,
	}
	ws.loadLocation(locPath)
	return ws
}

func (w *WeatherService) loadLocation(path string) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var loc WeatherLocation
	if json.Unmarshal(raw, &loc) == nil && strings.TrimSpace(loc.Name) != "" {
		if loc.Timezone == "" {
			loc.Timezone = "Asia/Jakarta"
		}
		w.location = loc
	}
}

func (w *WeatherService) SetOnLocationChange(fn func(WeatherLocation)) {
	w.mu.Lock()
	w.onLocChange = fn
	w.mu.Unlock()
}

func (w *WeatherService) GetLocation() WeatherLocation {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.location
}

func (w *WeatherService) SetLocation(ctx context.Context, loc WeatherLocation) (WeatherLocation, error) {
	loc.Name = strings.TrimSpace(loc.Name)
	loc.Admin1 = strings.TrimSpace(loc.Admin1)
	loc.Country = strings.TrimSpace(loc.Country)
	loc.Timezone = strings.TrimSpace(loc.Timezone)

	if loc.Latitude == 0 && loc.Longitude == 0 {
		if loc.Name == "" {
			return WeatherLocation{}, errors.New("nama lokasi atau koordinat lat/lon diperlukan")
		}
		geoRes, err := w.Geocode(ctx, loc.Name, 3)
		if err != nil {
			return WeatherLocation{}, err
		}
		results, _ := geoRes["results"].([]any)
		if len(results) == 0 {
			return WeatherLocation{}, fmt.Errorf("lokasi '%s' tidak ditemukan", loc.Name)
		}
		first, _ := results[0].(map[string]any)
		if first == nil {
			return WeatherLocation{}, fmt.Errorf("hasil geocoding tidak valid untuk '%s'", loc.Name)
		}
		loc.Name, _ = first["name"].(string)
		loc.Admin1, _ = first["admin1"].(string)
		loc.Country, _ = first["country"].(string)
		loc.Latitude, _ = first["latitude"].(float64)
		loc.Longitude, _ = first["longitude"].(float64)
		if tz, _ := first["timezone"].(string); tz != "" {
			loc.Timezone = tz
		}
	}
	if loc.Latitude < -90 || loc.Latitude > 90 || loc.Longitude < -180 || loc.Longitude > 180 {
		return WeatherLocation{}, errors.New("koordinat latitude/longitude di luar rentang valid")
	}
	if loc.Name == "" {
		loc.Name = fmt.Sprintf("%.4f, %.4f", loc.Latitude, loc.Longitude)
	}
	if loc.Timezone == "" {
		loc.Timezone = inferIndonesiaTimezone(loc.Longitude)
	}

	raw, err := json.MarshalIndent(loc, "", "  ")
	if err != nil {
		return WeatherLocation{}, err
	}
	if w.writer != nil {
		if err := w.writer.WriteImmediate(raw); err != nil {
			return WeatherLocation{}, err
		}
	}
	w.mu.Lock()
	w.location = loc
	cb := w.onLocChange
	w.mu.Unlock()
	if cb != nil {
		cb(loc)
	}
	return loc, nil
}

func inferIndonesiaTimezone(lon float64) string {
	switch {
	case lon >= 127.0:
		return "Asia/Jayapura"
	case lon >= 115.0:
		return "Asia/Makassar"
	default:
		return "Asia/Jakarta"
	}
}

func (w *WeatherService) Geocode(ctx context.Context, query string, count int) (map[string]any, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("query lokasi kosong")
	}
	if count <= 0 || count > 10 {
		count = 5
	}
	args := []string{
		"geocode",
		"--ca-file", w.caFile,
		"--timeout-ms", strconv.Itoa(w.timeoutMs),
		"--count", strconv.Itoa(count),
		"--query", q,
	}
	return w.runJSON(ctx, args)
}

func (w *WeatherService) GetWeather(ctx context.Context, location, scope string, days int) (map[string]any, error) {
	if days <= 0 || days > 7 {
		days = 5
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		scope = "all"
	}
	locQuery := strings.TrimSpace(location)
	defLoc := w.GetLocation()

	var cacheKey string
	var args []string
	if locQuery == "" {
		cacheKey = fmt.Sprintf("coord|%.3f|%.3f|%d", defLoc.Latitude, defLoc.Longitude, days)
		args = []string{
			"weather",
			"--ca-file", w.caFile,
			"--timeout-ms", strconv.Itoa(w.timeoutMs),
			"--location", defLoc.Name,
			"--lat", strconv.FormatFloat(defLoc.Latitude, 'f', 5, 64),
			"--lon", strconv.FormatFloat(defLoc.Longitude, 'f', 5, 64),
			"--tz", defLoc.Timezone,
			"--days", strconv.Itoa(days),
		}
	} else {
		cacheKey = fmt.Sprintf("loc|%s|%d", strings.ToLower(locQuery), days)
		args = []string{
			"weather",
			"--ca-file", w.caFile,
			"--timeout-ms", strconv.Itoa(w.timeoutMs),
			"--location", locQuery,
			"--days", strconv.Itoa(days),
		}
	}

	now := w.nowFn()
	w.mu.RLock()
	cached, hasCache := w.cache[cacheKey]
	w.mu.RUnlock()

	if hasCache && now.Sub(cached.fetchedAt) < weatherCacheTTL {
		out := copyWeatherMap(cached.payload)
		out["cached"] = true
		out["stale"] = false
		out["scope"] = scope
		return out, nil
	}

	res, err := w.runJSON(ctx, args)
	if err != nil {
		if hasCache && now.Sub(cached.fetchedAt) <= weatherStaleMaxAge {
			out := copyWeatherMap(cached.payload)
			out["cached"] = true
			out["stale"] = true
			out["scope"] = scope
			out["warning"] = "Jaringan bermasalah; menampilkan data cuaca cache terakhir."
			return out, nil
		}
		return nil, err
	}

	w.mu.Lock()
	if len(w.cache) >= 24 {
		for k, v := range w.cache {
			if now.Sub(v.fetchedAt) >= weatherCacheTTL {
				delete(w.cache, k)
			}
		}
	}
	w.cache[cacheKey] = weatherCacheItem{
		fetchedAt: now,
		payload:   copyWeatherMap(res),
	}
	w.mu.Unlock()

	res["cached"] = false
	res["stale"] = false
	res["scope"] = scope
	return res, nil
}

func (w *WeatherService) runJSON(ctx context.Context, args []string) (map[string]any, error) {
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(w.timeoutMs+1500)*time.Millisecond)
	defer cancel()
	stdout, stderr, err := w.runner(runCtx, w.binPath, args)
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("permintaan cuaca timeout")
		}
		var errObj map[string]any
		if json.Unmarshal(bytes.TrimSpace(stderr), &errObj) == nil {
			if msg, ok := errObj["error"].(string); ok && msg != "" {
				return nil, errors.New(msg)
			}
		}
		return nil, fmt.Errorf("layanan cuaca gagal: %w", err)
	}
	var parsed map[string]any
	if uerr := json.Unmarshal(bytes.TrimSpace(stdout), &parsed); uerr != nil {
		return nil, fmt.Errorf("respons cuaca tidak valid: %w", uerr)
	}
	return parsed, nil
}

func execWeatherRunner(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &cappedWriter{buf: &outBuf, limit: weatherMaxOutputBytes}
	cmd.Stderr = &cappedWriter{buf: &errBuf, limit: weatherMaxOutputBytes}
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

type cappedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	rem := c.limit - c.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			c.buf.Write(p[:rem])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func copyWeatherMap(src map[string]any) map[string]any {
	b, err := json.Marshal(src)
	if err != nil {
		out := make(map[string]any, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	var dst map[string]any
	if json.Unmarshal(b, &dst) != nil {
		out := make(map[string]any, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	return dst
}

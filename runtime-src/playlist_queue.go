package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultLabLibraryPath = "/tmp/clova-mini-media-lab/library.json"
	maxHistoryEntries     = 50
	maxQueueItems         = 200
	maxPlaylists          = 50
	maxPlaylistItems      = 200
	maxFavorites          = 200
)

type RepeatMode string

const (
	RepeatOff RepeatMode = "off"
	RepeatOne RepeatMode = "one"
	RepeatAll RepeatMode = "all"
)

func parseRepeatMode(s string) (RepeatMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off", "none", "mati", "tidak":
		return RepeatOff, true
	case "one", "1", "single", "satu", "lagu":
		return RepeatOne, true
	case "all", "semua", "playlist", "antrean":
		return RepeatAll, true
	default:
		return "", false
	}
}

// MediaItem stores lightweight permanent metadata only (NEVER audio files, NEVER temporary YouTube stream URLs).
type MediaItem struct {
	ID          string `json:"id"`                    // stable key: "yt:<video_id>" or "radio:<station_id>"
	Kind        string `json:"kind"`                  // "youtube" or "radio"
	Title       string `json:"title"`                 // song title or station name
	Artist      string `json:"artist,omitempty"`      // channel/artist or city/genre
	VideoID     string `json:"video_id,omitempty"`    // permanent YouTube video ID (resolved on-demand!)
	StationID   string `json:"station_id,omitempty"`  // catalog ID for radio stations
	StationURL  string `json:"station_url,omitempty"` // permanent radio stream URL ONLY (always empty for YouTube!)
	DurationSec int64  `json:"duration_sec,omitempty"`
	AddedAt     int64  `json:"added_at,omitempty"`
}

func (m MediaItem) sanitizeForStorage() MediaItem {
	out := m
	out.Title = strings.TrimSpace(out.Title)
	out.Artist = strings.TrimSpace(out.Artist)
	out.VideoID = strings.TrimSpace(out.VideoID)
	out.StationID = strings.TrimSpace(out.StationID)
	if out.Kind == "music" || out.Kind == "" && out.VideoID != "" {
		out.Kind = "youtube"
	}
	if out.Kind == "youtube" {
		// HARD INVARIANT: never persist temporary googlevideo.com stream URLs!
		out.StationURL = ""
		out.StationID = ""
		if out.ID == "" && out.VideoID != "" {
			out.ID = "yt:" + out.VideoID
		}
	} else if out.Kind == "radio" {
		out.VideoID = ""
		if out.ID == "" {
			if out.StationID != "" {
				out.ID = "radio:" + out.StationID
			} else if out.StationURL != "" {
				out.ID = "radio:" + slugifyID(out.Title)
			}
		}
	}
	if out.AddedAt == 0 {
		out.AddedAt = time.Now().Unix()
	}
	return out
}

type LocalPlaylist struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Items     []MediaItem `json:"items"`
	CreatedAt int64       `json:"created_at"`
	UpdatedAt int64       `json:"updated_at"`
}

type HistoryEntry struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Artist    string `json:"artist,omitempty"`
	VideoID   string `json:"video_id,omitempty"`
	StationID string `json:"station_id,omitempty"`
	ICYTitle  string `json:"icy_title,omitempty"`
	Source    string `json:"source,omitempty"`
	PlayedAt  int64  `json:"played_at"`
}

type persistedQueue struct {
	Items   []MediaItem `json:"items"`
	Order   []int       `json:"order"`
	Pos     int         `json:"pos"`
	Source  string      `json:"source,omitempty"`
	Shuffle bool        `json:"shuffle,omitempty"`
	Repeat  RepeatMode  `json:"repeat,omitempty"`
}

type persistedLibrary struct {
	Version   int             `json:"version"`
	UpdatedAt int64           `json:"updated_at"`
	Playlists []LocalPlaylist `json:"playlists"`
	Favorites []MediaItem     `json:"favorites"`
	History   []HistoryEntry  `json:"history"`
	Queue     *persistedQueue `json:"queue,omitempty"`
}

type QueueSnapshot struct {
	Active       bool        `json:"active"`
	Source       string      `json:"source"`
	Position     int         `json:"position"`      // 1-based position for UI/voice (0 when empty)
	Index        int         `json:"index"`         // 0-based active index in playback order (-1 when empty)
	Total        int         `json:"total"`         // total items in queue
	Shuffle      bool        `json:"shuffle"`
	Repeat       RepeatMode  `json:"repeat"`
	HasNext      bool        `json:"has_next"`
	HasPrev      bool        `json:"has_prev"`
	Current      *MediaItem  `json:"current,omitempty"`
	UpNext       *MediaItem  `json:"up_next,omitempty"`
	Items        []MediaItem `json:"items"`
}

// MediaLibrary manages local YouTube playlists, song/radio favorites, playback queue, and history.
// Stores metadata JSON only (never audio files, never temporary YouTube URLs).
type MediaLibrary struct {
	mu          sync.Mutex
	persistPath string
	writer      *DebouncedAtomicWriter
	rng         *rand.Rand

	playlists []LocalPlaylist
	favorites []MediaItem
	history   []HistoryEntry

	// Active playback queue
	qItems  []MediaItem
	qOrder  []int // indices into qItems
	qPos    int   // index into qOrder (-1 when empty)
	qSource string
	shuffle bool
	repeat  RepeatMode

	playGen      atomic.Uint64
	autoAdvMutex sync.Mutex
}

func resolveLibraryPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_LIBRARY_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultLabLibraryPath
	}
	return "/etc/xiaozhi/library.json"
}

func NewMediaLibrary(persistPath string) *MediaLibrary {
	var w *DebouncedAtomicWriter
	if persistPath != "" {
		w = NewDebouncedAtomicWriter(persistPath, 0o600, nandPersistDebounce)
	}
	lib := &MediaLibrary{
		persistPath: persistPath,
		writer:      w,
		rng:         rand.New(rand.NewSource(time.Now().UnixNano())),
		qPos:        -1,
		repeat:      RepeatOff,
	}
	lib.loadFromDiskLocked()
	return lib
}

func (l *MediaLibrary) Flush() error {
	if l == nil || l.writer == nil {
		return nil
	}
	return l.writer.Flush()
}

func slugifyID(name string) string {
	n := normalizeIndonesianText(name)
	n = strings.ReplaceAll(n, " ", "_")
	n = strings.ReplaceAll(n, "/", "_")
	n = strings.ReplaceAll(n, ":", "_")
	n = strings.Trim(n, "_-.")
	if n == "" {
		n = fmt.Sprintf("pl_%d", time.Now().UnixNano()%100000)
	}
	return n
}

func (l *MediaLibrary) loadFromDiskLocked() {
	if l.persistPath == "" {
		return
	}
	raw, err := os.ReadFile(l.persistPath)
	if err != nil || len(raw) == 0 {
		return
	}
	var st persistedLibrary
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	l.playlists = make([]LocalPlaylist, 0, len(st.Playlists))
	for _, pl := range st.Playlists {
		items := make([]MediaItem, 0, len(pl.Items))
		for _, it := range pl.Items {
			items = append(items, it.sanitizeForStorage())
		}
		pl.Items = items
		l.playlists = append(l.playlists, pl)
	}
	l.favorites = make([]MediaItem, 0, len(st.Favorites))
	for _, fav := range st.Favorites {
		l.favorites = append(l.favorites, fav.sanitizeForStorage())
	}
	l.history = st.History
	l.normalizeHistoryLocked()
	if st.Queue != nil && len(st.Queue.Items) > 0 {
		items := make([]MediaItem, 0, len(st.Queue.Items))
		for _, it := range st.Queue.Items {
			c := it.sanitizeForStorage()
			if c.Title != "" && (c.VideoID != "" || c.StationURL != "") {
				items = append(items, c)
			}
			if len(items) >= maxQueueItems {
				break
			}
		}
		if len(items) > 0 {
			l.qItems = items
			l.qSource = st.Queue.Source
			l.shuffle = st.Queue.Shuffle
			if st.Queue.Repeat == RepeatOne || st.Queue.Repeat == RepeatAll || st.Queue.Repeat == RepeatOff {
				l.repeat = st.Queue.Repeat
			}
			validOrder := make([]int, 0, len(items))
			seen := make(map[int]bool, len(items))
			for _, idx := range st.Queue.Order {
				if idx >= 0 && idx < len(items) && !seen[idx] {
					seen[idx] = true
					validOrder = append(validOrder, idx)
				}
			}
			for i := 0; i < len(items); i++ {
				if !seen[i] {
					validOrder = append(validOrder, i)
				}
			}
			l.qOrder = validOrder
			if st.Queue.Pos >= 0 && st.Queue.Pos < len(l.qOrder) {
				l.qPos = st.Queue.Pos
			} else {
				l.qPos = 0
			}
		}
	}
}

func (l *MediaLibrary) saveToDiskLocked() {
	if l.persistPath == "" || l.writer == nil {
		return
	}
	if labRAMOnly && !strings.HasPrefix(l.persistPath, "/tmp/") {
		return
	}
	var qPersist *persistedQueue
	if len(l.qItems) > 0 && len(l.qOrder) > 0 {
		itemsCopy := make([]MediaItem, len(l.qItems))
		for i, it := range l.qItems {
			itemsCopy[i] = it.sanitizeForStorage()
		}
		qPersist = &persistedQueue{
			Items:   itemsCopy,
			Order:   append([]int(nil), l.qOrder...),
			Pos:     l.qPos,
			Source:  l.qSource,
			Shuffle: l.shuffle,
			Repeat:  l.repeat,
		}
	}
	payload := persistedLibrary{
		Version:   1,
		Playlists: l.playlists,
		Favorites: l.favorites,
		History:   l.history,
		Queue:     qPersist,
	}
	if payload.Playlists == nil {
		payload.Playlists = []LocalPlaylist{}
	}
	if payload.Favorites == nil {
		payload.Favorites = []MediaItem{}
	}
	if payload.History == nil {
		payload.History = []HistoryEntry{}
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	l.writer.Schedule(raw)
}

func (l *MediaLibrary) StoragePath() string {
	return l.persistPath
}

func (l *MediaLibrary) StorageBytes() int64 {
	if l.persistPath == "" {
		return 0
	}
	if st, err := os.Stat(l.persistPath); err == nil {
		return st.Size()
	}
	return 0
}

// ---------- Favorites ----------

func (l *MediaLibrary) IsFavorite(id string) bool {
	if id == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.favorites {
		if f.ID == id {
			return true
		}
	}
	return false
}

func (l *MediaLibrary) ListFavorites(kindFilter string) []MediaItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	if kf == "music" || kf == "song" || kf == "lagu" {
		kf = "youtube"
	}
	out := make([]MediaItem, 0, len(l.favorites))
	for _, f := range l.favorites {
		if kf == "" || kf == "all" || f.Kind == kf {
			out = append(out, f)
		}
	}
	return out
}

func (l *MediaLibrary) AddFavorite(item MediaItem) (MediaItem, bool, error) {
	clean := item.sanitizeForStorage()
	if clean.ID == "" || clean.Title == "" {
		return clean, false, fmt.Errorf("item favorit tidak valid (id/judul kosong)")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, f := range l.favorites {
		if f.ID == clean.ID {
			l.favorites[i].Title = clean.Title
			if clean.Artist != "" {
				l.favorites[i].Artist = clean.Artist
			}
			l.saveToDiskLocked()
			return l.favorites[i], false, nil
		}
	}
	if len(l.favorites) >= maxFavorites {
		return clean, false, fmt.Errorf("batas maksimum favorit (%d) tercapai", maxFavorites)
	}
	l.favorites = append(l.favorites, clean)
	l.saveToDiskLocked()
	return clean, true, nil
}

func (l *MediaLibrary) RemoveFavorite(idOrQuery string) (MediaItem, bool) {
	q := strings.ToLower(strings.TrimSpace(idOrQuery))
	if q == "" {
		return MediaItem{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, f := range l.favorites {
		if strings.ToLower(f.ID) == q || strings.ToLower(f.VideoID) == q || strings.ToLower(f.StationID) == q || strings.ToLower(f.Title) == q {
			removed := f
			l.favorites = append(l.favorites[:i], l.favorites[i+1:]...)
			l.saveToDiskLocked()
			return removed, true
		}
	}
	return MediaItem{}, false
}

// ---------- Local YouTube Playlists ----------

func (l *MediaLibrary) findPlaylistIndexLocked(idOrName string) int {
	key := strings.ToLower(strings.TrimSpace(idOrName))
	slug := slugifyID(idOrName)
	for i, pl := range l.playlists {
		if strings.ToLower(pl.ID) == key || strings.ToLower(pl.Name) == key || pl.ID == slug {
			return i
		}
	}
	return -1
}

func (l *MediaLibrary) ListPlaylists() []LocalPlaylist {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LocalPlaylist, len(l.playlists))
	for i, pl := range l.playlists {
		cp := pl
		cp.Items = append([]MediaItem(nil), pl.Items...)
		out[i] = cp
	}
	return out
}

func (l *MediaLibrary) GetPlaylist(idOrName string) (LocalPlaylist, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	idx := l.findPlaylistIndexLocked(idOrName)
	if idx < 0 {
		return LocalPlaylist{}, false
	}
	cp := l.playlists[idx]
	cp.Items = append([]MediaItem(nil), cp.Items...)
	return cp, true
}

func (l *MediaLibrary) CreatePlaylist(name string) (LocalPlaylist, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return LocalPlaylist{}, false, fmt.Errorf("nama playlist tidak boleh kosong")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if idx := l.findPlaylistIndexLocked(name); idx >= 0 {
		cp := l.playlists[idx]
		cp.Items = append([]MediaItem(nil), cp.Items...)
		return cp, false, nil
	}
	if len(l.playlists) >= maxPlaylists {
		return LocalPlaylist{}, false, fmt.Errorf("batas maksimum playlist (%d) tercapai", maxPlaylists)
	}
	now := time.Now().Unix()
	pl := LocalPlaylist{
		ID:        slugifyID(name),
		Name:      name,
		Items:     []MediaItem{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	l.playlists = append(l.playlists, pl)
	l.saveToDiskLocked()
	return pl, true, nil
}

func (l *MediaLibrary) DeletePlaylist(idOrName string) (LocalPlaylist, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	idx := l.findPlaylistIndexLocked(idOrName)
	if idx < 0 {
		return LocalPlaylist{}, false
	}
	removed := l.playlists[idx]
	l.playlists = append(l.playlists[:idx], l.playlists[idx+1:]...)
	l.saveToDiskLocked()
	return removed, true
}

func (l *MediaLibrary) AddItemToPlaylist(idOrName string, item MediaItem, autoCreate bool) (LocalPlaylist, MediaItem, error) {
	clean := item.sanitizeForStorage()
	if clean.ID == "" || clean.Title == "" {
		return LocalPlaylist{}, clean, fmt.Errorf("item playlist tidak valid")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	idx := l.findPlaylistIndexLocked(idOrName)
	if idx < 0 {
		if !autoCreate || strings.TrimSpace(idOrName) == "" {
			return LocalPlaylist{}, clean, fmt.Errorf("playlist '%s' tidak ditemukan", idOrName)
		}
		if len(l.playlists) >= maxPlaylists {
			return LocalPlaylist{}, clean, fmt.Errorf("batas maksimum playlist (%d) tercapai", maxPlaylists)
		}
		now := time.Now().Unix()
		l.playlists = append(l.playlists, LocalPlaylist{
			ID:        slugifyID(idOrName),
			Name:      strings.TrimSpace(idOrName),
			Items:     []MediaItem{},
			CreatedAt: now,
			UpdatedAt: now,
		})
		idx = len(l.playlists) - 1
	}
	pl := &l.playlists[idx]
	for _, existing := range pl.Items {
		if existing.ID == clean.ID {
			cp := *pl
			cp.Items = append([]MediaItem(nil), pl.Items...)
			return cp, existing, nil
		}
	}
	if len(pl.Items) >= maxPlaylistItems {
		return LocalPlaylist{}, clean, fmt.Errorf("batas maksimum item playlist (%d) tercapai", maxPlaylistItems)
	}
	pl.Items = append(pl.Items, clean)
	pl.UpdatedAt = time.Now().Unix()
	l.saveToDiskLocked()
	cp := *pl
	cp.Items = append([]MediaItem(nil), pl.Items...)
	return cp, clean, nil
}

func (l *MediaLibrary) RemoveItemFromPlaylist(idOrName string, index int, itemID string) (LocalPlaylist, MediaItem, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	idx := l.findPlaylistIndexLocked(idOrName)
	if idx < 0 {
		return LocalPlaylist{}, MediaItem{}, fmt.Errorf("playlist '%s' tidak ditemukan", idOrName)
	}
	pl := &l.playlists[idx]
	rmIdx := -1
	if itemID != "" {
		key := strings.ToLower(strings.TrimSpace(itemID))
		for i, it := range pl.Items {
			if strings.ToLower(it.ID) == key || strings.ToLower(it.VideoID) == key {
				rmIdx = i
				break
			}
		}
	} else if index >= 0 && index < len(pl.Items) {
		rmIdx = index
	}
	if rmIdx < 0 {
		return LocalPlaylist{}, MediaItem{}, fmt.Errorf("item tidak ditemukan di playlist '%s'", pl.Name)
	}
	removed := pl.Items[rmIdx]
	pl.Items = append(pl.Items[:rmIdx], pl.Items[rmIdx+1:]...)
	pl.UpdatedAt = time.Now().Unix()
	l.saveToDiskLocked()
	cp := *pl
	cp.Items = append([]MediaItem(nil), pl.Items...)
	return cp, removed, nil
}

// ---------- History ----------

func historyDedupeKey(h HistoryEntry) string {
	if k := strings.ToLower(strings.TrimSpace(h.ID)); k != "" {
		return k
	}
	if vid := strings.ToLower(strings.TrimSpace(h.VideoID)); vid != "" {
		return "yt:" + vid
	}
	if sid := strings.ToLower(strings.TrimSpace(h.StationID)); sid != "" {
		return "radio:" + sid
	}
	return strings.ToLower(strings.TrimSpace(h.Kind)) + "|" + strings.ToLower(strings.TrimSpace(h.Title))
}

// normalizeHistoryLocked sorts history newest-first and deduplicates by canonical item key.
// Never touches l.favorites.
func (l *MediaLibrary) normalizeHistoryLocked() {
	if len(l.history) == 0 {
		return
	}
	sort.SliceStable(l.history, func(i, j int) bool {
		return l.history[i].PlayedAt > l.history[j].PlayedAt
	})
	seen := make(map[string]bool, len(l.history))
	dedup := make([]HistoryEntry, 0, len(l.history))
	for _, h := range l.history {
		key := historyDedupeKey(h)
		if key == "|" || seen[key] {
			continue
		}
		seen[key] = true
		dedup = append(dedup, h)
		if len(dedup) >= maxHistoryEntries {
			break
		}
	}
	l.history = dedup
}

func (l *MediaLibrary) RecordHistory(item MediaItem, source, icyTitle string) {
	clean := item.sanitizeForStorage()
	if clean.Title == "" {
		return
	}
	entry := HistoryEntry{
		ID:        clean.ID,
		Kind:      clean.Kind,
		Title:     clean.Title,
		Artist:    clean.Artist,
		VideoID:   clean.VideoID,
		StationID: clean.StationID,
		ICYTitle:  strings.TrimSpace(icyTitle),
		Source:    source,
		PlayedAt:  time.Now().Unix(),
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.history) > 0 && entry.PlayedAt < l.history[0].PlayedAt {
		entry.PlayedAt = l.history[0].PlayedAt
	}
	key := historyDedupeKey(entry)
	filtered := make([]HistoryEntry, 0, len(l.history)+1)
	filtered = append(filtered, entry)
	for _, h := range l.history {
		if historyDedupeKey(h) == key {
			continue
		}
		filtered = append(filtered, h)
		if len(filtered) >= maxHistoryEntries {
			break
		}
	}
	l.history = filtered
	l.normalizeHistoryLocked()
	l.saveToDiskLocked()
}

func (l *MediaLibrary) ListHistory(limit int) []HistoryEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.normalizeHistoryLocked()
	if limit <= 0 || limit > len(l.history) {
		limit = len(l.history)
	}
	out := make([]HistoryEntry, limit)
	copy(out, l.history[:limit])
	return out
}

func (l *MediaLibrary) ClearHistory() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.history = []HistoryEntry{}
	l.saveToDiskLocked()
}

// ---------- Playback Queue (Next, Prev, Shuffle, Repeat One / All, Auto-Next) ----------

func (l *MediaLibrary) rebuildOrderLocked(keepCurrentItemIdx int) {
	n := len(l.qItems)
	if n == 0 {
		l.qOrder = nil
		l.qPos = -1
		return
	}
	if !l.shuffle {
		l.qOrder = make([]int, n)
		for i := 0; i < n; i++ {
			l.qOrder[i] = i
		}
		if keepCurrentItemIdx >= 0 && keepCurrentItemIdx < n {
			l.qPos = keepCurrentItemIdx
		} else if l.qPos < 0 || l.qPos >= n {
			l.qPos = 0
		}
		return
	}
	// Shuffle: keep currently playing item pinned at pos 0 (or start random if none)
	rest := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if i != keepCurrentItemIdx {
			rest = append(rest, i)
		}
	}
	l.rng.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	if keepCurrentItemIdx >= 0 && keepCurrentItemIdx < n {
		l.qOrder = append([]int{keepCurrentItemIdx}, rest...)
		l.qPos = 0
	} else {
		l.qOrder = rest
		l.qPos = 0
	}
}

func (l *MediaLibrary) SetQueue(items []MediaItem, startIdx int, source string, shuffleOverride *bool) (MediaItem, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	clean := make([]MediaItem, 0, len(items))
	for _, it := range items {
		c := it.sanitizeForStorage()
		if c.Title != "" && (c.VideoID != "" || c.StationURL != "") {
			clean = append(clean, c)
		}
		if len(clean) >= maxQueueItems {
			break
		}
	}
	l.qItems = clean
	l.qSource = source
	if shuffleOverride != nil {
		l.shuffle = *shuffleOverride
	}
	if len(clean) == 0 {
		l.qOrder = nil
		l.qPos = -1
		return MediaItem{}, false
	}
	if startIdx < 0 || startIdx >= len(clean) {
		startIdx = 0
	}
	if l.shuffle && shuffleOverride != nil && *shuffleOverride && startIdx == 0 {
		l.rebuildOrderLocked(-1)
	} else {
		l.rebuildOrderLocked(startIdx)
	}
	l.saveToDiskLocked()
	return l.qItems[l.qOrder[l.qPos]], true
}

// SetSingleActive updates queue to a single item when user plays an ad-hoc song or radio.
func (l *MediaLibrary) SetSingleActive(item MediaItem, source string) {
	c := item.sanitizeForStorage()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.qItems = []MediaItem{c}
	l.qOrder = []int{0}
	l.qPos = 0
	l.qSource = source
	l.saveToDiskLocked()
}

func (l *MediaLibrary) Enqueue(item MediaItem, playNext bool) (QueueSnapshot, error) {
	c := item.sanitizeForStorage()
	if c.Title == "" || (c.VideoID == "" && c.StationURL == "") {
		return l.QueueSnapshot(), fmt.Errorf("item antrean tidak valid")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.qItems) >= maxQueueItems {
		return l.queueSnapshotLocked(), fmt.Errorf("antrean penuh (maksimum %d item)", maxQueueItems)
	}
	newIdx := len(l.qItems)
	l.qItems = append(l.qItems, c)
	if len(l.qOrder) == 0 {
		l.qOrder = []int{newIdx}
		l.qPos = 0
		if l.qSource == "" {
			l.qSource = "queue"
		}
	} else if playNext && l.qPos >= 0 && l.qPos < len(l.qOrder) {
		insertAt := l.qPos + 1
		l.qOrder = append(l.qOrder, 0)
		copy(l.qOrder[insertAt+1:], l.qOrder[insertAt:])
		l.qOrder[insertAt] = newIdx
	} else {
		l.qOrder = append(l.qOrder, newIdx)
	}
	l.saveToDiskLocked()
	return l.queueSnapshotLocked(), nil
}

// ReorderQueue moves a queued item from fromOrderIdx to toOrderIdx without disturbing the active track.
func (l *MediaLibrary) ReorderQueue(fromOrderIdx, toOrderIdx int) (QueueSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(l.qOrder)
	if fromOrderIdx < 0 || fromOrderIdx >= n || toOrderIdx < 0 || toOrderIdx >= n {
		return l.queueSnapshotLocked(), fmt.Errorf("indeks reorder (%d -> %d) di luar batas (total %d)", fromOrderIdx, toOrderIdx, n)
	}
	if fromOrderIdx == toOrderIdx {
		return l.queueSnapshotLocked(), nil
	}
	activeItemIdx := -1
	if l.qPos >= 0 && l.qPos < n {
		activeItemIdx = l.qOrder[l.qPos]
	}
	moved := l.qOrder[fromOrderIdx]
	if fromOrderIdx < toOrderIdx {
		copy(l.qOrder[fromOrderIdx:toOrderIdx], l.qOrder[fromOrderIdx+1:toOrderIdx+1])
	} else {
		copy(l.qOrder[toOrderIdx+1:fromOrderIdx+1], l.qOrder[toOrderIdx:fromOrderIdx])
	}
	l.qOrder[toOrderIdx] = moved
	if activeItemIdx >= 0 {
		for i, idx := range l.qOrder {
			if idx == activeItemIdx {
				l.qPos = i
				break
			}
		}
	}
	l.saveToDiskLocked()
	return l.queueSnapshotLocked(), nil
}

func (l *MediaLibrary) RemoveFromQueue(orderIdx int) (MediaItem, QueueSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if orderIdx < 0 || orderIdx >= len(l.qOrder) {
		return MediaItem{}, l.queueSnapshotLocked(), fmt.Errorf("indeks antrean %d di luar batas", orderIdx)
	}
	itemIdx := l.qOrder[orderIdx]
	removed := l.qItems[itemIdx]
	// Remove from qOrder
	l.qOrder = append(l.qOrder[:orderIdx], l.qOrder[orderIdx+1:]...)
	// Remove from qItems and remap indices
	l.qItems = append(l.qItems[:itemIdx], l.qItems[itemIdx+1:]...)
	for i := range l.qOrder {
		if l.qOrder[i] > itemIdx {
			l.qOrder[i]--
		}
	}
	if len(l.qOrder) == 0 {
		l.qPos = -1
	} else if orderIdx < l.qPos {
		l.qPos--
	} else if l.qPos >= len(l.qOrder) {
		l.qPos = len(l.qOrder) - 1
	}
	l.saveToDiskLocked()
	return removed, l.queueSnapshotLocked(), nil
}

func (l *MediaLibrary) ClearQueue() QueueSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.qItems = nil
	l.qOrder = nil
	l.qPos = -1
	l.qSource = ""
	l.saveToDiskLocked()
	return l.queueSnapshotLocked()
}

func (l *MediaLibrary) SetMode(shuffle *bool, repeat *RepeatMode) QueueSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	if repeat != nil {
		l.repeat = *repeat
	}
	if shuffle != nil && *shuffle != l.shuffle {
		curItemIdx := -1
		if l.qPos >= 0 && l.qPos < len(l.qOrder) {
			curItemIdx = l.qOrder[l.qPos]
		}
		l.shuffle = *shuffle
		l.rebuildOrderLocked(curItemIdx)
	}
	l.saveToDiskLocked()
	return l.queueSnapshotLocked()
}

func (l *MediaLibrary) JumpTo(orderIdx int) (MediaItem, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if orderIdx < 0 || orderIdx >= len(l.qOrder) {
		return MediaItem{}, fmt.Errorf("indeks antrean %d tidak valid (total %d)", orderIdx, len(l.qOrder))
	}
	l.qPos = orderIdx
	l.saveToDiskLocked()
	return l.qItems[l.qOrder[l.qPos]], nil
}

// Next advances manually to the next item (skips current track even when repeat == one).
func (l *MediaLibrary) Next() (MediaItem, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.qOrder) == 0 {
		return MediaItem{}, false
	}
	if l.qPos+1 < len(l.qOrder) {
		l.qPos++
		return l.qItems[l.qOrder[l.qPos]], true
	}
	if l.repeat == RepeatAll {
		if l.shuffle && len(l.qItems) > 1 {
			l.rebuildOrderLocked(-1)
		} else {
			l.qPos = 0
		}
		return l.qItems[l.qOrder[l.qPos]], true
	}
	return MediaItem{}, false
}

// Previous moves back to the previous item (or wraps to last when repeat == all).
func (l *MediaLibrary) Previous() (MediaItem, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.qOrder) == 0 {
		return MediaItem{}, false
	}
	if l.qPos > 0 {
		l.qPos--
		return l.qItems[l.qOrder[l.qPos]], true
	}
	if l.repeat == RepeatAll {
		l.qPos = len(l.qOrder) - 1
		return l.qItems[l.qOrder[l.qPos]], true
	}
	// At index 0 with repeat != all: replay first item
	l.qPos = 0
	return l.qItems[l.qOrder[l.qPos]], true
}

// AdvanceAutoNext returns the next item to play after natural EOF (respecting repeat_one, repeat_all, shuffle).
func (l *MediaLibrary) AdvanceAutoNext() (MediaItem, string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.qOrder) == 0 || l.qPos < 0 || l.qPos >= len(l.qOrder) {
		return MediaItem{}, "empty", false
	}
	if l.repeat == RepeatOne {
		return l.qItems[l.qOrder[l.qPos]], "repeat_one", true
	}
	if l.qPos+1 < len(l.qOrder) {
		l.qPos++
		return l.qItems[l.qOrder[l.qPos]], "auto_next", true
	}
	if l.repeat == RepeatAll {
		if l.shuffle && len(l.qItems) > 1 {
			l.rebuildOrderLocked(-1)
		} else {
			l.qPos = 0
		}
		return l.qItems[l.qOrder[l.qPos]], "repeat_all", true
	}
	return MediaItem{}, "queue_end", false
}

func (l *MediaLibrary) CurrentItem() (MediaItem, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.qPos < 0 || l.qPos >= len(l.qOrder) {
		return MediaItem{}, false
	}
	return l.qItems[l.qOrder[l.qPos]], true
}

func (l *MediaLibrary) QueueSnapshot() QueueSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.queueSnapshotLocked()
}

func (l *MediaLibrary) queueSnapshotLocked() QueueSnapshot {
	n := len(l.qOrder)
	ordered := make([]MediaItem, 0, n)
	for _, idx := range l.qOrder {
		if idx >= 0 && idx < len(l.qItems) {
			ordered = append(ordered, l.qItems[idx])
		}
	}
	snap := QueueSnapshot{
		Active:  n > 0 && l.qPos >= 0 && l.qPos < n,
		Source:  l.qSource,
		Index:   l.qPos,
		Total:   n,
		Shuffle: l.shuffle,
		Repeat:  l.repeat,
		Items:   ordered,
	}
	if snap.Active {
		snap.Position = l.qPos + 1
		cur := ordered[l.qPos]
		snap.Current = &cur
		snap.HasNext = (l.qPos+1 < n) || (l.repeat == RepeatAll && n > 0) || (l.repeat == RepeatOne)
		snap.HasPrev = (l.qPos > 0) || (l.repeat == RepeatAll && n > 0)
		if l.repeat == RepeatOne {
			u := cur
			snap.UpNext = &u
		} else if l.qPos+1 < n {
			u := ordered[l.qPos+1]
			snap.UpNext = &u
		} else if l.repeat == RepeatAll && n > 0 {
			u := ordered[0]
			snap.UpNext = &u
		}
	}
	return snap
}

func (l *MediaLibrary) SummaryMap() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	snap := l.queueSnapshotLocked()
	return map[string]any{
		"playlists_count": len(l.playlists),
		"favorites_count": len(l.favorites),
		"history_count":   len(l.history),
		"storage_path":    l.persistPath,
		"storage_bytes":   l.StorageBytes(),
		"metadata_only":   true,
		"queue":           snap,
	}
}

// ---------- ClovaApp Stage 5 Playback & Library Integration ----------

func findCatalogRadioItem(station string) (MediaItem, bool) {
	name, streamURL, ok := matchStandaloneRadio(station)
	if !ok {
		return MediaItem{}, false
	}
	stID := ""
	artist := ""
	for _, st := range standaloneRadioStations {
		if st.URL == streamURL || st.Name == name {
			stID = st.ID
			artist = st.City + " • " + st.Genre
			break
		}
	}
	if stID == "" {
		stID = slugifyID(name)
	}
	return MediaItem{
		ID:         "radio:" + stID,
		Kind:       "radio",
		Title:      name,
		Artist:     artist,
		StationID:  stID,
		StationURL: streamURL,
		AddedAt:    time.Now().Unix(),
	}, true
}

// resolveYouTubeMetadata resolves query or video_id via on-demand clova-yt-rust and returns
// permanent metadata ONLY (zero temporary URL stored in MediaItem).
func (a *ClovaApp) resolveYouTubeMetadata(ctx context.Context, queryOrID string, isVideoID bool) (MediaItem, YouTubeExtractResult, error) {
	if a.yt == nil {
		return MediaItem{}, YouTubeExtractResult{}, fmt.Errorf("YouTubeRunner belum diinisialisasi")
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
		return MediaItem{}, res, err
	}
	title := strings.TrimSpace(res.Title)
	if title == "" {
		title = strings.TrimSpace(queryOrID)
	}
	item := MediaItem{
		ID:          "yt:" + res.VideoID,
		Kind:        "youtube",
		Title:       title,
		Artist:      strings.TrimSpace(res.Channel),
		VideoID:     strings.TrimSpace(res.VideoID),
		DurationSec: res.DurationSec,
		AddedAt:     time.Now().Unix(),
	}.sanitizeForStorage()
	return item, res, nil
}

// playMediaItemOnDemand starts a queued/playlist/favorite MediaItem, resolving YouTube URLs strictly on-demand.
func (a *ClovaApp) playMediaItemOnDemand(ctx context.Context, item MediaItem, source string) (MediaItem, error) {
	item = item.sanitizeForStorage()
	if a.library != nil {
		a.library.playGen.Add(1)
	}
	if item.Kind == "radio" {
		streamURL := item.StationURL
		title := item.Title
		if streamURL == "" {
			if cat, ok := findCatalogRadioItem(item.StationID); ok {
				streamURL = cat.StationURL
				if title == "" {
					title = cat.Title
				}
			}
		}
		if streamURL == "" {
			return item, fmt.Errorf("URL stasiun radio '%s' tidak tersedia", item.Title)
		}
		opts := MediaPlayOpts{
			URL:    streamURL,
			Title:  title,
			Kind:   "radio",
			Engine: "auto",
		}
		if err := a.startGeniusMediaWithOpts(opts); err != nil {
			return item, err
		}
		if a.library != nil {
			a.library.RecordHistory(item, source, "")
		}
		return item, nil
	}

	// YouTube: ALWAYS resolve fresh audio stream URL on-demand via clova-yt-rust!
	queryOrID := item.VideoID
	isID := queryOrID != ""
	if !isID {
		queryOrID = item.Title
	}
	resolved, res, err := a.resolveYouTubeMetadata(ctx, queryOrID, isID)
	if err != nil {
		return item, err
	}
	if item.Title == "" {
		item.Title = resolved.Title
	}
	if item.Artist == "" {
		item.Artist = resolved.Artist
	}
	if item.VideoID == "" {
		item.VideoID = resolved.VideoID
		item.ID = resolved.ID
	}
	if item.DurationSec == 0 {
		item.DurationSec = resolved.DurationSec
	}
	vid := resolved.VideoID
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
		Title:     item.Title,
		Kind:      "music",
		Engine:    "auto",
		VideoID:   vid,
		ExpireTS:  res.ExpireTS,
		RefreshFn: refreshFn,
	}
	if err := a.startGeniusMediaWithOpts(opts); err != nil {
		return item, err
	}
	if a.library != nil {
		a.library.RecordHistory(item, source, "")
	}
	return item, nil
}

// currentMediaItemSnapshot builds a permanent MediaItem for whichever radio or YouTube track is currently playing.
func (a *ClovaApp) currentMediaItemSnapshot() (MediaItem, bool) {
	if a.media == nil {
		return MediaItem{}, false
	}
	ms := a.media.Status()
	if ms.State == "stopped" && ms.Title == "" {
		return MediaItem{}, false
	}
	if ms.Kind == "radio" {
		if cat, ok := findCatalogRadioItem(ms.Title); ok {
			return cat, true
		}
		if ms.URL != "" {
			return MediaItem{
				ID:         "radio:" + slugifyID(ms.Title),
				Kind:       "radio",
				Title:      ms.Title,
				StationID:  slugifyID(ms.Title),
				StationURL: ms.URL,
			}.sanitizeForStorage(), true
		}
		return MediaItem{}, false
	}
	if ms.VideoID != "" {
		artist := ""
		var dur int64
		if a.library != nil {
			if cur, ok := a.library.CurrentItem(); ok && cur.VideoID == ms.VideoID {
				artist = cur.Artist
				dur = cur.DurationSec
			}
		}
		return MediaItem{
			ID:          "yt:" + ms.VideoID,
			Kind:        "youtube",
			Title:       ms.Title,
			Artist:      artist,
			VideoID:     ms.VideoID,
			DurationSec: dur,
		}.sanitizeForStorage(), true
	}
	if a.library != nil {
		if cur, ok := a.library.CurrentItem(); ok {
			return cur, true
		}
	}
	return MediaItem{}, false
}

func (a *ClovaApp) nowPlayingMetadata() map[string]any {
	var ms MediaStatus
	if a.media != nil {
		ms = a.media.Status()
	}
	var snap QueueSnapshot
	isFav := false
	if a.library != nil {
		snap = a.library.QueueSnapshot()
		if cur, ok := a.currentMediaItemSnapshot(); ok {
			isFav = a.library.IsFavorite(cur.ID)
		}
	}
	title := ms.Title
	artist := ""
	itemID := ""
	stationID := ""
	if snap.Current != nil && (ms.VideoID == "" || snap.Current.VideoID == ms.VideoID) {
		artist = snap.Current.Artist
		itemID = snap.Current.ID
		stationID = snap.Current.StationID
	}
	if itemID == "" && ms.VideoID != "" {
		itemID = "yt:" + ms.VideoID
	}
	return map[string]any{
		"state":        ms.State,
		"kind":         ms.Kind,
		"id":           itemID,
		"title":        title,
		"artist":       artist,
		"video_id":     ms.VideoID,
		"station_id":   stationID,
		"icy_title":    ms.ICYTitle,
		"now_playing":  ms.NowPlaying,
		"is_favorite":  isFav,
		"queue_source": snap.Source,
		"queue_pos":    snap.Position,
		"queue_index":  snap.Index,
		"queue_total":  snap.Total,
		"shuffle":      snap.Shuffle,
		"repeat":       snap.Repeat,
		"has_next":     snap.HasNext,
		"has_prev":     snap.HasPrev,
		"up_next":      snap.UpNext,
	}
}

func (a *ClovaApp) queuePlayNext(ctx context.Context) (MediaItem, QueueSnapshot, error) {
	if a.library == nil {
		return MediaItem{}, QueueSnapshot{}, fmt.Errorf("library belum diinisialisasi")
	}
	item, ok := a.library.Next()
	if !ok {
		return MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("sudah di item terakhir antrean")
	}
	played, err := a.playMediaItemOnDemand(ctx, item, a.library.QueueSnapshot().Source)
	return played, a.library.QueueSnapshot(), err
}

func (a *ClovaApp) queuePlayPrev(ctx context.Context) (MediaItem, QueueSnapshot, error) {
	if a.library == nil {
		return MediaItem{}, QueueSnapshot{}, fmt.Errorf("library belum diinisialisasi")
	}
	item, ok := a.library.Previous()
	if !ok {
		return MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("antrean kosong")
	}
	played, err := a.playMediaItemOnDemand(ctx, item, a.library.QueueSnapshot().Source)
	return played, a.library.QueueSnapshot(), err
}

func (a *ClovaApp) playPlaylistByName(ctx context.Context, name string, startIdx int, shuffleOverride *bool) (LocalPlaylist, MediaItem, QueueSnapshot, error) {
	if a.library == nil {
		return LocalPlaylist{}, MediaItem{}, QueueSnapshot{}, fmt.Errorf("library belum diinisialisasi")
	}
	pl, ok := a.library.GetPlaylist(name)
	if !ok {
		return LocalPlaylist{}, MediaItem{}, QueueSnapshot{}, fmt.Errorf("playlist '%s' tidak ditemukan", name)
	}
	if len(pl.Items) == 0 {
		return pl, MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("playlist '%s' masih kosong", pl.Name)
	}
	first, ok := a.library.SetQueue(pl.Items, startIdx, "playlist:"+pl.Name, shuffleOverride)
	if !ok {
		return pl, MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("playlist '%s' tidak memiliki item valid", pl.Name)
	}
	played, err := a.playMediaItemOnDemand(ctx, first, "playlist:"+pl.Name)
	return pl, played, a.library.QueueSnapshot(), err
}

func (a *ClovaApp) playFavoritesQueue(ctx context.Context, kindFilter string, shuffleOverride *bool) (MediaItem, QueueSnapshot, error) {
	if a.library == nil {
		return MediaItem{}, QueueSnapshot{}, fmt.Errorf("library belum diinisialisasi")
	}
	favs := a.library.ListFavorites(kindFilter)
	if len(favs) == 0 {
		return MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("daftar favorit masih kosong")
	}
	src := "favorites"
	if kindFilter != "" && kindFilter != "all" {
		src = "favorites:" + kindFilter
	}
	first, ok := a.library.SetQueue(favs, 0, src, shuffleOverride)
	if !ok {
		return MediaItem{}, a.library.QueueSnapshot(), fmt.Errorf("tidak ada item favorit valid")
	}
	played, err := a.playMediaItemOnDemand(ctx, first, src)
	return played, a.library.QueueSnapshot(), err
}

// onMediaCompleted handles natural EOF auto-next (respecting repeat_one, repeat_all, shuffle)
// with playGen stale-callback guard so manual Stop/Next never triggers double advance.
func (a *ClovaApp) onMediaCompleted(genAtComplete uint64) bool {
	if a.library == nil {
		return false
	}
	a.library.autoAdvMutex.Lock()
	defer a.library.autoAdvMutex.Unlock()
	if a.library.playGen.Load() != genAtComplete {
		return false
	}
	for tries := 0; tries < 3; tries++ {
		nextItem, reason, ok := a.library.AdvanceAutoNext()
		if !ok {
			return false
		}
		fmt.Printf("[QUEUE] Auto-next (%s): %s (%s)\n", reason, nextItem.Title, nextItem.ID)
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		_, err := a.playMediaItemOnDemand(ctx, nextItem, a.library.QueueSnapshot().Source)
		cancel()
		if err == nil {
			return true
		}
		fmt.Printf("[QUEUE] Auto-next gagal untuk %q: %v (coba item berikutnya)\n", nextItem.Title, err)
		if reason == "repeat_one" {
			return false
		}
	}
	return false
}

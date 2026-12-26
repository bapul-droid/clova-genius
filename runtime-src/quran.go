package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

const (
	defaultQuranNANDPath = "/etc/xiaozhi/quran-config.json"
	defaultQuranRAMPath  = "/tmp/clova-mini-media-lab/quran-config.json"
)

type QuranConfig struct {
	QariID      string `json:"qari_id"`
	LastSurah   int    `json:"last_surah,omitempty"`
	LastRadioID string `json:"last_radio_id,omitempty"`
}

// QuranService manages the 114-surah catalog, Indonesian phonetic search,
// qari preference, 24-hour Quran radio catalog, and streaming playback state (zero audio stored on NAND).
type QuranService struct {
	mu             sync.RWMutex
	cfg            QuranConfig
	writer         *DebouncedAtomicWriter
	currentSurah   int
	currentRadioID string
	mode           string // "surah" | "radio"
	active         bool
}

func resolveQuranConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_QURAN_CONFIG_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultQuranRAMPath
	}
	return defaultQuranNANDPath
}

func NewQuranService(path string) *QuranService {
	if strings.TrimSpace(path) == "" {
		path = resolveQuranConfigPath()
	}
	q := &QuranService{
		cfg:    QuranConfig{QariID: "alafasy"},
		writer: NewDebouncedAtomicWriter(path, 0o644, 0),
	}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		var loaded QuranConfig
		if json.Unmarshal(raw, &loaded) == nil && loaded.QariID != "" {
			if _, ok := findQari(loaded.QariID); ok {
				q.cfg = loaded
			}
		}
	}
	return q
}

func (q *QuranService) persistLocked() {
	if q.writer == nil {
		return
	}
	if raw, err := json.MarshalIndent(q.cfg, "", "  "); err == nil {
		_ = q.writer.WriteImmediate(raw)
	}
}

func (q *QuranService) ListQaris() []QariInfo {
	out := make([]QariInfo, len(quranQaris))
	copy(out, quranQaris)
	return out
}

func (q *QuranService) GetQari() QariInfo {
	q.mu.RLock()
	id := q.cfg.QariID
	q.mu.RUnlock()
	if qi, ok := findQari(id); ok {
		return qi
	}
	return quranQaris[0]
}

func (q *QuranService) SetQari(idOrName string) (QariInfo, error) {
	qi, ok := findQari(idOrName)
	if !ok {
		return QariInfo{}, fmt.Errorf("qari '%s' tidak ditemukan", idOrName)
	}
	q.mu.Lock()
	q.cfg.QariID = qi.ID
	q.persistLocked()
	q.mu.Unlock()
	return qi, nil
}

func findQari(idOrName string) (QariInfo, bool) {
	s := strings.ToLower(strings.TrimSpace(idOrName))
	if s == "" {
		return QariInfo{}, false
	}
	for _, qi := range quranQaris {
		if qi.ID == s || strings.Contains(strings.ToLower(qi.Name), s) {
			return qi, true
		}
	}
	return QariInfo{}, false
}

// normalizeSurahQuery strips common Indonesian prefixes and punctuation.
func normalizeSurahQuery(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, p := range []string{"surah ", "surat ", "qs ", "qs. ", "al-qur'an ", "alquran ", "quran ", "murottal ", "murattal "} {
		s = strings.TrimPrefix(s, p)
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// FindSurah resolves a surah by number (1..114), exact name, alias, or substring.
func FindSurah(query string) (SurahInfo, bool) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return SurahInfo{}, false
	}
	if n, err := strconv.Atoi(trimmed); err == nil && n >= 1 && n <= 114 {
		return quranSurahs[n-1], true
	}
	// Handle "surah 36" or "surat ke 18"
	for _, tok := range strings.Fields(trimmed) {
		if n, err := strconv.Atoi(strings.Trim(tok, ".,#")); err == nil && n >= 1 && n <= 114 {
			return quranSurahs[n-1], true
		}
	}

	norm := normalizeSurahQuery(trimmed)
	if norm == "" {
		return SurahInfo{}, false
	}
	// Strip leading "al"/"an"/"ar"/"as"/"at"/"az"/"asy" for fuzzy match fallback
	stripArticle := func(s string) string {
		for _, pref := range []string{"asy", "adh", "al", "an", "ar", "as", "at", "az", "ad"} {
			if len(s) > len(pref)+2 && strings.HasPrefix(s, pref) {
				return s[len(pref):]
			}
		}
		return s
	}
	normBare := stripArticle(norm)

	// Pass 1: exact normalized match on canonical name or aliases
	for _, su := range quranSurahs {
		cn := normalizeSurahQuery(su.Name)
		if cn == norm || stripArticle(cn) == normBare {
			return su, true
		}
		for _, al := range su.Aliases {
			an := normalizeSurahQuery(al)
			if an == norm || stripArticle(an) == normBare {
				return su, true
			}
		}
	}
	// Pass 2: substring match
	for _, su := range quranSurahs {
		cn := normalizeSurahQuery(su.Name)
		if strings.Contains(cn, norm) || (len(normBare) >= 3 && strings.Contains(cn, normBare)) {
			return su, true
		}
		for _, al := range su.Aliases {
			an := normalizeSurahQuery(al)
			if strings.Contains(an, norm) || (len(normBare) >= 3 && strings.Contains(an, normBare)) {
				return su, true
			}
		}
		if len(norm) >= 4 && strings.Contains(normalizeSurahQuery(su.MeaningID), norm) {
			return su, true
		}
	}
	return SurahInfo{}, false
}

// SearchCatalog filters the 114-surah catalog for UI / API search.
func SearchCatalog(query string) []SurahInfo {
	q := strings.TrimSpace(query)
	if q == "" {
		out := make([]SurahInfo, len(quranSurahs))
		copy(out, quranSurahs)
		return out
	}
	if n, err := strconv.Atoi(q); err == nil && n >= 1 && n <= 114 {
		return []SurahInfo{quranSurahs[n-1]}
	}
	norm := normalizeSurahQuery(q)
	var out []SurahInfo
	for _, su := range quranSurahs {
		if strings.Contains(normalizeSurahQuery(su.Name), norm) ||
			strings.Contains(normalizeSurahQuery(su.MeaningID), norm) {
			out = append(out, su)
			continue
		}
		for _, al := range su.Aliases {
			if strings.Contains(normalizeSurahQuery(al), norm) {
				out = append(out, su)
				break
			}
		}
	}
	return out
}

func (q *QuranService) StreamURL(surahNum int, qariID string) (SurahInfo, QariInfo, string, error) {
	if surahNum < 1 || surahNum > 114 {
		return SurahInfo{}, QariInfo{}, "", errors.New("nomor surah harus 1 sampai 114")
	}
	qi := q.GetQari()
	if strings.TrimSpace(qariID) != "" {
		if found, ok := findQari(qariID); ok {
			qi = found
		}
	}
	su := quranSurahs[surahNum-1]
	url := fmt.Sprintf("%s%03d.mp3", qi.BaseURL, su.Number)
	return su, qi, url, nil
}

func (q *QuranService) ListRadioStations() []QuranRadioStation {
	out := make([]QuranRadioStation, len(quranRadioStations))
	copy(out, quranRadioStations)
	return out
}

func FindQuranRadio(query string) (QuranRadioStation, bool) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return quranRadioStations[0], true
	}
	lower := strings.ToLower(trimmed)
	norm := normalizeSurahQuery(trimmed)
	for _, st := range quranRadioStations {
		if strings.ToLower(st.ID) == lower || strings.ToLower(st.Name) == lower || strings.ToLower(st.Reciter) == lower {
			return st, true
		}
		for _, al := range st.Aliases {
			if strings.ToLower(al) == lower || (norm != "" && normalizeSurahQuery(al) == norm) {
				return st, true
			}
		}
	}
	for _, st := range quranRadioStations {
		if strings.Contains(strings.ToLower(st.Name), lower) || strings.Contains(strings.ToLower(st.Reciter), lower) {
			return st, true
		}
		for _, al := range st.Aliases {
			alLow := strings.ToLower(al)
			if strings.Contains(lower, alLow) || strings.Contains(alLow, lower) {
				return st, true
			}
		}
	}
	if strings.Contains(lower, "quran") || strings.Contains(lower, "qur'an") || strings.Contains(lower, "murottal") || strings.Contains(lower, "murattal") || strings.Contains(lower, "24 jam") {
		return quranRadioStations[0], true
	}
	return QuranRadioStation{}, false
}

func (q *QuranService) MarkPlaying(surahNum int, qariID string) {
	q.mu.Lock()
	q.currentSurah = surahNum
	q.currentRadioID = ""
	q.mode = "surah"
	q.active = true
	q.cfg.LastSurah = surahNum
	if qariID != "" {
		if _, ok := findQari(qariID); ok {
			q.cfg.QariID = qariID
		}
	}
	q.persistLocked()
	q.mu.Unlock()
}

func (q *QuranService) MarkRadioPlaying(st QuranRadioStation) {
	q.mu.Lock()
	q.currentRadioID = st.ID
	q.mode = "radio"
	q.active = true
	q.cfg.LastRadioID = st.ID
	q.persistLocked()
	q.mu.Unlock()
}

func (q *QuranService) MarkStopped() {
	q.mu.Lock()
	q.active = false
	q.mu.Unlock()
}

func (q *QuranService) NextSurahNumber() int {
	q.mu.RLock()
	cur := q.currentSurah
	if cur <= 0 {
		cur = q.cfg.LastSurah
	}
	q.mu.RUnlock()
	if cur <= 0 || cur >= 114 {
		return 1
	}
	return cur + 1
}

func (q *QuranService) PrevSurahNumber() int {
	q.mu.RLock()
	cur := q.currentSurah
	if cur <= 0 {
		cur = q.cfg.LastSurah
	}
	q.mu.RUnlock()
	if cur <= 1 {
		return 114
	}
	return cur - 1
}

func (q *QuranService) StatusMap() map[string]any {
	q.mu.RLock()
	cur := q.currentSurah
	last := q.cfg.LastSurah
	curRadioID := q.currentRadioID
	lastRadioID := q.cfg.LastRadioID
	mode := q.mode
	active := q.active
	q.mu.RUnlock()
	qi := q.GetQari()
	var surahObj any
	if cur >= 1 && cur <= 114 {
		surahObj = quranSurahs[cur-1]
	} else if last >= 1 && last <= 114 {
		surahObj = quranSurahs[last-1]
	}
	var radioObj any
	lookupRadio := curRadioID
	if lookupRadio == "" {
		lookupRadio = lastRadioID
	}
	if lookupRadio != "" {
		if st, ok := FindQuranRadio(lookupRadio); ok {
			radioObj = st
		}
	}
	if mode == "" {
		mode = "surah"
	}
	return map[string]any{
		"active":        active,
		"mode":          mode,
		"current_surah": cur,
		"last_surah":    last,
		"surah":         surahObj,
		"current_radio": radioObj,
		"qari":          qi,
		"total_surahs":  len(quranSurahs),
		"total_radios":  len(quranRadioStations),
	}
}

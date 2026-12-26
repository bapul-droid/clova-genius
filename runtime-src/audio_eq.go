package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	eqSampleRate         = 48000.0
	eqMinDB              = -12.0
	eqMaxDB              = 12.0
	mediaGainMinDB       = -12.0
	mediaGainMaxDB       = 12.0
	defaultMediaGainDB   = 1.5
	assistGainMinDB      = -12.0
	assistGainMaxDB      = 6.0
	defaultAssistGainDB  = -2.0
	targetRMSMinDBFS     = -18.0
	targetRMSMaxDBFS     = -9.0
	defaultTargetRMSDBFS = -12.0
	normMinGainDB        = -2.5
	normMaxGainDB        = 8.5
	normGateDBFS         = -42.0
	sharedEQStatePath    = "/tmp/clova-mini-media-lab/eq.conf"
)

type EQPreset struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	BassDB      float64 `json:"bass_db"`
	MidDB       float64 `json:"mid_db"`
	TrebleDB    float64 `json:"treble_db"`
	Description string  `json:"description"`
}

var eqPresets = []EQPreset{
	{ID: "flat", Name: "Flat", BassDB: 0.0, MidDB: 0.0, TrebleDB: 0.0, Description: "Netral tanpa pewarnaan, proteksi subsonik 45 Hz aktif"},
	{ID: "bass_boost", Name: "Bass Boost", BassDB: 6.5, MidDB: -0.5, TrebleDB: 1.5, Description: "Bass hangat bertenaga untuk speaker mono Clova ON+"},
	{ID: "vocal", Name: "Vocal", BassDB: -2.0, MidDB: 4.5, TrebleDB: 2.0, Description: "Vokal jernih untuk radio berita, podcast, dan akustik"},
	{ID: "pop", Name: "Pop", BassDB: 2.5, MidDB: 2.0, TrebleDB: 3.0, Description: "Seimbang dan cerah untuk musik pop Indonesia"},
	{ID: "rock", Name: "Rock", BassDB: 4.5, MidDB: -1.5, TrebleDB: 4.0, Description: "Kurva V bertenaga untuk drum dan gitar"},
	{ID: "jazz", Name: "Jazz", BassDB: 3.0, MidDB: 1.5, TrebleDB: 2.5, Description: "Hangat dan detail untuk instrumen akustik"},
}

func lookupEQPreset(name string) (EQPreset, bool) {
	k := strings.ToLower(strings.TrimSpace(name))
	k = strings.ReplaceAll(k, "-", " ")
	k = strings.ReplaceAll(k, "_", " ")
	k = strings.Join(strings.Fields(k), " ")
	aliases := map[string]string{
		"flat":       "flat",
		"normal":     "flat",
		"netral":     "flat",
		"default":    "flat",
		"standar":    "flat",
		"bass boost": "bass_boost",
		"bassboost":  "bass_boost",
		"bass":       "bass_boost",
		"extra bass": "bass_boost",
		"super bass": "bass_boost",
		"vocal":      "vocal",
		"vokal":      "vocal",
		"suara":      "vocal",
		"pop":        "pop",
		"rock":       "rock",
		"jazz":       "jazz",
	}
	id, ok := aliases[k]
	if !ok {
		return EQPreset{}, false
	}
	for _, p := range eqPresets {
		if p.ID == id {
			return p, true
		}
	}
	return EQPreset{}, false
}

func clampEQDB(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < eqMinDB {
		return eqMinDB
	}
	if v > eqMaxDB {
		return eqMaxDB
	}
	return math.Round(v*10.0) / 10.0
}

// biquadFilter implements Direct Form II Transposed for minimal float ops and smooth coefficient updates.
type biquadFilter struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func (q *biquadFilter) step(x float64) float64 {
	y := q.b0*x + q.z1
	q.z1 = q.b1*x - q.a1*y + q.z2
	q.z2 = q.b2*x - q.a2*y
	return y
}

func (q *biquadFilter) setHighPass(fs, f0, Q float64) {
	w0 := 2.0 * math.Pi * f0 / fs
	cw, sw := math.Cos(w0), math.Sin(w0)
	alpha := sw / (2.0 * Q)
	a0 := 1.0 + alpha
	q.b0 = ((1.0 + cw) * 0.5) / a0
	q.b1 = (-(1.0 + cw)) / a0
	q.b2 = ((1.0 + cw) * 0.5) / a0
	q.a1 = (-2.0 * cw) / a0
	q.a2 = (1.0 - alpha) / a0
}

func (q *biquadFilter) setLowShelf(fs, f0, S, dB float64) {
	A := math.Pow(10.0, dB/40.0)
	w0 := 2.0 * math.Pi * f0 / fs
	cw, sw := math.Cos(w0), math.Sin(w0)
	alpha := (sw * 0.5) * math.Sqrt((A+1.0/A)*(1.0/S-1.0)+2.0)
	twoSqrtAAlpha := 2.0 * math.Sqrt(A) * alpha
	a0 := (A + 1.0) + (A-1.0)*cw + twoSqrtAAlpha
	q.b0 = (A * ((A + 1.0) - (A-1.0)*cw + twoSqrtAAlpha)) / a0
	q.b1 = (2.0 * A * ((A - 1.0) - (A+1.0)*cw)) / a0
	q.b2 = (A * ((A + 1.0) - (A-1.0)*cw - twoSqrtAAlpha)) / a0
	q.a1 = (-2.0 * ((A - 1.0) + (A+1.0)*cw)) / a0
	q.a2 = ((A + 1.0) + (A-1.0)*cw - twoSqrtAAlpha) / a0
}

func (q *biquadFilter) setPeaking(fs, f0, Q, dB float64) {
	A := math.Pow(10.0, dB/40.0)
	w0 := 2.0 * math.Pi * f0 / fs
	cw, sw := math.Cos(w0), math.Sin(w0)
	alpha := sw / (2.0 * Q)
	a0 := 1.0 + alpha/A
	q.b0 = (1.0 + alpha*A) / a0
	q.b1 = (-2.0 * cw) / a0
	q.b2 = (1.0 - alpha*A) / a0
	q.a1 = (-2.0 * cw) / a0
	q.a2 = (1.0 - alpha/A) / a0
}

func (q *biquadFilter) setHighShelf(fs, f0, S, dB float64) {
	A := math.Pow(10.0, dB/40.0)
	w0 := 2.0 * math.Pi * f0 / fs
	cw, sw := math.Cos(w0), math.Sin(w0)
	alpha := (sw * 0.5) * math.Sqrt((A+1.0/A)*(1.0/S-1.0)+2.0)
	twoSqrtAAlpha := 2.0 * math.Sqrt(A) * alpha
	a0 := (A + 1.0) - (A-1.0)*cw + twoSqrtAAlpha
	q.b0 = (A * ((A + 1.0) + (A-1.0)*cw + twoSqrtAAlpha)) / a0
	q.b1 = (-2.0 * A * ((A - 1.0) + (A+1.0)*cw)) / a0
	q.b2 = (A * ((A + 1.0) + (A-1.0)*cw - twoSqrtAAlpha)) / a0
	q.a1 = (2.0 * ((A - 1.0) - (A+1.0)*cw)) / a0
	q.a2 = ((A + 1.0) - (A-1.0)*cw - twoSqrtAAlpha) / a0
}

// softLimit prevents digital clipping/distortion smoothly (linear to 0.80, tanh knee to 0.99).
func softLimit(x float64) (float64, bool) {
	const knee = 0.80
	const head = 0.19
	if x > knee {
		return knee + head*math.Tanh((x-knee)/head), true
	}
	if x < -knee {
		return -knee - head*math.Tanh((-x-knee)/head), true
	}
	return x, false
}

func clampRangeDB(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return math.Round(v*10.0) / 10.0
}

func rmsToDBFS(rms float64) float64 {
	if rms <= 1e-6 {
		return -120.0
	}
	return math.Round((20.0*math.Log10(rms))*100.0) / 100.0
}

func computeEQPreampDB(bass, mid, treble float64) float64 {
	maxBoost := 0.0
	if bass > maxBoost {
		maxBoost = bass
	}
	if mid > maxBoost {
		maxBoost = mid
	}
	if treble > maxBoost {
		maxBoost = treble
	}
	// Gentle headroom compensation prevents heavy EQ boosts from squashing dynamics into limiter.
	return math.Round((-0.35*maxBoost)*100.0) / 100.0
}

type EQConfig struct {
	Enabled   bool    `json:"enabled"`
	Preset    string  `json:"preset"`
	BassDB    float64 `json:"bass_db"`
	MidDB     float64 `json:"mid_db"`
	TrebleDB  float64 `json:"treble_db"`
	PreampDB  float64 `json:"preamp_db"`
	UpdatedAt int64   `json:"updated_at"`
}

type AudioBalanceConfig struct {
	MediaGainDB     float64 `json:"media_gain_db"`
	AssistantGainDB float64 `json:"assistant_gain_db"`
	LoudnessNorm    bool    `json:"loudness_norm"`
	TargetRMSDBFS   float64 `json:"target_rms_dbfs"`
	UpdatedAt       int64   `json:"updated_at"`
}

type persistedAudioState struct {
	Version int                `json:"version"`
	EQ      EQConfig           `json:"eq"`
	Balance AudioBalanceConfig `json:"balance"`
}

// SharedAudioEQ runs in-process on AudioMixer's media channel (bypassing aiQ Xiaozhi/Dewi voice)
// and atomically publishes /tmp/clova-mini-media-lab/eq.conf for the shared Bluetooth LADSPA plugin.
type SharedAudioEQ struct {
	sharedPath    string
	persistWriter *DebouncedAtomicWriter

	cfgMu          sync.RWMutex
	cfg            EQConfig
	bal            AudioBalanceConfig
	gen            atomic.Uint64
	assistGainBits atomic.Uint64
	loudResetGen   atomic.Uint64

	// DSP state owned exclusively by AudioMixer.pumpLoop goroutine (zero lock contention per sample!)
	dspGen       uint64
	dspResetGen  uint64
	dspCfg       EQConfig
	dspBal       AudioBalanceConfig
	preampLin    float64
	mediaGainLin float64
	hasRMSEnv    bool
	rmsEnv       float64
	normGainDB   float64
	hpf          biquadFilter
	lowShelf     biquadFilter
	midPeak      biquadFilter
	highShelf    biquadFilter

	// Lightweight realtime telemetry
	chunksProcessed  atomic.Int64
	totalDSPNS       atomic.Int64
	limitedSamples   atomic.Int64
	liveMediaInBits  atomic.Uint64
	liveMediaOutBits atomic.Uint64
	liveNormGainBits atomic.Uint64
	liveMediaPkBits  atomic.Uint64
	liveAIRMSBits    atomic.Uint64
}

func NewSharedAudioEQ(sharedPath string) *SharedAudioEQ {
	return NewSharedAudioEQWithPersist(sharedPath, "")
}

func NewSharedAudioEQWithPersist(sharedPath, persistPath string) *SharedAudioEQ {
	now := time.Now().Unix()
	var pw *DebouncedAtomicWriter
	if persistPath != "" {
		pw = NewDebouncedAtomicWriter(persistPath, 0o600, nandPersistDebounce)
	}
	eq := &SharedAudioEQ{
		sharedPath:    sharedPath,
		persistWriter: pw,
		cfg: EQConfig{
			Enabled:   true,
			Preset:    "flat",
			BassDB:    0,
			MidDB:     0,
			TrebleDB:  0,
			PreampDB:  0,
			UpdatedAt: now,
		},
		bal: AudioBalanceConfig{
			MediaGainDB:     defaultMediaGainDB,
			AssistantGainDB: defaultAssistGainDB,
			LoudnessNorm:    true,
			TargetRMSDBFS:   defaultTargetRMSDBFS,
			UpdatedAt:       now,
		},
		preampLin:    1.0,
		mediaGainLin: math.Pow(10.0, defaultMediaGainDB/20.0),
	}
	if persistPath != "" {
		eq.loadPersistedState(persistPath)
	}
	eq.assistGainBits.Store(math.Float64bits(math.Pow(10.0, eq.bal.AssistantGainDB/20.0)))
	eq.liveMediaInBits.Store(math.Float64bits(-120.0))
	eq.liveMediaOutBits.Store(math.Float64bits(-120.0))
	eq.liveNormGainBits.Store(math.Float64bits(0.0))
	eq.liveMediaPkBits.Store(math.Float64bits(-120.0))
	eq.liveAIRMSBits.Store(math.Float64bits(-120.0))
	eq.gen.Store(1)
	eq.syncDSPCoeffs()
	eq.publishSharedFileLocked(eq.cfg, 1)
	return eq
}

func (e *SharedAudioEQ) loadPersistedState(path string) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var st persistedAudioState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	st.EQ.BassDB = clampEQDB(st.EQ.BassDB)
	st.EQ.MidDB = clampEQDB(st.EQ.MidDB)
	st.EQ.TrebleDB = clampEQDB(st.EQ.TrebleDB)
	st.EQ.PreampDB = computeEQPreampDB(st.EQ.BassDB, st.EQ.MidDB, st.EQ.TrebleDB)
	if st.EQ.Preset == "" {
		st.EQ.Preset = detectMatchingPreset(st.EQ.BassDB, st.EQ.MidDB, st.EQ.TrebleDB)
	}
	e.cfg = st.EQ
	st.Balance.MediaGainDB = clampRangeDB(st.Balance.MediaGainDB, mediaGainMinDB, mediaGainMaxDB)
	st.Balance.AssistantGainDB = clampRangeDB(st.Balance.AssistantGainDB, assistGainMinDB, assistGainMaxDB)
	if st.Balance.TargetRMSDBFS == 0 {
		st.Balance.TargetRMSDBFS = defaultTargetRMSDBFS
	} else {
		st.Balance.TargetRMSDBFS = clampRangeDB(st.Balance.TargetRMSDBFS, targetRMSMinDBFS, targetRMSMaxDBFS)
	}
	e.bal = st.Balance
	e.preampLin = math.Pow(10.0, e.cfg.PreampDB/20.0)
	e.mediaGainLin = math.Pow(10.0, e.bal.MediaGainDB/20.0)
}

func (e *SharedAudioEQ) schedulePersistLocked() {
	if e.persistWriter == nil {
		return
	}
	// Omit volatile UpdatedAt from hashed payload so identical settings produce 0 NAND writes
	st := persistedAudioState{
		Version: 1,
		EQ: EQConfig{
			Enabled:  e.cfg.Enabled,
			Preset:   e.cfg.Preset,
			BassDB:   e.cfg.BassDB,
			MidDB:    e.cfg.MidDB,
			TrebleDB: e.cfg.TrebleDB,
			PreampDB: e.cfg.PreampDB,
		},
		Balance: AudioBalanceConfig{
			MediaGainDB:     e.bal.MediaGainDB,
			AssistantGainDB: e.bal.AssistantGainDB,
			LoudnessNorm:    e.bal.LoudnessNorm,
			TargetRMSDBFS:   e.bal.TargetRMSDBFS,
		},
	}
	if raw, err := json.MarshalIndent(st, "", "  "); err == nil {
		e.persistWriter.Schedule(raw)
	}
}

func (e *SharedAudioEQ) Flush() error {
	if e.persistWriter == nil {
		return nil
	}
	return e.persistWriter.Flush()
}

func (e *SharedAudioEQ) syncDSPCoeffs() {
	if rg := e.loudResetGen.Load(); rg != e.dspResetGen {
		e.dspResetGen = rg
		e.hasRMSEnv = false
		e.rmsEnv = 0
		e.normGainDB = 0
		e.liveNormGainBits.Store(math.Float64bits(0.0))
	}
	g := e.gen.Load()
	if g == e.dspGen {
		return
	}
	e.cfgMu.RLock()
	c := e.cfg
	b := e.bal
	e.cfgMu.RUnlock()

	e.dspCfg = c
	e.dspBal = b
	e.dspGen = g
	e.preampLin = math.Pow(10.0, c.PreampDB/20.0)
	e.mediaGainLin = math.Pow(10.0, b.MediaGainDB/20.0)
	// Update coefficients in-place without clearing z1/z2 -> zero click/pop realtime switch!
	e.hpf.setHighPass(eqSampleRate, 45.0, 0.7071)
	e.lowShelf.setLowShelf(eqSampleRate, 125.0, 0.85, c.BassDB)
	e.midPeak.setPeaking(eqSampleRate, 1000.0, 1.0, c.MidDB)
	e.highShelf.setHighShelf(eqSampleRate, 7000.0, 0.80, c.TrebleDB)
}

func (e *SharedAudioEQ) BalanceConfig() AudioBalanceConfig {
	e.cfgMu.RLock()
	defer e.cfgMu.RUnlock()
	return e.bal
}

func (e *SharedAudioEQ) AssistantGainLinear() float64 {
	return math.Float64frombits(e.assistGainBits.Load())
}

func (e *SharedAudioEQ) ResetLoudness() {
	e.loudResetGen.Add(1)
}

func (e *SharedAudioEQ) RecordAIRMS(rms float64) {
	if rms > 0.004 {
		e.liveAIRMSBits.Store(math.Float64bits(rmsToDBFS(rms)))
	}
}

func (e *SharedAudioEQ) UpdateBalance(mediaGainDB, assistantGainDB *float64, loudnessNorm *bool, targetRMSDB *float64, reset bool) AudioBalanceConfig {
	e.cfgMu.Lock()
	b := e.bal
	if reset {
		b.MediaGainDB = defaultMediaGainDB
		b.AssistantGainDB = defaultAssistGainDB
		b.LoudnessNorm = true
		b.TargetRMSDBFS = defaultTargetRMSDBFS
	}
	if mediaGainDB != nil {
		b.MediaGainDB = clampRangeDB(*mediaGainDB, mediaGainMinDB, mediaGainMaxDB)
	}
	if assistantGainDB != nil {
		b.AssistantGainDB = clampRangeDB(*assistantGainDB, assistGainMinDB, assistGainMaxDB)
	}
	if loudnessNorm != nil {
		b.LoudnessNorm = *loudnessNorm
	}
	if targetRMSDB != nil {
		b.TargetRMSDBFS = clampRangeDB(*targetRMSDB, targetRMSMinDBFS, targetRMSMaxDBFS)
	}
	b.UpdatedAt = time.Now().Unix()
	e.bal = b
	e.assistGainBits.Store(math.Float64bits(math.Pow(10.0, b.AssistantGainDB/20.0)))
	e.gen.Add(1)
	if reset {
		e.loudResetGen.Add(1)
	}
	e.schedulePersistLocked()
	e.cfgMu.Unlock()
	fmt.Printf("[AUDIO-BAL] Realtime update media_gain=%.1fdB assistant_gain=%.1fdB loudness_norm=%v target=%.1fdBFS\n",
		b.MediaGainDB, b.AssistantGainDB, b.LoudnessNorm, b.TargetRMSDBFS)
	return b
}

func (e *SharedAudioEQ) publishSharedFileLocked(c EQConfig, gen uint64) {
	if e.sharedPath == "" || !strings.HasPrefix(e.sharedPath, "/tmp/") {
		return
	}
	_ = os.MkdirAll(filepath.Dir(e.sharedPath), 0o755)
	en := 0
	if c.Enabled {
		en = 1
	}
	line := fmt.Sprintf("%d %d %.2f %.2f %.2f %s\n", gen, en, c.BassDB, c.MidDB, c.TrebleDB, c.Preset)
	tmp := e.sharedPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(line), 0o644); err == nil {
		_ = os.Rename(tmp, e.sharedPath)
	}
}

func (e *SharedAudioEQ) Config() EQConfig {
	e.cfgMu.RLock()
	defer e.cfgMu.RUnlock()
	return e.cfg
}

func (e *SharedAudioEQ) SetPreset(name string) (EQConfig, error) {
	p, ok := lookupEQPreset(name)
	if !ok {
		return e.Config(), fmt.Errorf("preset EQ '%s' tidak dikenal (tersedia: flat, bass_boost, vocal, pop, rock, jazz)", name)
	}
	return e.Update(&p.BassDB, &p.MidDB, &p.TrebleDB, boolPtr(true), p.ID), nil
}

func (e *SharedAudioEQ) AdjustBand(band string, deltaDB float64) (EQConfig, error) {
	cur := e.Config()
	b, m, tr := cur.BassDB, cur.MidDB, cur.TrebleDB
	switch strings.ToLower(strings.TrimSpace(band)) {
	case "bass", "bas":
		b = clampEQDB(b + deltaDB)
	case "mid", "middle", "vokal":
		m = clampEQDB(m + deltaDB)
	case "treble", "trebel", "high":
		tr = clampEQDB(tr + deltaDB)
	default:
		return cur, fmt.Errorf("band EQ tidak dikenal: %s (gunakan bass, mid, atau treble)", band)
	}
	return e.Update(&b, &m, &tr, boolPtr(true), "custom"), nil
}

func (e *SharedAudioEQ) Update(bass, mid, treble *float64, enabled *bool, presetHint string) EQConfig {
	e.cfgMu.Lock()
	c := e.cfg
	if enabled != nil {
		c.Enabled = *enabled
	}
	if bass != nil {
		c.BassDB = clampEQDB(*bass)
	}
	if mid != nil {
		c.MidDB = clampEQDB(*mid)
	}
	if treble != nil {
		c.TrebleDB = clampEQDB(*treble)
	}
	if presetHint != "" {
		c.Preset = presetHint
	} else {
		c.Preset = detectMatchingPreset(c.BassDB, c.MidDB, c.TrebleDB)
	}
	c.PreampDB = computeEQPreampDB(c.BassDB, c.MidDB, c.TrebleDB)
	c.UpdatedAt = time.Now().Unix()
	e.cfg = c
	gen := e.gen.Add(1)
	e.publishSharedFileLocked(c, gen)
	e.schedulePersistLocked()
	e.cfgMu.Unlock()
	fmt.Printf("[EQ] Realtime update gen=%d enabled=%v preset=%s bass=%.1fdB mid=%.1fdB treble=%.1fdB preamp=%.2fdB\n",
		gen, c.Enabled, c.Preset, c.BassDB, c.MidDB, c.TrebleDB, c.PreampDB)
	return c
}

func detectMatchingPreset(b, m, t float64) string {
	for _, p := range eqPresets {
		if math.Abs(p.BassDB-b) < 0.05 && math.Abs(p.MidDB-m) < 0.05 && math.Abs(p.TrebleDB-t) < 0.05 {
			return p.ID
		}
	}
	return "custom"
}

func boolPtr(v bool) *bool { return &v }

// ProcessMediaStereoS16LE processes 48kHz stereo S16_LE media frames in-place:
// mono-sum -> 45Hz HPF -> optional 3-band EQ -> media gain & slow RMS loudness norm -> soft-limiter.
// Strictly invoked on AudioMixer's media channel only (Xiaozhi & Dewi aiQ bypasses completely).
func (e *SharedAudioEQ) ProcessMediaStereoS16LE(buf []byte) {
	if len(buf) < 4 {
		return
	}
	t0 := time.Now().UnixNano()
	e.syncDSPCoeffs()

	preamp := 1.0
	runBands := false
	if e.dspCfg.Enabled {
		preamp = e.preampLin
		runBands = !(math.Abs(e.dspCfg.BassDB) < 0.01 && math.Abs(e.dspCfg.MidDB) < 0.01 && math.Abs(e.dspCfg.TrebleDB) < 0.01)
	}
	normGainLin := 1.0
	if e.dspBal.LoudnessNorm {
		normGainLin = math.Pow(10.0, e.normGainDB/20.0)
	}
	totalGain := preamp * e.mediaGainLin * normGainLin

	var limited int64
	var inSumSq, outSumSq, peakAbs float64
	var frames int
	const inv32768 = 1.0 / 32768.0

	for i := 0; i+3 < len(buf); i += 4 {
		l := float64(int16(binary.LittleEndian.Uint16(buf[i:i+2]))) * inv32768
		r := float64(int16(binary.LittleEndian.Uint16(buf[i+2:i+4]))) * inv32768
		// Mono-sum tuned for Clova ON+ single speaker driver (matches Bluetooth LADSPA chain)
		x := 0.5 * (l + r)
		x = e.hpf.step(x)
		inSumSq += x * x
		if runBands {
			x = e.lowShelf.step(x)
			x = e.midPeak.step(x)
			x = e.highShelf.step(x)
		}
		y, lim := softLimit(x * totalGain)
		if lim {
			limited++
		}
		outSumSq += y * y
		ay := math.Abs(y)
		if ay > peakAbs {
			peakAbs = ay
		}
		v := math.Round(y * 32767.0)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		u := uint16(int16(v))
		binary.LittleEndian.PutUint16(buf[i:i+2], u)
		binary.LittleEndian.PutUint16(buf[i+2:i+4], u)
		frames++
	}

	if frames > 0 {
		inRMS := math.Sqrt(inSumSq / float64(frames))
		outRMS := math.Sqrt(outSumSq / float64(frames))
		inDB := rmsToDBFS(inRMS)
		if e.dspBal.LoudnessNorm {
			// Gate silence/pauses (< -42 dBFS) so quiet gaps never pump background noise.
			if inDB > normGateDBFS {
				if !e.hasRMSEnv {
					e.rmsEnv = inRMS
					e.hasRMSEnv = true
				} else if inRMS > e.rmsEnv {
					e.rmsEnv += 0.08 * (inRMS - e.rmsEnv)
				} else {
					e.rmsEnv += 0.025 * (inRMS - e.rmsEnv)
				}
				envDB := rmsToDBFS(e.rmsEnv)
				desired := e.dspBal.TargetRMSDBFS - envDB
				if desired < normMinGainDB {
					desired = normMinGainDB
				} else if desired > normMaxGainDB {
					desired = normMaxGainDB
				}
				// Faster downward attack protects loud transitions; gentle upward release avoids pumping.
				if desired < e.normGainDB {
					e.normGainDB += 0.18 * (desired - e.normGainDB)
				} else {
					e.normGainDB += 0.04 * (desired - e.normGainDB)
				}
			}
		} else if math.Abs(e.normGainDB) > 0.01 {
			e.normGainDB *= 0.85
			if math.Abs(e.normGainDB) <= 0.01 {
				e.normGainDB = 0
			}
		}
		e.liveMediaInBits.Store(math.Float64bits(inDB))
		e.liveMediaOutBits.Store(math.Float64bits(rmsToDBFS(outRMS)))
		e.liveNormGainBits.Store(math.Float64bits(math.Round(e.normGainDB*100.0) / 100.0))
		e.liveMediaPkBits.Store(math.Float64bits(rmsToDBFS(peakAbs)))
	}
	if limited > 0 {
		e.limitedSamples.Add(limited)
	}
	e.chunksProcessed.Add(1)
	e.totalDSPNS.Add(time.Now().UnixNano() - t0)
}

func (e *SharedAudioEQ) BalanceStatusMap(masterVol int, masterGain, duckTarget, duckCur float64) map[string]any {
	b := e.BalanceConfig()
	c := e.Config()
	return map[string]any{
		"master_volume":           masterVol,
		"master_gain_linear":      math.Round(masterGain*10000.0) / 10000.0,
		"media_gain_db":           b.MediaGainDB,
		"assistant_gain_db":       b.AssistantGainDB,
		"loudness_norm":           b.LoudnessNorm,
		"target_rms_dbfs":         b.TargetRMSDBFS,
		"norm_min_gain_db":        normMinGainDB,
		"norm_max_gain_db":        normMaxGainDB,
		"eq_preset":               c.Preset,
		"eq_enabled":              c.Enabled,
		"eq_preamp_db":            c.PreampDB,
		"duck_target":             duckTarget,
		"duck_current":            duckCur,
		"live_media_in_rms_dbfs":  math.Float64frombits(e.liveMediaInBits.Load()),
		"live_media_out_rms_dbfs": math.Float64frombits(e.liveMediaOutBits.Load()),
		"live_norm_gain_db":       math.Float64frombits(e.liveNormGainBits.Load()),
		"media_peak_dbfs":         math.Float64frombits(e.liveMediaPkBits.Load()),
		"live_ai_rms_dbfs":        math.Float64frombits(e.liveAIRMSBits.Load()),
		"limited_samples":         e.limitedSamples.Load(),
		"updated_at":              b.UpdatedAt,
	}
}

func (e *SharedAudioEQ) StatusMap() map[string]any {
	c := e.Config()
	chunks := e.chunksProcessed.Load()
	avgUS := 0.0
	if chunks > 0 {
		avgUS = math.Round((float64(e.totalDSPNS.Load())/float64(chunks)/1000.0)*10.0) / 10.0
	}
	return map[string]any{
		"enabled":          c.Enabled,
		"preset":           c.Preset,
		"bass_db":          c.BassDB,
		"mid_db":           c.MidDB,
		"treble_db":        c.TrebleDB,
		"preamp_db":        c.PreampDB,
		"generation":       e.gen.Load(),
		"updated_at":       c.UpdatedAt,
		"shared_bt_path":   e.sharedPath,
		"voice_bypass":     true,
		"chunks_processed": chunks,
		"dsp_avg_us":       avgUS,
		"limited_samples":  e.limitedSamples.Load(),
	}
}

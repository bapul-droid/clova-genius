package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultLabAuthPath   = "/tmp/clova-mini-media-lab/api-auth.json"
	defaultLabPairPINOut = "/tmp/clova-mini-media-lab/pair-pin"
	lanDiscoveryUDPPort  = 18081
	lanDiscoveryMagic    = "CLOVA_DISCOVER_V1"
	lanCtlListenAddr     = "0.0.0.0:18080"
	maxPairedTokens      = 16
	maxPairFailPerMin    = 5
)

type PairedClientToken struct {
	ID         string `json:"id"`
	ClientName string `json:"client_name"`
	Token      string `json:"token"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at,omitempty"`
}

type persistedAPIAuth struct {
	Version      int                 `json:"version"`
	DeviceID     string              `json:"device_id"`
	PairPIN      string              `json:"pair_pin"`
	PrimaryToken string              `json:"primary_token"`
	Clients      []PairedClientToken `json:"clients"`
	UpdatedAt    int64               `json:"updated_at"`
}

// LocalAPIAuth enforces per-device unique token authentication for LAN Local API access.
// Never uses hardcoded/universal tokens and never exposes Xiaozhi cloud/Wi-Fi credentials.
// In Stage 7 Hybrid firmware, pairing requires physical activation (opening a 3-min window + Dewi PIN readout).
type LocalAPIAuth struct {
	mu                    sync.Mutex
	persistPath           string
	pinOutPath            string
	deviceID              string
	requirePhysicalWindow bool

	pairPIN         string
	pairWindowUntil time.Time
	pairWindowGen   uint64
	primaryToken    string
	clients         []PairedClientToken

	failTimes []time.Time
}

func resolveAPIAuthPath() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_API_AUTH_PATH")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultLabAuthPath
	}
	return "/etc/xiaozhi/api-auth.json"
}

func randomHexToken(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		// Fallback should never happen on Linux /dev/urandom
		return fmt.Sprintf("%x%x", time.Now().UnixNano(), os.Getpid())
	}
	return hex.EncodeToString(b)
}

func randomSixDigitPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return fmt.Sprintf("%06d", (time.Now().UnixNano()%900000)+100000)
	}
	return fmt.Sprintf("%06d", n.Int64()+100000)
}

func NewLocalAPIAuth(persistPath, deviceID string) *LocalAPIAuth {
	pinOut := defaultLabPairPINOut
	if persistPath != "" && strings.HasPrefix(persistPath, "/tmp/") {
		pinOut = filepath.Join(filepath.Dir(persistPath), "pair-pin")
	}
	a := &LocalAPIAuth{
		persistPath:           persistPath,
		pinOutPath:            pinOut,
		deviceID:              deviceID,
		requirePhysicalWindow: true,
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loadLocked()
	changed := false
	if len(a.primaryToken) < 32 {
		a.primaryToken = randomHexToken(32)
		changed = true
	}
	if len(a.pairPIN) != 6 {
		a.pairPIN = randomSixDigitPIN()
		changed = true
	}
	if changed {
		a.saveLocked()
	}
	a.restoreVolatilePINLocked(time.Now())
	fmt.Printf("[API-AUTH] Stage 7 per-device LAN auth aktif (device_id=%s, physical_pair_window=true, paired_clients=%d)\n",
		deviceID, len(a.clients))
	return a
}

func (a *LocalAPIAuth) loadLocked() {
	if a.persistPath == "" {
		return
	}
	raw, err := os.ReadFile(a.persistPath)
	if err != nil || len(raw) == 0 {
		return
	}
	var st persistedAPIAuth
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	if st.DeviceID == "" || st.DeviceID == a.deviceID {
		a.pairPIN = strings.TrimSpace(st.PairPIN)
		a.primaryToken = strings.TrimSpace(st.PrimaryToken)
		a.clients = st.Clients
	}
}

func isSixASCII(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (a *LocalAPIAuth) writePINFileLocked() {
	if a.pinOutPath == "" {
		return
	}
	if labRAMOnly && !strings.HasPrefix(a.pinOutPath, "/tmp/") {
		return
	}
	_ = os.MkdirAll(filepath.Dir(a.pinOutPath), 0o755)
	payload := a.pairPIN + "\n"
	if !a.pairWindowUntil.IsZero() {
		payload = fmt.Sprintf("%s\n%d\n", a.pairPIN, a.pairWindowUntil.Unix())
	}
	tmp := a.pinOutPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(payload), 0o600); err == nil {
		if err := os.Rename(tmp, a.pinOutPath); err != nil {
			_ = os.Remove(tmp)
		}
	}
}

func (a *LocalAPIAuth) removePINFileLocked() {
	if a.pinOutPath != "" && strings.HasPrefix(a.pinOutPath, "/tmp/") {
		_ = os.Remove(a.pinOutPath)
	}
}

// restoreVolatilePINLocked resumes an unexpired physical pairing window across a
// provisioning restart (when clova-wifi pauses clova-xiaozhi-v2 during AP mode).
// Stale, expired, symlinked, or out-of-range (>10m) PIN files are deleted immediately.
func (a *LocalAPIAuth) restoreVolatilePINLocked(now time.Time) {
	if a.pinOutPath == "" || !strings.HasPrefix(a.pinOutPath, "/tmp/") {
		return
	}
	info, err := os.Lstat(a.pinOutPath)
	if err != nil {
		return
	}
	if !info.Mode().IsRegular() {
		a.removePINFileLocked()
		return
	}
	raw, err := os.ReadFile(a.pinOutPath)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 {
		a.removePINFileLocked()
		return
	}
	pin := strings.TrimSpace(lines[0])
	exp, err := strconv.ParseInt(strings.TrimSpace(lines[1]), 10, 64)
	if !isSixASCII(pin) || err != nil {
		a.removePINFileLocked()
		return
	}
	rem := time.Unix(exp, 0).Sub(now)
	if rem <= 0 || rem > 10*time.Minute {
		a.removePINFileLocked()
		return
	}
	a.pairPIN = pin
	a.pairWindowUntil = time.Unix(exp, 0)
	a.pairWindowGen++
	gen := a.pairWindowGen
	time.AfterFunc(rem, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.pairWindowGen != gen {
			return
		}
		a.pairWindowUntil = time.Time{}
		a.removePINFileLocked()
	})
	fmt.Printf("[API-AUTH] Melanjutkan jendela pairing fisik aktif dari sesi provisioning (sisa %ds)\n", int(rem.Seconds()))
}

// ClosePairingWindow closes any active physical pairing window and removes the
// volatile /tmp PIN file immediately so stale PINs cannot linger across sessions.
func (a *LocalAPIAuth) ClosePairingWindow() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pairWindowGen++
	a.pairWindowUntil = time.Time{}
	a.removePINFileLocked()
}

func (a *LocalAPIAuth) saveLocked() {
	if a.persistPath == "" {
		return
	}
	if labRAMOnly && !strings.HasPrefix(a.persistPath, "/tmp/") {
		return
	}
	st := persistedAPIAuth{
		Version:      1,
		DeviceID:     a.deviceID,
		PairPIN:      a.pairPIN,
		PrimaryToken: a.primaryToken,
		Clients:      a.clients,
		UpdatedAt:    time.Now().Unix(),
	}
	if st.Clients == nil {
		st.Clients = []PairedClientToken{}
	}
	if raw, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = writeFileAtomicSync(a.persistPath, raw, 0o600)
	}
}

// OpenPairingWindow rotates a fresh 6-digit PIN and opens a timed physical pairing window (default 3 min).
// Only writes volatile PIN file in /tmp (zero NAND write until a client actually pairs).
func (a *LocalAPIAuth) OpenPairingWindow(ttl time.Duration) (string, time.Time) {
	if ttl <= 0 {
		ttl = 3 * time.Minute
	}
	a.mu.Lock()
	a.pairPIN = randomSixDigitPIN()
	a.pairWindowUntil = time.Now().Add(ttl)
	a.pairWindowGen++
	gen := a.pairWindowGen
	pin := a.pairPIN
	until := a.pairWindowUntil
	a.writePINFileLocked()
	a.mu.Unlock()

	time.AfterFunc(ttl, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.pairWindowGen != gen {
			return
		}
		a.pairWindowUntil = time.Time{}
		a.removePINFileLocked()
	})
	return pin, until
}

func (a *LocalAPIAuth) PairingWindowStatus() (bool, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.requirePhysicalWindow {
		return true, 0
	}
	if a.pairWindowUntil.IsZero() {
		return false, 0
	}
	rem := int(time.Until(a.pairWindowUntil).Seconds())
	if rem <= 0 {
		return false, 0
	}
	return true, rem
}

func (a *LocalAPIAuth) PairPIN() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pairPIN
}

func (a *LocalAPIAuth) RotatePIN() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pairPIN = randomSixDigitPIN()
	a.saveLocked()
	return a.pairPIN
}

func (a *LocalAPIAuth) PairedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.clients)
}

// LoopbackInfo returns pairing PIN & primary token strictly for loopback (127.0.0.1) administration.
func (a *LocalAPIAuth) LoopbackInfo() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	clients := make([]map[string]any, 0, len(a.clients))
	for _, c := range a.clients {
		clients = append(clients, map[string]any{
			"id":           c.ID,
			"client_name":  c.ClientName,
			"created_at":   c.CreatedAt,
			"last_used_at": c.LastUsedAt,
		})
	}
	return map[string]any{
		"device_id":      a.deviceID,
		"pair_pin":       a.pairPIN,
		"primary_token":  a.primaryToken,
		"paired_clients": len(a.clients),
		"clients":        clients,
		"storage_path":   a.persistPath,
	}
}

func computePairClientProof(pin, tlsSHA256, clientNonce string) string {
	mac := hmac.New(sha256.New, []byte(pin))
	mac.Write([]byte("CLOVA_CLIENT_V2|" + strings.ToLower(tlsSHA256) + "|" + clientNonce))
	return hex.EncodeToString(mac.Sum(nil))
}

func computePairServerProof(pin, deviceID, tlsSHA256, clientNonce, token string) string {
	mac := hmac.New(sha256.New, []byte(pin))
	mac.Write([]byte("CLOVA_SERVER_V2|" + deviceID + "|" + strings.ToLower(tlsSHA256) + "|" + clientNonce + "|" + token))
	return hex.EncodeToString(mac.Sum(nil))
}

// PairWithChannelBinding authenticates first-time pairing using TLS-channel-bound HMAC-SHA256
// so the plaintext PIN never crosses an unverified TLS session and a LAN MITM presenting a
// forged certificate cannot obtain a token or forge the server proof.
func (a *LocalAPIAuth) PairWithChannelBinding(pin, clientProof, clientNonce, reqTLSSHA256, actualTLSSHA256, clientName string) (PairedClientToken, string, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-1 * time.Minute)
	kept := a.failTimes[:0]
	for _, ts := range a.failTimes {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	a.failTimes = kept
	if len(a.failTimes) >= maxPairFailPerMin {
		return PairedClientToken{}, "", http.StatusTooManyRequests, fmt.Errorf("terlalu banyak percobaan pairing gagal, tunggu 1 menit")
	}
	if a.requirePhysicalWindow && (a.pairWindowUntil.IsZero() || now.After(a.pairWindowUntil)) {
		return PairedClientToken{}, "", http.StatusForbidden, fmt.Errorf("mode pairing fisik belum aktif (tahan tombol O 2 detik di Clova hingga LED biru & nada pairing)")
	}

	actualTLSSHA256 = strings.ToLower(strings.TrimSpace(actualTLSSHA256))
	reqTLSSHA256 = strings.ToLower(strings.TrimSpace(reqTLSSHA256))
	clientNonce = strings.TrimSpace(clientNonce)
	clientProof = strings.ToLower(strings.TrimSpace(clientProof))

	// When TLS is active, require strict channel-binding (client_proof + client_nonce + matching tls_sha256)
	if actualTLSSHA256 != "" {
		if len(reqTLSSHA256) != 64 || subtle.ConstantTimeCompare([]byte(reqTLSSHA256), []byte(actualTLSSHA256)) != 1 {
			a.failTimes = append(a.failTimes, now)
			return PairedClientToken{}, "", http.StatusForbidden, fmt.Errorf("TLS channel-binding gagal: sertifikat tidak cocok perangkat ini")
		}
		if len(clientNonce) < 16 || len(clientProof) != 64 {
			a.failTimes = append(a.failTimes, now)
			return PairedClientToken{}, "", http.StatusBadRequest, fmt.Errorf("pairing TLS wajib memakai client_proof HMAC-SHA256 & client_nonce")
		}
		wantProof := computePairClientProof(a.pairPIN, actualTLSSHA256, clientNonce)
		if subtle.ConstantTimeCompare([]byte(clientProof), []byte(wantProof)) != 1 {
			a.failTimes = append(a.failTimes, now)
			return PairedClientToken{}, "", http.StatusUnauthorized, fmt.Errorf("PIN atau bukti TLS pairing tidak cocok")
		}
	} else {
		pin = strings.TrimSpace(pin)
		if len(pin) != len(a.pairPIN) || subtle.ConstantTimeCompare([]byte(pin), []byte(a.pairPIN)) != 1 {
			a.failTimes = append(a.failTimes, now)
			return PairedClientToken{}, "", http.StatusUnauthorized, fmt.Errorf("PIN pairing tidak cocok")
		}
	}

	clientName = strings.TrimSpace(clientName)
	if clientName == "" {
		clientName = "Android Client"
	}
	if len(clientName) > 48 {
		clientName = clientName[:48]
	}

	tok := PairedClientToken{
		ID:         "cl_" + randomHexToken(6),
		ClientName: clientName,
		Token:      randomHexToken(32),
		CreatedAt:  now.Unix(),
		LastUsedAt: now.Unix(),
	}
	a.clients = append(a.clients, tok)
	if len(a.clients) > maxPairedTokens {
		a.clients = a.clients[len(a.clients)-maxPairedTokens:]
	}
	serverProof := ""
	if actualTLSSHA256 != "" && clientNonce != "" {
		serverProof = computePairServerProof(a.pairPIN, a.deviceID, actualTLSSHA256, clientNonce, tok.Token)
	}
	// Close single-use physical pairing window immediately after successful pairing
	if a.requirePhysicalWindow {
		a.pairWindowUntil = time.Time{}
		if a.pinOutPath != "" && strings.HasPrefix(a.pinOutPath, "/tmp/") {
			_ = os.Remove(a.pinOutPath)
		}
	}
	a.saveLocked()
	fmt.Printf("[API-AUTH] Client baru berhasil paired (tls_bound=%v): id=%s name=%q total=%d\n", actualTLSSHA256 != "", tok.ID, tok.ClientName, len(a.clients))
	return tok, serverProof, http.StatusOK, nil
}

func (a *LocalAPIAuth) PairWithPIN(pin, clientName string) (PairedClientToken, int, error) {
	tok, _, code, err := a.PairWithChannelBinding(pin, "", "", "", "", clientName)
	return tok, code, err
}

// PairWithPhysicalConfirm allows pairing without spoken PIN digits strictly while the
// physical button pairing window (hold O >= 2s, blue LED, 3 min, single-use) is open
// and the client presents the exact observed TLS certificate SHA-256 of this device.
func (a *LocalAPIAuth) PairWithPhysicalConfirm(reqTLSSHA256, actualTLSSHA256, clientName string) (PairedClientToken, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-1 * time.Minute)
	kept := a.failTimes[:0]
	for _, ts := range a.failTimes {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	a.failTimes = kept
	if len(a.failTimes) >= maxPairFailPerMin {
		return PairedClientToken{}, http.StatusTooManyRequests, fmt.Errorf("terlalu banyak percobaan pairing gagal, tunggu 1 menit")
	}
	if a.pairWindowUntil.IsZero() || now.After(a.pairWindowUntil) {
		return PairedClientToken{}, http.StatusForbidden, fmt.Errorf("mode pairing fisik belum aktif (tahan tombol O 2 detik di Clova hingga LED biru & nada pairing)")
	}

	actualTLSSHA256 = strings.ToLower(strings.TrimSpace(actualTLSSHA256))
	reqTLSSHA256 = strings.ToLower(strings.TrimSpace(reqTLSSHA256))
	if actualTLSSHA256 != "" {
		if len(reqTLSSHA256) != 64 || subtle.ConstantTimeCompare([]byte(reqTLSSHA256), []byte(actualTLSSHA256)) != 1 {
			a.failTimes = append(a.failTimes, now)
			return PairedClientToken{}, http.StatusForbidden, fmt.Errorf("verifikasi TLS gagal: sertifikat tidak cocok perangkat ini")
		}
	}

	clientName = strings.TrimSpace(clientName)
	if clientName == "" {
		clientName = "Android Client"
	}
	if len(clientName) > 48 {
		clientName = clientName[:48]
	}

	tok := PairedClientToken{
		ID:         "cl_" + randomHexToken(6),
		ClientName: clientName,
		Token:      randomHexToken(32),
		CreatedAt:  now.Unix(),
		LastUsedAt: now.Unix(),
	}
	a.clients = append(a.clients, tok)
	if len(a.clients) > maxPairedTokens {
		a.clients = a.clients[len(a.clients)-maxPairedTokens:]
	}
	// Single-use physical window: close immediately after one client pairs
	a.pairWindowUntil = time.Time{}
	if a.pinOutPath != "" && strings.HasPrefix(a.pinOutPath, "/tmp/") {
		_ = os.Remove(a.pinOutPath)
	}
	a.saveLocked()
	fmt.Printf("[API-AUTH] Client baru berhasil paired (physical_confirm=true): id=%s name=%q total=%d\n", tok.ID, tok.ClientName, len(a.clients))
	return tok, http.StatusOK, nil
}

func (a *LocalAPIAuth) ValidateToken(tok string) bool {
	tok = strings.TrimSpace(tok)
	if len(tok) < 32 {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(tok) == len(a.primaryToken) && subtle.ConstantTimeCompare([]byte(tok), []byte(a.primaryToken)) == 1 {
		return true
	}
	for i := range a.clients {
		if len(tok) == len(a.clients[i].Token) && subtle.ConstantTimeCompare([]byte(tok), []byte(a.clients[i].Token)) == 1 {
			a.clients[i].LastUsedAt = time.Now().Unix()
			return true
		}
	}
	return false
}

func (a *LocalAPIAuth) RevokeToken(tokenOrID string) bool {
	tokenOrID = strings.TrimSpace(tokenOrID)
	if tokenOrID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, c := range a.clients {
		if c.ID == tokenOrID || (len(tokenOrID) == len(c.Token) && subtle.ConstantTimeCompare([]byte(tokenOrID), []byte(c.Token)) == 1) {
			a.clients = append(a.clients[:i], a.clients[i+1:]...)
			a.saveLocked()
			return true
		}
	}
	return false
}

func isLoopbackRemote(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func extractBearerToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	if hdr := strings.TrimSpace(r.Header.Get("X-Clova-Token")); hdr != "" {
		return hdr
	}
	return ""
}

func (a *LocalAPIAuth) WrapHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isLoopback := isLoopbackRemote(r.RemoteAddr)
		// /api/v1/auth/info is strictly loopback-only (never accessible over LAN)
		if r.URL.Path == "/api/v1/auth/info" && !isLoopback {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "loopback only"})
			return
		}
		if isLoopback {
			next.ServeHTTP(w, r)
			return
		}
		// Public minimal LAN endpoints (zero secrets, zero device control)
		switch r.URL.Path {
		case "/health", "/api/v1/discovery/info", "/api/v1/auth/pair":
			next.ServeHTTP(w, r)
			return
		}
		tok := extractBearerToken(r)
		if !a.ValidateToken(tok) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="clova-local-api"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":            false,
				"error":         "unauthorized: token perangkat Clova diperlukan",
				"pair_required": true,
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// startLANDiscoveryResponder listens on UDP :18081 and replies to CLOVA_DISCOVER_V1 probes
// with safe, non-sensitive discovery metadata (zero tokens, zero Xiaozhi credentials).
func (a *ClovaApp) startLANDiscoveryResponder(port int) {
	if port <= 0 {
		port = lanDiscoveryUDPPort
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		fmt.Printf("[DISCOVERY] Gagal bind UDP :%d: %v\n", port, err)
		return
	}
	fmt.Printf("[DISCOVERY] UDP LAN discovery responder aktif di :%d (magic=%s)\n", port, lanDiscoveryMagic)
	go func() {
		defer conn.Close()
		buf := make([]byte, 512)
		for {
			n, addr, rerr := conn.ReadFromUDP(buf)
			if rerr != nil {
				return
			}
			msg := strings.TrimSpace(string(buf[:n]))
			if !strings.HasPrefix(msg, lanDiscoveryMagic) {
				continue
			}
			tlsOn := a.apiTLS != nil
			tlsFP := ""
			apiPort := 18080
			if a.apiTLS != nil {
				tlsFP = a.apiTLS.SHA256Hex
				apiPort = lanTLSPort
			}
			pwActive, pwRem := false, 0
			if a.apiAuth != nil {
				pwActive, pwRem = a.apiAuth.PairingWindowStatus()
			}
			reply := map[string]any{
				"proto":                    lanDiscoveryMagic,
				"device_id":                a.deviceID,
				"name":                     "Clova ON+",
				"model":                    "clova-on-plus",
				"version":                  clovaVersion(),
				"stage":                    "stage7",
				"api_version":              "v1",
				"api_port":                 apiPort,
				"tls":                      tlsOn,
				"tls_port":                 lanTLSPort,
				"tls_sha256":               tlsFP,
				"pair_required":            true,
				"pair_window_active":       pwActive,
				"pair_window_remaining_sec": pwRem,
				"state":                    a.State().String(),
			}
			if raw, merr := json.Marshal(reply); merr == nil {
				_, _ = conn.WriteToUDP(raw, addr)
			}
		}
	}()
}

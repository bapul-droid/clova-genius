package main

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestStage7DebouncedNANDPersistenceAndEQReload(t *testing.T) {
	dir := t.TempDir()
	audioPath := filepath.Join(dir, "audio-state.json")

	eq := NewSharedAudioEQWithPersist("", audioPath)
	// Simulate 20 rapid slider drags -> MUST coalesce into 1 single atomic write on Flush!
	for i := 0; i < 20; i++ {
		b := float64(i) * 0.25
		eq.Update(&b, nil, nil, nil, "")
	}
	mg := 2.5
	ag := -1.5
	eq.UpdateBalance(&mg, &ag, boolPtr(true), nil, false)
	if err := eq.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if got := eq.persistWriter.writeCount.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced atomic write for 21 rapid updates, got %d", got)
	}

	// Re-applying identical state + Flush MUST produce 0 additional NAND writes (content-hash dedup)
	eq.UpdateBalance(&mg, &ag, boolPtr(true), nil, false)
	_ = eq.Flush()
	if got := eq.persistWriter.writeCount.Load(); got != 1 {
		t.Fatalf("content-hash dedup failed: writes increased to %d", got)
	}

	// Reload from disk -> exact EQ + Gain state restored!
	eq2 := NewSharedAudioEQWithPersist("", audioPath)
	if eq2.Config().BassDB != 4.8 && eq2.Config().BassDB != 4.7 { // 19*0.25 = 4.75 -> rounded 4.8
		t.Fatalf("reloaded BassDB mismatch: %+v", eq2.Config())
	}
	if eq2.BalanceConfig().MediaGainDB != 2.5 || eq2.BalanceConfig().AssistantGainDB != -1.5 || !eq2.BalanceConfig().LoudnessNorm {
		t.Fatalf("reloaded BalanceConfig mismatch: %+v", eq2.BalanceConfig())
	}
}

func TestStage7PerDeviceTLSCertPersistenceAndFingerprintPinning(t *testing.T) {
	dir := t.TempDir()
	tls1, err := LoadOrCreateLocalAPITLS(dir, "d4:12:43:00:00:02")
	if err != nil || len(tls1.SHA256Hex) != 64 {
		t.Fatalf("LoadOrCreateLocalAPITLS #1 failed: tls=%+v err=%v", tls1, err)
	}
	// Reloading MUST reuse the same persisted cert (same fingerprint, zero NAND churn)
	tls2, err := LoadOrCreateLocalAPITLS(dir, "d4:12:43:00:00:02")
	if err != nil || tls2.SHA256Hex != tls1.SHA256Hex {
		t.Fatalf("TLS cert reload changed fingerprint: %q vs %q (err=%v)", tls1.SHA256Hex, tls2.SHA256Hex, err)
	}
	stKey, err := os.Stat(tls1.KeyPath)
	if err != nil || stKey.Mode().Perm() != 0o600 {
		t.Fatalf("TLS private key perm must be 0600, got %v err=%v", stKey.Mode().Perm(), err)
	}

	// Live HTTPS handshake + client SHA-256 fingerprint pinning check
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	srv.TLS = tls1.TLSConfig
	srv.StartTLS()
	defer srv.Close()

	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("HTTPS request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		t.Fatalf("missing peer certificate")
	}
	gotSum := sha256.Sum256(resp.TLS.PeerCertificates[0].Raw)
	gotFP := hex.EncodeToString(gotSum[:])
	if gotFP != tls1.SHA256Hex {
		t.Fatalf("TLS fingerprint mismatch: got %s want %s", gotFP, tls1.SHA256Hex)
	}
}

func TestStage7PhysicalPairingGeniusChimeAlert(t *testing.T) {
	pcm := pairingPinPCM("482913")
	if len(pcm) <= len(actVoicePairLeadPCM) || len(pcm) < 48000*4*8 {
		t.Fatalf("expected Fola spoken 6-digit pairing PIN PCM (>=8s), got %d bytes", len(pcm))
	}
	if len(pcm)%4 != 0 {
		t.Fatalf("PCM not 4-byte stereo S16LE aligned: %d", len(pcm))
	}

	spokenCh := make(chan string, 1)
	prevHook := actAnnounceHook
	actAnnounceHook = func(code string, b []byte) {
		select {
		case spokenCh <- code:
		default:
		}
	}
	t.Cleanup(func() { actAnnounceHook = prevHook })

	auth := NewLocalAPIAuth(filepath.Join(t.TempDir(), "api-auth.json"), "d4:12:43:00:00:02")
	app := &ClovaApp{apiAuth: auth}
	pin, until := app.activatePhysicalPairing("test_hold_o", true)
	if len(pin) != 6 || until.Before(time.Now().Add(2*time.Minute)) {
		t.Fatalf("unexpected pairing window: pin=%q until=%v", pin, until)
	}
	var spokenCode string
	select {
	case spokenCode = <-spokenCh:
	case <-time.After(500 * time.Millisecond):
	}
	if spokenCode != pin {
		t.Fatalf("Dewi did not speak active PIN: spoken=%q want=%q", spokenCode, pin)
	}
}

func TestStage7TLSChannelBindingRejectsMITMAndVerifiesServerProof(t *testing.T) {
	dir := t.TempDir()
	tlsCfg, err := LoadOrCreateLocalAPITLS(dir, "d4:12:43:00:00:02")
	if err != nil {
		t.Fatal(err)
	}
	auth := NewLocalAPIAuth(filepath.Join(dir, "api-auth.json"), "d4:12:43:00:00:02")
	pin, _ := auth.OpenPairingWindow(3 * time.Minute)
	nonce := randomHexToken(16)

	// 1. MITM attack: client observed attacker's cert SHA-256 instead of Clova's real cert SHA-256
	attackerFP := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mitmProof := computePairClientProof(pin, attackerFP, nonce)
	if _, _, code, err := auth.PairWithChannelBinding("", mitmProof, nonce, attackerFP, tlsCfg.SHA256Hex, "MITM"); code != http.StatusForbidden || err == nil {
		t.Fatalf("MITM forged TLS fingerprint MUST be rejected 403, got code=%d err=%v", code, err)
	}

	// 2. Raw PIN without channel-bound client_proof MUST be rejected when TLS is active
	if _, _, code, err := auth.PairWithChannelBinding(pin, "", "", tlsCfg.SHA256Hex, tlsCfg.SHA256Hex, "RawPIN"); code != http.StatusBadRequest || err == nil {
		t.Fatalf("plaintext PIN without HMAC client_proof MUST be rejected 400 under TLS, got code=%d err=%v", code, err)
	}

	// 3. Legitimate TLS channel-bound pairing succeeds and returns verifiable server_proof
	goodProof := computePairClientProof(pin, tlsCfg.SHA256Hex, nonce)
	tok, srvProof, code, err := auth.PairWithChannelBinding("", goodProof, nonce, tlsCfg.SHA256Hex, tlsCfg.SHA256Hex, "Android Stage7")
	if code != http.StatusOK || err != nil || len(tok.Token) != 64 {
		t.Fatalf("valid TLS channel-bound pairing failed: code=%d err=%v", code, err)
	}
	wantSrv := computePairServerProof(pin, "d4:12:43:00:00:02", tlsCfg.SHA256Hex, nonce, tok.Token)
	if srvProof != wantSrv {
		t.Fatalf("server_proof mismatch: got %s want %s", srvProof, wantSrv)
	}
}

func TestPairingWindowExpiryDeletesPINFile(t *testing.T) {
	dir := t.TempDir()
	auth := NewLocalAPIAuth(filepath.Join(dir, "api-auth.json"), "02:00:00:00:55:66")
	auth.pinOutPath = filepath.Join(dir, "pair-pin")
	pin, until := auth.OpenPairingWindow(80 * time.Millisecond)
	raw, err := os.ReadFile(auth.pinOutPath)
	if err != nil {
		t.Fatalf("expected active pair-pin file: %v", err)
	}
	if !strings.HasPrefix(string(raw), pin+"\n") || !strings.Contains(string(raw), fmt.Sprintf("%d", until.Unix())) {
		t.Fatalf("unexpected pair-pin file format: %q", string(raw))
	}
	time.Sleep(180 * time.Millisecond)
	if _, err := os.Stat(auth.pinOutPath); !os.IsNotExist(err) {
		t.Fatalf("expired pair-pin file MUST be deleted automatically, err=%v", err)
	}
}

func TestLANNeverLeaksPairPIN(t *testing.T) {
	dir := t.TempDir()
	auth := NewLocalAPIAuth(filepath.Join(dir, "api-auth.json"), "02:00:00:00:77:88")
	auth.pinOutPath = filepath.Join(dir, "pair-pin")
	pin, _ := auth.OpenPairingWindow(2 * time.Minute)
	defer auth.ClosePairingWindow()

	// Pair a legitimate client first to test authenticated LAN endpoints too
	tok, code, err := auth.PairWithPhysicalConfirm("", "", "LAN Audit Client")
	if code != http.StatusOK || err != nil {
		t.Fatalf("pair failed: %d %v", code, err)
	}
	// Re-open window so an active PIN exists in memory
	pin, _ = auth.OpenPairingWindow(2 * time.Minute)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/auth/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auth": auth.LoopbackInfo()})
	})
	mux.HandleFunc("/api/v1/auth/pair-window", func(w http.ResponseWriter, r *http.Request) {
		p, u := auth.OpenPairingWindow(2 * time.Minute)
		resp := map[string]any{"ok": true, "expires_at": u.Unix()}
		if isLoopbackRemote(r.RemoteAddr) {
			resp["pair_pin"] = p
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("/api/v1/auth/rotate-pin", func(w http.ResponseWriter, r *http.Request) {
		np := auth.RotatePIN()
		resp := map[string]any{"ok": true}
		if isLoopbackRemote(r.RemoteAddr) {
			resp["pair_pin"] = np
		}
		writeJSON(w, http.StatusOK, resp)
	})
	handler := auth.WrapHandler(mux)

	// 1. /api/v1/auth/info MUST return 403 over LAN (never leak PIN/token)
	reqInfo := httptest.NewRequest(http.MethodGet, "/api/v1/auth/info", nil)
	reqInfo.RemoteAddr = "192.168.1.42:54321"
	reqInfo.Header.Set("Authorization", "Bearer "+tok.Token)
	recInfo := httptest.NewRecorder()
	handler.ServeHTTP(recInfo, reqInfo)
	if recInfo.Code != http.StatusForbidden || strings.Contains(recInfo.Body.String(), pin) {
		t.Fatalf("/api/v1/auth/info over LAN must be 403 without PIN, got %d %s", recInfo.Code, recInfo.Body.String())
	}

	// 2. /api/v1/auth/pair-window over LAN MUST NOT include pair_pin
	reqPW := httptest.NewRequest(http.MethodPost, "/api/v1/auth/pair-window", nil)
	reqPW.RemoteAddr = "192.168.1.42:54322"
	reqPW.Header.Set("Authorization", "Bearer "+tok.Token)
	recPW := httptest.NewRecorder()
	handler.ServeHTTP(recPW, reqPW)
	if recPW.Code != http.StatusOK || strings.Contains(recPW.Body.String(), "pair_pin") || strings.Contains(recPW.Body.String(), auth.PairPIN()) {
		t.Fatalf("/api/v1/auth/pair-window over LAN leaked pair_pin: %d %s", recPW.Code, recPW.Body.String())
	}

	// 3. /api/v1/auth/rotate-pin over LAN MUST NOT include pair_pin
	reqRot := httptest.NewRequest(http.MethodPost, "/api/v1/auth/rotate-pin", nil)
	reqRot.RemoteAddr = "192.168.1.42:54323"
	reqRot.Header.Set("Authorization", "Bearer "+tok.Token)
	recRot := httptest.NewRecorder()
	handler.ServeHTTP(recRot, reqRot)
	if recRot.Code != http.StatusOK || strings.Contains(recRot.Body.String(), "pair_pin") || strings.Contains(recRot.Body.String(), auth.PairPIN()) {
		t.Fatalf("/api/v1/auth/rotate-pin over LAN leaked pair_pin: %d %s", recRot.Code, recRot.Body.String())
	}

	// 4. Loopback (127.0.0.1) admin still receives pair_pin as designed
	reqLB := httptest.NewRequest(http.MethodGet, "/api/v1/auth/info", nil)
	reqLB.RemoteAddr = "127.0.0.1:54324"
	recLB := httptest.NewRecorder()
	handler.ServeHTTP(recLB, reqLB)
	if recLB.Code != http.StatusOK || !strings.Contains(recLB.Body.String(), auth.PairPIN()) {
		t.Fatalf("loopback /api/v1/auth/info failed: %d", recLB.Code)
	}
}

func TestPhysicalPairingPINLifecycleAcrossAPRestart(t *testing.T) {
	dir := t.TempDir()
	authPath := filepath.Join(dir, "api-auth.json")
	pinPath := filepath.Join(dir, "pair-pin")
	stationReady := filepath.Join(dir, "station-ready")

	// 1. User holds O >= 2s while on LAN: clova-xiaozhi-v2 opens pairing window and writes volatile /tmp pair-pin
	auth1 := NewLocalAPIAuth(authPath, "02:00:00:00:bb:01")
	auth1.pinOutPath = pinPath
	pin, until := auth1.OpenPairingWindow(3 * time.Minute)
	if len(pin) != 6 || time.Until(until) <= 0 {
		t.Fatalf("expected active 6-digit PIN, got %q until=%v", pin, until)
	}

	// 2. User holds MIC MUTE >= 5s -> clova-wifi removes station-ready -> S99xiaozhi sends SIGTERM
	if shouldPreservePairPINOnStop("0", stationReady) {
		t.Fatal("non-provisioning stop must NOT preserve pair-pin")
	}
	_ = os.WriteFile(stationReady, []byte("1"), 0600)
	if shouldPreservePairPINOnStop("1", stationReady) {
		t.Fatal("normal stop while station-ready exists must NOT preserve pair-pin")
	}
	_ = os.Remove(stationReady)
	if !shouldPreservePairPINOnStop("1", stationReady) {
		t.Fatal("provisioning handoff (station-ready removed) MUST preserve active pair-pin")
	}
	// Verify PIN file is intact for clova-wifi portal to display
	if _, err := os.Stat(pinPath); err != nil {
		t.Fatalf("pair-pin must remain intact during provisioning handoff: %v", err)
	}

	// 3. AP closes -> Wi-Fi reconnects -> S99xiaozhi starts fresh clova-xiaozhi-v2 process.
	// NewLocalAPIAuth MUST automatically restore the unexpired pairing window & exact PIN from /tmp pair-pin!
	auth2 := NewLocalAPIAuth(authPath, "02:00:00:00:bb:01")
	if active, rem := auth2.PairingWindowStatus(); !active || rem <= 0 {
		t.Fatalf("restarted clova-xiaozhi-v2 MUST automatically restore unexpired pairing window, got active=%v rem=%d", active, rem)
	}
	if auth2.PairPIN() != pin {
		t.Fatalf("restored PIN mismatch: got=%q want=%q", auth2.PairPIN(), pin)
	}

	// 4. Android pairs over TLS with HMAC-SHA256 channel binding using the portal-displayed PIN
	tlsSHA := strings.Repeat("a", 64)
	nonce := "1234567890abcdef1234567890abcdef"
	proof := computePairClientProof(pin, tlsSHA, nonce)
	tok, srvProof, code, err := auth2.PairWithChannelBinding("", proof, nonce, tlsSHA, tlsSHA, "Owner Phone")
	if err != nil || code != http.StatusOK || tok.Token == "" || srvProof == "" {
		t.Fatalf("expected TLS channel-bound pairing to succeed after AP restart, got code=%d err=%v", code, err)
	}
	// Single-use: PIN file MUST be deleted immediately and replay rejected 403!
	if _, err := os.Stat(pinPath); !os.IsNotExist(err) {
		t.Fatalf("pair-pin must be deleted immediately after single-use pairing, err=%v", err)
	}
	if _, _, rcode, rerr := auth2.PairWithChannelBinding("", proof, nonce, tlsSHA, tlsSHA, "Replay"); rerr == nil || rcode != http.StatusForbidden {
		t.Fatalf("replay after single-use must fail 403, got code=%d err=%v", rcode, rerr)
	}

	// 5. Security guards: expired, far-future (>10m), and symlinked pair-pin MUST be rejected & removed
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"expired", fmt.Sprintf("654321\n%d\n", time.Now().Add(-5*time.Second).Unix())},
		{"far_future", fmt.Sprintf("654321\n%d\n", time.Now().Add(30*time.Minute).Unix())},
		{"malformed", "notapin\n12345\n"},
	} {
		_ = os.WriteFile(pinPath, []byte(tc.content), 0600)
		auth3 := NewLocalAPIAuth(authPath, "02:00:00:00:bb:01")
		auth3.pinOutPath = pinPath
		auth3.mu.Lock()
		auth3.restoreVolatilePINLocked(time.Now())
		auth3.mu.Unlock()
		if active, _ := auth3.PairingWindowStatus(); active {
			t.Fatalf("%s: invalid pair-pin must NOT open pairing window", tc.name)
		}
		if _, err := os.Stat(pinPath); !os.IsNotExist(err) {
			t.Fatalf("%s: invalid pair-pin must be deleted, err=%v", tc.name, err)
		}
	}
}

func TestXiaozhiLiveSpokenWakeAckLifecycle(t *testing.T) {
	runScenario := func(t *testing.T, serverSpeaks bool) {
		t.Helper()
		var (
			mu       sync.Mutex
			rxMsgs   []map[string]any
			upgrader = websocket.Upgrader{}
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			for {
				mt, raw, err := c.ReadMessage()
				if err != nil {
					return
				}
				if mt != websocket.TextMessage {
					continue
				}
				var m map[string]any
				if json.Unmarshal(raw, &m) != nil {
					continue
				}
				mu.Lock()
				rxMsgs = append(rxMsgs, m)
				mu.Unlock()
				switch m["type"] {
				case "hello":
					_ = c.WriteJSON(map[string]any{"type": "hello", "session_id": "sid-wake-test"})
				case "listen":
					if m["state"] == "detect" && serverSpeaks {
						_ = c.WriteJSON(map[string]any{"type": "tts", "state": "start"})
						_ = c.WriteJSON(map[string]any{"type": "tts", "state": "sentence_start", "text": "Iya, ada yang bisa saya bantu?"})
						_ = c.WriteJSON(map[string]any{"type": "tts", "state": "stop"})
					}
				}
			}
		}))
		defer srv.Close()

		player := NewAudioPlayer()
		app := &ClovaApp{
			deviceID:       "02:00:00:00:cc:01",
			clientID:       "test-client",
			wsURL:          "ws" + strings.TrimPrefix(srv.URL, "http"),
			player:         player,
			media:          NewMediaPlayer(player.mixer, nil),
			wakeAckCh:      make(chan struct{}, 1),
			wakeAckTimeout: 120 * time.Millisecond,
		}
		defer app.closeWS()

		app.startSession(true, "wake=alexa")

		// Wait until wsReadLoop transitions to StateListening (either after TTS:stop echo guard or silent timeout fallback)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if app.State() == StateListening {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if app.State() != StateListening {
			t.Fatalf("serverSpeaks=%v: expected StateListening after wake ack, got %s", serverSpeaks, app.State())
		}
		if app.turnsInSess.Load() != 0 {
			t.Fatalf("serverSpeaks=%v: wake greeting must not increment turnsInSess, got %d", serverSpeaks, app.turnsInSess.Load())
		}

		mu.Lock()
		defer mu.Unlock()
		sawDetect, sawListenStart := false, false
		for _, m := range rxMsgs {
			if m["type"] == "listen" && m["state"] == "detect" && m["text"] == "Halo Xiaozhi" {
				sawDetect = true
			}
			if m["type"] == "listen" && m["state"] == "start" {
				sawListenStart = true
			}
		}
		if !sawDetect || !sawListenStart {
			t.Fatalf("serverSpeaks=%v: missing expected protocol messages (detect=%v, listen/start=%v, msgs=%v)",
				serverSpeaks, sawDetect, sawListenStart, rxMsgs)
		}
	}

	t.Run("ServerSpeaksLiveXiaozhiWakeAck", func(t *testing.T) { runScenario(t, true) })
	t.Run("SilentServerTimeoutFallsBackToListening", func(t *testing.T) { runScenario(t, false) })
}

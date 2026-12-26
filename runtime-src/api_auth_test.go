package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAPIAuthLANSecurityAndPerDevicePairing(t *testing.T) {
	authPath := filepath.Join("/tmp", "clova-test-auth-"+t.Name()+".json")
	t.Cleanup(func() {
		_ = os.Remove(authPath)
		_ = os.Remove(filepath.Join("/tmp", "pair-pin"))
	})

	ap := &AudioPlayer{volume: 45}
	ap.mixer = &AudioMixer{
		player: ap,
		aiQ:    newPCMQueue(aiMaxBufBytes),
		mediaQ: newPCMQueue(mediaMaxBufBytes),
		eq:     NewSharedAudioEQ(""),
	}
	auth := NewLocalAPIAuth(authPath, "d4:12:43:00:00:02")
	app := &ClovaApp{
		deviceID: "d4:12:43:00:00:02",
		wsToken:  "SECRET_XIAOZHI_TOKEN_MUST_NEVER_LEAK",
		player:   ap,
		media:    NewMediaPlayer(ap.mixer, nil),
		yt:       NewYouTubeRunner(),
		library:  NewMediaLibrary(""),
		apiAuth:  auth,
	}
	handler := auth.WrapHandler(app.newLabControlMux())

	reqLAN := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.RemoteAddr = "192.168.1.99:54321"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		return rr
	}

	// 1. Unauthenticated LAN access to /api/v1/status, /api/v1/eq, /api/v1/volume MUST fail 401
	for _, p := range []string{"/api/v1/status", "/api/v1/eq", "/api/v1/audio/gain", "/api/v1/queue", "/api/v1/playlists"} {
		rr := reqLAN(http.MethodGet, p, "", "")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated LAN GET %s, got %d: %s", p, rr.Code, rr.Body.String())
		}
	}

	// 2. /api/v1/auth/info MUST be 403 Forbidden from LAN (strictly loopback-only)
	if rr := reqLAN(http.MethodGet, "/api/v1/auth/info", "", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for LAN /api/v1/auth/info, got %d", rr.Code)
	}

	// 3. /api/v1/discovery/info is public on LAN and MUST NOT leak tokens or Xiaozhi credentials
	rrDisc := reqLAN(http.MethodGet, "/api/v1/discovery/info", "", "")
	if rrDisc.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/v1/discovery/info, got %d", rrDisc.Code)
	}
	bodyDisc := rrDisc.Body.String()
	if strings.Contains(bodyDisc, "SECRET_XIAOZHI") || strings.Contains(bodyDisc, auth.PairPIN()) || strings.Contains(bodyDisc, auth.primaryToken) {
		t.Fatalf("CRITICAL: discovery leaked secret: %s", bodyDisc)
	}

	// 4. Before physical activation, /api/v1/auth/pair MUST be 403 Forbidden;
	// after OpenPairingWindow, wrong PIN is 401 and valid PIN pairs + closes single-use window.
	if rrClosed := reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"`+auth.PairPIN()+`","client_name":"Early"}`, ""); rrClosed.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before physical pairing window opened, got %d", rrClosed.Code)
	}
	pin, _ := auth.OpenPairingWindow(3 * 60 * 1e9)
	if rrBad := reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"000000","client_name":"Attacker"}`, ""); rrBad.Code != http.StatusUnauthorized {
		t.Fatalf("wrong PIN expected 401, got %d", rrBad.Code)
	}
	rrPair := reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"`+pin+`","client_name":"Pixel Test"}`, "")
	if rrPair.Code != http.StatusOK {
		t.Fatalf("valid PIN pair failed: %d %s", rrPair.Code, rrPair.Body.String())
	}
	// Single-use window closes immediately after pairing
	if rrSecond := reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"`+pin+`","client_name":"Replay"}`, ""); rrSecond.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after single-use window closed, got %d", rrSecond.Code)
	}
	var pairResp struct {
		OK      bool   `json:"ok"`
		Token   string `json:"token"`
		TokenID string `json:"token_id"`
	}
	if err := json.Unmarshal(rrPair.Body.Bytes(), &pairResp); err != nil || !pairResp.OK || len(pairResp.Token) != 64 {
		t.Fatalf("unexpected pair response: %s", rrPair.Body.String())
	}

	// 5. Paired token unlocks /api/v1/status (and still NEVER leaks Xiaozhi wsToken!)
	rrStatus := reqLAN(http.MethodGet, "/api/v1/status", "", pairResp.Token)
	if rrStatus.Code != http.StatusOK {
		t.Fatalf("authenticated LAN /api/v1/status failed: %d %s", rrStatus.Code, rrStatus.Body.String())
	}
	if strings.Contains(rrStatus.Body.String(), "SECRET_XIAOZHI") {
		t.Fatalf("CRITICAL: /api/v1/status leaked Xiaozhi wsToken!")
	}

	// 6. Revoke token -> subsequent LAN request fails 401 immediately
	rrRev := reqLAN(http.MethodPost, "/api/v1/auth/revoke", `{"token_id":"`+pairResp.TokenID+`"}`, pairResp.Token)
	if rrRev.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d %s", rrRev.Code, rrRev.Body.String())
	}
	if rrAfter := reqLAN(http.MethodGet, "/api/v1/status", "", pairResp.Token); rrAfter.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token still accepted! got %d", rrAfter.Code)
	}

	// 7. Rate limit protects against brute-force PIN guessing (5 failures -> 429)
	pin2, _ := auth.OpenPairingWindow(3 * 60 * 1e9)
	for i := 0; i < 4; i++ { // already had 1 failure above -> 5 total
		_ = reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"999999"}`, "")
	}
	if rrRL := reqLAN(http.MethodPost, "/api/v1/auth/pair", `{"pin":"`+pin2+`"}`, ""); rrRL.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limit after 5 failed PIN attempts, got %d", rrRL.Code)
	}
}

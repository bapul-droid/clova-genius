package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// captureStdout runs fn with os.Stdout redirected to a pipe and returns what it
// printed. The Device Plane log lines are the only thing under test, so the
// test asserts on the bytes a user would actually see in /tmp/xiaozhi-live.log.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestRedactURLKeepsOnlySchemeHostPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"wss://plane.example/device/ws?token=SECRET", "wss://plane.example/device/ws"},
		{"wss://plane.example/device/ws?token=S#frag", "wss://plane.example/device/ws"},
		{"wss://user:pw@plane.example/device/ws", "wss://plane.example/device/ws"},
		{"wss://plane.example/device/ws", "wss://plane.example/device/ws"},
		{"", ""},
		{"not a url", "(device plane url)"},
	}
	for _, c := range cases {
		if got := redactURL(c.in); got != c.want {
			t.Errorf("redactURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestScrubSecretsMasksTokenEverywhereItCanAppear(t *testing.T) {
	raw := "wss://plane.example/device/ws?token=QUERYSECRET"
	safe := redactURL(raw)
	token := "BEARERSECRET"

	cases := []string{
		`dial "` + raw + `": connection refused`,
		`parse "` + raw + `": invalid URL escape`,
		"send hello: " + token + " rejected",
		"bad handshake from ?token=QUERYSECRET",
	}
	for _, in := range cases {
		got := scrubSecrets(in, raw, safe, token)
		for _, secret := range []string{"QUERYSECRET", token, raw} {
			if strings.Contains(got, secret) {
				t.Errorf("scrubSecrets leaked %q in %q", secret, got)
			}
		}
	}
}

// A configured token travels as an Authorization header, the legacy query token
// is still dialed as given, and neither reaches the log.
func TestDevicePlaneSendsBearerHeaderAndRedactsLog(t *testing.T) {
	var gotAuth, gotQuery, gotPath, gotDeviceID string
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		gotPath = r.URL.Path
		gotDeviceID = r.Header.Get("Device-Id")
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Close()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/device/ws?token=LEGACYTOKEN"
	t.Setenv("CLOVA_DEVICE_PLANE_WS_URL", wsURL)
	t.Setenv("GENIUS_DEVICE_WS_URL", "")
	t.Setenv("CLOVA_DEVICE_PLANE_TOKEN", "BEARERTOKEN")
	t.Setenv("GENIUS_DEVICE_TOKEN", "")
	t.Setenv("CLOVA_DEVICE_NAME", "")

	g := NewGeniusPlaneClient(&ClovaApp{deviceID: "AA:BB:CC:DD:EE:FF"}, nil)
	if !g.Enabled() {
		t.Fatal("a configured URL must enable Device Plane")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := captureStdout(t, func() { _ = g.connectAndServe(ctx) })

	if gotAuth != "Bearer BEARERTOKEN" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer BEARERTOKEN")
	}
	if gotQuery != "token=LEGACYTOKEN" {
		t.Errorf("legacy query token was dropped: RawQuery = %q", gotQuery)
	}
	if gotPath != "/device/ws" {
		t.Errorf("path = %q, want /device/ws", gotPath)
	}
	if gotDeviceID != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("Device-Id = %q", gotDeviceID)
	}

	if !strings.Contains(out, "[GENIUS] Terhubung ke Device Plane (") {
		t.Errorf("success line missing from output: %q", out)
	}
	for _, secret := range []string{"LEGACYTOKEN", "BEARERTOKEN", "?"} {
		if strings.Contains(out, secret) {
			t.Errorf("log leaked %q: %q", secret, out)
		}
	}
}

// No token configured: no Authorization header, and the legacy query token is
// still sent — the pre-existing deployment keeps working unchanged.
func TestDevicePlaneWithoutTokenSendsNoAuthHeader(t *testing.T) {
	var gotAuth, gotQuery string
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Close()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/device/ws?token=LEGACYONLY"
	t.Setenv("CLOVA_DEVICE_PLANE_WS_URL", wsURL)
	t.Setenv("GENIUS_DEVICE_WS_URL", "")
	t.Setenv("CLOVA_DEVICE_PLANE_TOKEN", "")
	t.Setenv("GENIUS_DEVICE_TOKEN", "")

	g := NewGeniusPlaneClient(&ClovaApp{deviceID: "aa:bb:cc:dd:ee:ff"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := captureStdout(t, func() { _ = g.connectAndServe(ctx) })

	if gotAuth != "" {
		t.Errorf("Authorization must be absent without a token, got %q", gotAuth)
	}
	if gotQuery != "token=LEGACYONLY" {
		t.Errorf("legacy query token was dropped: RawQuery = %q", gotQuery)
	}
	if strings.Contains(out, "LEGACYONLY") {
		t.Errorf("log leaked the legacy token: %q", out)
	}
}

// Device Plane stays off unless a URL is configured; a token alone is not a URL.
func TestDevicePlaneDisabledByDefault(t *testing.T) {
	t.Setenv("CLOVA_DEVICE_PLANE_WS_URL", "")
	t.Setenv("GENIUS_DEVICE_WS_URL", "")
	t.Setenv("CLOVA_DEVICE_PLANE_TOKEN", "SOMETOKEN")
	g := NewGeniusPlaneClient(&ClovaApp{}, &ClovaConfig{DevicePlaneToken: "CFGTOKEN"})
	if g.Enabled() {
		t.Fatal("a token without a URL must leave Device Plane disabled")
	}
	if g.token != "SOMETOKEN" {
		t.Errorf("env token should win over config, got %q", g.token)
	}
}

// The reconnect line is the other place a URL could escape. A refused dial must
// print a redacted line, not the token-bearing URL.
func TestRunLoopLogHidesTokenOnDialFailure(t *testing.T) {
	t.Setenv("CLOVA_DEVICE_PLANE_WS_URL", "ws://127.0.0.1:1/device/ws?token=FAILSECRET")
	t.Setenv("GENIUS_DEVICE_WS_URL", "")
	t.Setenv("CLOVA_DEVICE_PLANE_TOKEN", "FAILBEARER")

	g := NewGeniusPlaneClient(&ClovaApp{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	out := captureStdout(t, func() { g.runLoop(ctx) })

	if !strings.Contains(out, "Device Plane terputus") {
		t.Errorf("reconnect line missing from output: %q", out)
	}
	for _, secret := range []string{"FAILSECRET", "FAILBEARER"} {
		if strings.Contains(out, secret) {
			t.Errorf("reconnect log leaked %q: %q", secret, out)
		}
	}
}

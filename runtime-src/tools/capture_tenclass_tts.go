package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type OTAResp struct {
	WebSocket struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"websocket"`
}

func readTrim(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func getWS() (string, string, string, string, error) {
	devID := strings.ToLower(readTrim("/etc/xiaozhi/device_id"))
	cliID := readTrim("/etc/xiaozhi/client-id")
	if cliID == "" {
		cliID = readTrim("/etc/xiaozhi-client-id")
	}
	serial := "CLOVA-" + strings.ToUpper(strings.ReplaceAll(devID, ":", ""))
	payload := map[string]any{
		"version":         2,
		"mac_address":     devID,
		"uuid":            cliID,
		"serial_number":   serial,
		"chip_model_name": "a113x",
		"application":     map[string]any{"name": "clova-on", "version": "1.6.0"},
		"board":           map[string]any{"type": "clova-on", "name": "clova-on", "mac": devID},
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "https://api.tenclass.net/xiaozhi/ota/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Device-Id", devID)
	req.Header.Set("Client-Id", cliID)
	req.Header.Set("Serial-Number", serial)
	req.Header.Set("User-Agent", "clova-on-a113x/1.6.0")
	req.Header.Set("Activation-Version", "1")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", "", "", "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var ota OTAResp
	if err := json.Unmarshal(raw, &ota); err != nil {
		return "", "", "", "", err
	}
	if ota.WebSocket.URL == "" {
		ota.WebSocket.URL = "wss://api.tenclass.net/xiaozhi/v1/"
	}
	return ota.WebSocket.URL, ota.WebSocket.Token, devID, cliID, nil
}

func main() {
	prompt := flag.String("prompt", "", "Text prompt for Tenclass agent TTS")
	outPath := flag.String("out", "/tmp/captured_tts.raw", "Output 48kHz stereo S16_LE PCM path")
	flag.Parse()
	if *prompt == "" {
		fmt.Fprintln(os.Stderr, "missing -prompt")
		os.Exit(1)
	}

	wsURL, tok, devID, cliID, err := getWS()
	if err != nil {
		fmt.Fprintf(os.Stderr, "OTA error: %v\n", err)
		os.Exit(1)
	}

	hdr := http.Header{}
	if tok != "" {
		hdr.Set("Authorization", "Bearer "+tok)
	}
	hdr.Set("Protocol-Version", "1")
	hdr.Set("Device-Id", devID)
	hdr.Set("Client-Id", cliID)

	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 8 * time.Second}).Dial(wsURL, hdr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "WS dial error: %v\n", err)
		os.Exit(1)
	}
	defer conn.Close()

	_ = conn.WriteJSON(map[string]any{
		"type": "hello", "version": 1, "transport": "websocket",
		"audio_params": map[string]any{"format": "opus", "sample_rate": 16000, "channels": 1, "frame_duration": 60},
	})

	var sid string
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	for {
		mt, raw, err := conn.ReadMessage()
		if err != nil {
			fmt.Fprintf(os.Stderr, "hello read err: %v\n", err)
			os.Exit(1)
		}
		if mt == websocket.TextMessage {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m["type"] == "hello" {
				sid, _ = m["session_id"].(string)
				break
			}
		}
	}

	_ = conn.WriteJSON(map[string]any{
		"type": "listen", "session_id": sid, "state": "detect", "text": *prompt,
	})
	fmt.Printf("SENT detect (sid_len=%d)\n", len(sid))

	var opusStream bytes.Buffer
	frames := 0
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	for {
		mt, raw, err := conn.ReadMessage()
		if err != nil {
			fmt.Fprintf(os.Stderr, "read err: %v\n", err)
			break
		}
		if mt == websocket.BinaryMessage {
			var lh [2]byte
			binary.LittleEndian.PutUint16(lh[:], uint16(len(raw)))
			opusStream.Write(lh[:])
			opusStream.Write(raw)
			frames++
			continue
		}
		fmt.Printf("RX_JSON: %s\n", string(raw))
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m["type"] == "tts" {
			st, _ := m["state"].(string)
			if st == "sentence_start" {
				txt, _ := m["text"].(string)
				fmt.Printf("TTS_TEXT: %s\n", txt)
			} else if st == "stop" {
				fmt.Printf("TTS_STOP: frames=%d\n", frames)
				break
			}
		}
	}
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))

	if frames == 0 {
		fmt.Fprintln(os.Stderr, "no audio frames received")
		os.Exit(1)
	}

	cmd := exec.Command("/usr/bin/opus2pcm")
	cmd.Stdin = bytes.NewReader(opusStream.Bytes())
	pcm, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "opus2pcm err: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, pcm, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "write err: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("WROTE: %s (%d bytes, %.2fs)\n", *outPath, len(pcm), float64(len(pcm))/(48000*4))
}

package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The portal writes the chosen OTA server here. It is deliberately a separate
// file so that /etc/xiaozhi/config.json — which holds the Genius MCP and Device
// Plane settings — is never rewritten by Wi-Fi provisioning.
const serverConfigPath = "/etc/xiaozhi/server.json"

const maxServerURLLength = 200

type serverConfig struct {
	OTAURL string `json:"ota_url"`
}

// readServerConfig returns the stored OTA endpoint, or "" when the device
// should keep using the built-in default.
func readServerConfig() string {
	return readServerConfigAt(serverConfigPath)
}

func readServerConfigAt(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var parsed serverConfig
	if json.Unmarshal(data, &parsed) != nil {
		return ""
	}
	normalized, err := normalizeServerURL(parsed.OTAURL)
	if err != nil {
		return ""
	}
	return normalized
}

// normalizeServerURL accepts an empty value (meaning "use the built-in
// default") or an http(s) URL for the Xiaozhi OTA endpoint. Plain http is
// limited to private, loopback and link-local hosts so an activation token is
// never sent in the clear across the internet.
func normalizeServerURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if len(value) > maxServerURLLength {
		return "", errors.New("alamat terlalu panjang")
	}
	if strings.IndexFunc(value, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "", errors.New("alamat memuat karakter yang tidak diizinkan")
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", errors.New("alamat tidak dapat dibaca")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("alamat harus diawali http:// atau https://")
	}
	if parsed.Host == "" || parsed.User != nil {
		return "", errors.New("alamat harus memuat nama host tanpa sandi")
	}
	if parsed.Fragment != "" {
		return "", errors.New("alamat tidak boleh memuat tanda #")
	}
	host := parsed.Hostname()
	if host == "" {
		return "", errors.New("nama host tidak valid")
	}
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", errors.New("nomor port tidak valid")
		}
	}
	if parsed.Scheme == "http" && !localHost(host) {
		return "", errors.New("http:// hanya untuk server di jaringan lokal, gunakan https://")
	}
	return parsed.String(), nil
}

func localHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// writeServerConfig persists the endpoint, or removes the file so the client
// falls back to the built-in default. An empty URL therefore means "reset".
func writeServerConfig(raw string) error {
	return writeServerConfigAt(serverConfigPath, raw)
}

func writeServerConfigAt(path, raw string) error {
	value, err := normalizeServerURL(raw)
	if err != nil {
		return err
	}
	if value == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(serverConfig{OTAURL: value})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), 0600)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".server-*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	// The rename only reaches the flash once the directory entry is synced.
	// Without this a power cut right after saving can bring the device back
	// without the setting it just confirmed to the user. Errors are ignored:
	// not every filesystem supports fsync on a directory, and the caller
	// verifies the stored value by reading it back anyway.
	if handle, err := os.Open(dir); err == nil {
		_ = handle.Sync()
		_ = handle.Close()
	}
	return nil
}

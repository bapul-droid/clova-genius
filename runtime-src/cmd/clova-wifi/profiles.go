package main

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

type profile struct {
	SSID string
	PSK  string
}

const maxProfiles = 8

func encodeProfile(c credentials) profile {
	p := profile{SSID: hex.EncodeToString([]byte(c.SSID))}
	if !c.Open {
		p.PSK = hex.EncodeToString(pbkdf2.Key([]byte(c.Password), []byte(c.SSID), 4096, 32, sha1.New))
	}
	return p
}

func readProfiles(path string) ([]profile, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var profiles []profile
	if json.Unmarshal(data, &profiles) != nil || len(profiles) > maxProfiles {
		return nil, errors.New("invalid saved Wi-Fi profile file")
	}
	for _, p := range profiles {
		ssid, ssidErr := hex.DecodeString(p.SSID)
		psk, pskErr := hex.DecodeString(p.PSK)
		if ssidErr != nil || len(ssid) < 1 || len(ssid) > 32 || pskErr != nil || (len(psk) != 0 && len(psk) != 32) {
			return nil, errors.New("invalid saved Wi-Fi profile")
		}
	}
	return profiles, nil
}

func saveProfile(path string, old []profile, next profile) ([]profile, error) {
	result := []profile{next}
	for _, p := range old {
		if p.SSID != next.SSID {
			result = append(result, p)
		}
	}
	if len(result) > maxProfiles {
		return nil, errors.New("Wi-Fi profile storage is full")
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if err := storeAtomic(path, data); err != nil {
		return nil, err
	}
	return result, nil
}

func storeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".wifi-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeSupplicant(w io.Writer, legacy []byte, control string, saved []profile) error {
	var body strings.Builder
	fmt.Fprintf(&body, "ctrl_interface=%s\nupdate_config=0\n", control)
	// Retain the legacy file and its network blocks. Runtime-only globals belong to the manager.
	for _, line := range strings.Split(string(legacy), "\n") {
		key, _, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch strings.TrimSpace(key) {
		case "ctrl_interface", "ctrl_interface_group", "update_config":
			continue
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	for i, p := range saved {
		fmt.Fprintf(&body, "network={\nssid=%s\nscan_ssid=1\npriority=%d\n", p.SSID, len(saved)-i)
		if p.PSK == "" {
			body.WriteString("key_mgmt=NONE\n")
		} else {
			// key_mgmt=WPA-PSK with no proto or pairwise restriction is the
			// combination the vendor profile uses and that is proven on this
			// device; forcing proto=RSN/pairwise=CCMP only narrowed the set of
			// networks the wizard could join.
			fmt.Fprintf(&body, "key_mgmt=WPA-PSK\npsk=%s\n", p.PSK)
		}
		body.WriteString("}\n")
	}
	_, err := io.WriteString(w, body.String())
	return err
}

package main

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
)

// The portal writes the chosen wake word here. Like server.json it is a
// separate file so /etc/xiaozhi/config.json — Genius MCP and Device Plane — is
// never rewritten by Wi-Fi provisioning.
const wakeWordConfigPath = "/etc/xiaozhi/wakeword.json"

// wakeWordModels is the single source of truth for what the portal offers and
// for what the client will accept. Every entry must have a microWakeWord model
// in /opt/mww/model that the existing kws_stdin engine can load; the client
// falls back to the default when the file is missing, so adding an entry here
// without shipping its .tflite is harmless but pointless.
//
// Phrase is what the user actually says, which is not always the preset name.
var wakeWordModels = []struct {
	Name   string
	Label  string
	Phrase string
}{
	{Name: "alexa", Label: "Alexa", Phrase: "Alexa"},
	{Name: "jarvis", Label: "Jarvis", Phrase: "Hey Jarvis"},
}

const defaultWakeWord = "alexa"

type wakeWordConfig struct {
	WakeWord string `json:"wake_word"`
}

// readWakeWordConfig returns the stored wake word, or "" when the device
// should keep using the built-in default.
func readWakeWordConfig() string {
	return readWakeWordConfigAt(wakeWordConfigPath)
}

func readWakeWordConfigAt(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var parsed wakeWordConfig
	if json.Unmarshal(data, &parsed) != nil {
		return ""
	}
	normalized, err := normalizeWakeWord(parsed.WakeWord)
	if err != nil {
		return ""
	}
	return normalized
}

// effectiveWakeWord names the model that will actually be loaded. The default
// is stored as the absence of the file, so "" and "alexa" denote the same
// model; every place that compares or displays a wake word goes through here,
// otherwise "alexa" against a stored "" looks like a mismatch — which is how
// switching back to the default ended up reported as a failed save.
func effectiveWakeWord(name string) string {
	if name == "" {
		return defaultWakeWord
	}
	return name
}

// normalizeWakeWord accepts an empty value (meaning "use the default") or one
// of the models the portal offers.
func normalizeWakeWord(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "", nil
	}
	for _, model := range wakeWordModels {
		if value == model.Name {
			return model.Name, nil
		}
	}
	return "", errors.New("wake word tidak dikenal")
}

func wakeWordLabel(name string) string {
	for _, model := range wakeWordModels {
		if name == model.Name {
			return model.Label
		}
	}
	return "Alexa"
}

// wakeWordPhrase is what the user says out loud, which is not always the preset
// name: the "Jarvis" preset listens for "Hey Jarvis".
func wakeWordPhrase(name string) string {
	for _, model := range wakeWordModels {
		if name == model.Name {
			return model.Phrase
		}
	}
	return "Alexa"
}

// writeWakeWordConfig persists the choice, or removes the file so the client
// falls back to the default. Empty therefore means "reset to Alexa".
func writeWakeWordConfig(raw string) error {
	return writeWakeWordConfigAt(wakeWordConfigPath, raw)
}

func writeWakeWordConfigAt(path, raw string) error {
	value, err := normalizeWakeWord(raw)
	if err != nil {
		return err
	}
	if value == "" || value == defaultWakeWord {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(wakeWordConfig{WakeWord: value})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), 0600)
}

// wakeWordOptions returns the offered models in a stable order.
func wakeWordOptions() []string {
	names := make([]string, 0, len(wakeWordModels))
	for _, model := range wakeWordModels {
		names = append(names, model.Name)
	}
	sort.Strings(names)
	return names
}

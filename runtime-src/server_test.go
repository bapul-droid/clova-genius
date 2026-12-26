package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChosenServerURLMustBeSafeToUse(t *testing.T) {
	// The provisioning portal writes /etc/xiaozhi/server.json, so the client
	// re-checks it before pointing the OTA client at it.
	usable := []string{
		"https://api.tenclass.net/xiaozhi/ota/",
		"https://xiaozhi.example.com/ota",
		"http://192.168.1.100:8003/xiaozhi/ota/",
		"http://10.0.0.5/ota",
		"http://127.0.0.1:8989/xiaozhi/ota/",
		"http://localhost:8989/xiaozhi/ota/",
	}
	for _, value := range usable {
		if !validServerURL(value) {
			t.Fatalf("validServerURL(%q) refused a usable endpoint", value)
		}
	}
	// Plain http to a public host would send the activation token in the clear.
	unusable := []string{
		"",
		"   ",
		"api.tenclass.net/xiaozhi/ota/",
		"ftp://api.tenclass.net/xiaozhi/ota/",
		"ws://api.tenclass.net/xiaozhi/ota/",
		"https://",
		"https://user:secret@api.tenclass.net/ota",
		"http://api.tenclass.net/xiaozhi/ota/",
		"http://xiaozhi.example.com/ota",
		"https://api.tenclass.net/o ta",
		"https://" + strings.Repeat("a", 250) + ".example.com/ota",
	}
	for _, value := range unusable {
		if validServerURL(value) {
			t.Fatalf("validServerURL(%q) accepted an unsafe endpoint", value)
		}
	}
}

// writeModel lays down a model file and its manifest so resolveWakeWordSpec can
// see it.
func writeModel(t *testing.T, dir, name, manifest string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".tflite"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if manifest != "" {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWakeWordSelectionUsesOneModelAtATime(t *testing.T) {
	dir := t.TempDir()
	writeModel(t, dir, "alexa", `{"type":"micro","version":2,"micro":{"probability_cutoff":0.9,"sliding_window_size":5}}`)
	writeModel(t, dir, "jarvis", `{"type":"micro","version":2,"micro":{"probability_cutoff":0.97,"sliding_window_size":5}}`)

	previous := mwwModelDir
	mwwModelDir = dir
	defer func() { mwwModelDir = previous }()

	cases := []struct {
		requested string
		model     string
		cutoff    float64
		fallback  bool
	}{
		{"", "alexa", 0.9, false},
		{"alexa", "alexa", 0.9, false},
		{"Alexa", "alexa", 0.9, false},
		{"jarvis", "jarvis", 0.97, false},
		{"  JARVIS  ", "jarvis", 0.97, false},
		// A model that is not shipped must never be silently accepted.
		{"jason", "alexa", 0.9, true},
		{"clova", "alexa", 0.9, true},
	}
	for _, c := range cases {
		spec := resolveWakeWordSpec(&ClovaConfig{WakeWord: c.requested})
		if spec.Name != c.model {
			t.Fatalf("wake word %q resolved to %q, want %q", c.requested, spec.Name, c.model)
		}
		if spec.ModelPath != filepath.Join(dir, c.model+".tflite") {
			t.Fatalf("wake word %q used model %q", c.requested, spec.ModelPath)
		}
		if spec.Cutoff != c.cutoff {
			t.Fatalf("wake word %q used cutoff %.2f, want %.2f", c.requested, spec.Cutoff, c.cutoff)
		}
		if spec.FellBack != c.fallback {
			t.Fatalf("wake word %q fallback=%t, want %t", c.requested, spec.FellBack, c.fallback)
		}
		// Exactly one model is handed to the engine, so only one is resident.
		if strings.Count(spec.ModelPath, ".tflite") != 1 {
			t.Fatalf("wake word %q selected more than one model: %q", c.requested, spec.ModelPath)
		}
	}
}

func TestWakeWordNameIsOnlyAcceptedWhenShipped(t *testing.T) {
	for _, ok := range []string{"alexa", "Alexa", " jarvis ", "JARVIS"} {
		if normalizeWakeWordName(ok) == "" {
			t.Fatalf("normalizeWakeWordName(%q) rejected a shipped model", ok)
		}
	}
	// Anything else leaves the default in place rather than loading nothing.
	for _, bad := range []string{"", "   ", "jason", "clova", "nara", "alexa;jarvis"} {
		if got := normalizeWakeWordName(bad); got != "" {
			t.Fatalf("normalizeWakeWordName(%q) accepted %q", bad, got)
		}
	}
}

func TestBannerReportsTheVersionOfTheImageThatWasCut(t *testing.T) {
	dir := t.TempDir()
	previous := clovaReleasePath
	defer func() { clovaReleasePath = previous }()

	clovaReleasePath = filepath.Join(dir, "clova-release")

	// A device whose release file is missing must still print something usable
	// rather than an empty version.
	if got := clovaVersion(); got != compiledInClovaVersion {
		t.Fatalf("missing release file gave %q, want %q", got, compiledInClovaVersion)
	}

	// The builder writes these lines; only CLOVA_VERSION matters here.
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(clovaReleasePath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CLOVA_EDITION=\"Clova Xiaozhi Edition\"\nCLOVA_VERSION=\"1.1.0\"\nCLOVA_DEFAULT_BACKEND=\"https://api.tenclass.net/xiaozhi/ota/\"\n")
	if got := clovaVersion(); got != "1.1.0" {
		t.Fatalf("banner would read v%s, want v1.1.0", got)
	}

	// A malformed or keyless file falls back instead of printing nothing.
	for _, body := range []string{
		"CLOVA_EDITION=\"Clova Xiaozhi Edition\"\n",
		"CLOVA_VERSION=\n",
		"CLOVA_VERSION=\"\"\n",
	} {
		write(body)
		if got := clovaVersion(); got != compiledInClovaVersion {
			t.Fatalf("release file %q gave %q, want the fallback %q", body, got, compiledInClovaVersion)
		}
	}

	// The compiled-in fallback must track the edition the package advertises.
	if compiledInClovaVersion != "1.5.1-public" {
		t.Fatalf("compiledInClovaVersion is %q, but this candidate is 1.5.1-public", compiledInClovaVersion)
	}
}

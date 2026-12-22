package main

import (
	"testing"
)

func TestRC81WebIntelDefaultOff(t *testing.T) {
	t.Setenv("CLOVA_WEB_INTEL_ENABLED", "")
	app := &ClovaApp{
		webIntel: newWebIntelAdapter(&ClovaConfig{}),
	}
	for _, tool := range app.deviceMCPTools() {
		name, _ := tool["name"].(string)
		if len(name) >= 9 && name[:9] == "self.web." {
			t.Fatalf("RC8.1 Public must NOT expose Web Intelligence tool %q when web_intel_enabled is unset (default OFF)", name)
		}
	}
	res := app.executeDeviceMCPTool("self.web.search", map[string]any{"query": "test"})
	if ok, _ := res["ok"].(bool); ok {
		t.Fatalf("expected disabled web tool call to fail, got: %v", res)
	}
	if code, _ := res["error_code"].(string); code != "WEB_INTEL_DISABLED" {
		t.Fatalf("expected error_code=WEB_INTEL_DISABLED, got: %v", res)
	}
}

func TestRC81WebIntelOptInExposesTools(t *testing.T) {
	t.Setenv("CLOVA_WEB_INTEL_ENABLED", "")
	enabled := true
	app := &ClovaApp{
		webIntel: newWebIntelAdapter(&ClovaConfig{WebIntelEnabled: &enabled}),
	}
	found := map[string]bool{}
	for _, tool := range app.deviceMCPTools() {
		if name, ok := tool["name"].(string); ok {
			found[name] = true
		}
	}
	for _, want := range []string{"self.web.read", "self.web.search"} {
		if !found[want] {
			t.Fatalf("expected %q when web_intel_enabled=true", want)
		}
	}
}

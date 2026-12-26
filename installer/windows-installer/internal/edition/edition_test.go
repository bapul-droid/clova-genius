package edition

import (
	"strings"
	"testing"
)

func TestEditionNameMatchesPackage(t *testing.T) {
	if !strings.Contains(Name, "Clova Genius v1.5.1 New Year Edition — Genius Voice Fola") {
		t.Fatalf("display name does not name this release: %q", Name)
	}
	if !strings.Contains(Name, Version) {
		t.Fatalf("display name %q does not carry version %q", Name, Version)
	}
	for _, old := range []string{"RC1", "RC2", "RC3", "RC4", "RC5 ", "RC5)", "RC5.1", "RC5.2", "RC5.3", "RC5.4 ", "RC5.4)", "RC6", "RC7 ", "RC7.1", "RC7.2", "Stage 7", "v1.3.0", "v1.3.1", "v1.4.0", "v1.5.0"} {
		if strings.Contains(Name, old) {
			t.Fatalf("display name still claims %q: %q", old, Name)
		}
	}
}

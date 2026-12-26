package sshflash

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateCABundlePEMRealHybridBundle(t *testing.T) {
	p := filepath.Join("..", "..", "..", "firmware", "hybrid-stage7", "ca-certificates.crt")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("failed reading hybrid ca-certificates.crt: %v", err)
	}
	ref := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	audit, err := ValidateCABundlePEM(b, ref)
	if err != nil {
		t.Fatalf("ValidateCABundlePEM failed: %v", err)
	}
	if !audit.HasISRGX1 || !audit.HasISRGX2 {
		t.Fatalf("expected both ISRG Root X1 and X2, got X1=%v X2=%v", audit.HasISRGX1, audit.HasISRGX2)
	}
	if audit.ValidCerts < 50 {
		t.Fatalf("expected >=50 valid certs, got %d (total=%d expired=%d)", audit.ValidCerts, audit.TotalCerts, audit.ExpiredCerts)
	}
	if NeedsCABundleUpdate(b, ref) {
		t.Fatalf("up-to-date CA bundle with ISRG X1/X2 must not require update")
	}
	t.Logf("CA audit PASS: total=%d valid=%d expired=%d ISRG_X1=%v ISRG_X2=%v sha256=%s",
		audit.TotalCerts, audit.ValidCerts, audit.ExpiredCerts, audit.HasISRGX1, audit.HasISRGX2, audit.SHA256)
}

func TestNeedsCABundleUpdateDetectsLegacyAndRejectsPrivateKey(t *testing.T) {
	ref := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	if !NeedsCABundleUpdate(nil, ref) {
		t.Fatalf("nil bundle must require update")
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	var legacyPEM []byte
	for i := 0; i < 12; i++ {
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(int64(i + 1)),
			Subject:               pkix.Name{CommonName: "Legacy Root CA"},
			NotBefore:             ref.Add(-24 * time.Hour),
			NotAfter:              ref.Add(365 * 24 * time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatalf("create cert: %v", err)
		}
		legacyPEM = append(legacyPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	audit, err := ValidateCABundlePEM(legacyPEM, ref)
	if err != nil {
		t.Fatalf("legacy bundle should parse cleanly: %v", err)
	}
	if audit.HasISRGX1 || audit.HasISRGX2 {
		t.Fatalf("legacy bundle must not claim ISRG X1/X2")
	}
	if !NeedsCABundleUpdate(legacyPEM, ref) {
		t.Fatalf("legacy bundle missing ISRG X1/X2 MUST trigger NeedsCABundleUpdate")
	}

	leaked := append(append([]byte(nil), legacyPEM...), []byte("\n-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")...)
	if _, err := ValidateCABundlePEM(leaked, ref); err == nil {
		t.Fatalf("expected error when bundle contains PRIVATE KEY")
	}
}

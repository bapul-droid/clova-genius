package sshflash

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

const hybridOptionalCABundleDest = "etc/ssl/certs/ca-certificates.crt"

// CABundleAudit summarizes the cryptographic health of a PEM CA trust store.
type CABundleAudit struct {
	TotalCerts   int
	ValidCerts   int
	ExpiredCerts int
	HasISRGX1    bool
	HasISRGX2    bool
	SHA256       string
}

// ValidateCABundlePEM parses and audits a PEM CA certificate bundle.
// It rejects empty bundles, embedded private keys, or bundles with fewer than 10 valid X.509 roots.
func ValidateCABundlePEM(pemData []byte, refTime time.Time) (*CABundleAudit, error) {
	if len(bytes.TrimSpace(pemData)) == 0 {
		return nil, fmt.Errorf("CA-BUNDLE kosong")
	}
	if bytes.Contains(pemData, []byte("PRIVATE KEY-----")) {
		return nil, fmt.Errorf("CA-BUNDLE tidak boleh memuat private key")
	}
	if refTime.IsZero() {
		refTime = time.Now().UTC()
	}

	audit := &CABundleAudit{SHA256: digest121(pemData)}
	rest := pemData
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			continue
		}
		audit.TotalCerts++
		if refTime.After(cert.NotAfter) {
			audit.ExpiredCerts++
		} else {
			audit.ValidCerts++
		}
		cn := strings.TrimSpace(cert.Subject.CommonName)
		switch cn {
		case "ISRG Root X1":
			if !refTime.After(cert.NotAfter) {
				audit.HasISRGX1 = true
			}
		case "ISRG Root X2":
			if !refTime.After(cert.NotAfter) {
				audit.HasISRGX2 = true
			}
		}
	}
	if audit.TotalCerts < 10 || audit.ValidCerts < 10 {
		return nil, fmt.Errorf("CA-BUNDLE tidak valid: hanya %d/%d sertifikat aktif", audit.ValidCerts, audit.TotalCerts)
	}
	return audit, nil
}

// NeedsCABundleUpdate returns true when an existing device CA bundle is missing, corrupt,
// or lacks active Let's Encrypt ISRG Root X1 / X2 certificates (e.g. 2017-era stock/RC6 bases).
func NeedsCABundleUpdate(existingPEM []byte, refTime time.Time) bool {
	audit, err := ValidateCABundlePEM(existingPEM, refTime)
	if err != nil {
		return true
	}
	return !audit.HasISRGX1 || !audit.HasISRGX2
}

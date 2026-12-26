package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	lanTLSListenAddr      = "0.0.0.0:18443"
	lanTLSPort            = 18443
	defaultTLSDirNAND     = "/etc/xiaozhi"
	defaultTLSDirRAM      = "/tmp/clova-mini-media-lab"
	tlsCertFileName       = "local-api-tls.crt"
	tlsKeyFileName        = "local-api-tls.key"
)

type LocalAPITLS struct {
	CertPath   string
	KeyPath    string
	SHA256Hex  string
	TLSConfig  *tls.Config
	DeviceID   string
}

func resolveTLSDir() string {
	if p := strings.TrimSpace(os.Getenv("CLOVA_TLS_DIR")); p != "" {
		if !labRAMOnly || strings.HasPrefix(p, "/tmp/") {
			return p
		}
	}
	if labRAMOnly {
		return defaultTLSDirRAM
	}
	return defaultTLSDirNAND
}

func collectLocalIPs() []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1")}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				ips = append(ips, ipn.IP.To4())
			}
		}
	}
	return ips
}

// LoadOrCreateLocalAPITLS loads a persisted per-device ECDSA P-256 TLS certificate or generates
// a fresh one once per device. Returns its SHA-256 DER fingerprint for strict Android pinning.
func LoadOrCreateLocalAPITLS(dir, deviceID string) (*LocalAPITLS, error) {
	certPath := filepath.Join(dir, tlsCertFileName)
	keyPath := filepath.Join(dir, tlsKeyFileName)

	if certPEM, err := os.ReadFile(certPath); err == nil {
		if keyPEM, kerr := os.ReadFile(keyPath); kerr == nil {
			if pair, perr := tls.X509KeyPair(certPEM, keyPEM); perr == nil && len(pair.Certificate) > 0 {
				if parsed, xerr := x509.ParseCertificate(pair.Certificate[0]); xerr == nil {
					if time.Now().Before(parsed.NotAfter.Add(-24 * time.Hour)) {
						sum := sha256.Sum256(pair.Certificate[0])
						fp := hex.EncodeToString(sum[:])
						return &LocalAPITLS{
							CertPath:  certPath,
							KeyPath:   keyPath,
							SHA256Hex: fp,
							DeviceID:  deviceID,
							TLSConfig: &tls.Config{
								MinVersion:   tls.VersionTLS12,
								Certificates: []tls.Certificate{pair},
							},
						}, nil
					}
				}
			}
		}
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("gagal generate ECDSA P-256 key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		serial = big.NewInt(time.Now().UnixNano())
	}
	now := time.Now().Add(-5 * time.Minute)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "Clova ON+",
			Organization: []string{"Clova Genius Local"},
			SerialNumber: deviceID,
		},
		NotBefore:             now,
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"clova.local", "localhost"},
		IPAddresses:           collectLocalIPs(),
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, fmt.Errorf("gagal membuat sertifikat TLS lokal: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if dir != "" {
		if err := writeFileAtomicSync(certPath, certPEM, 0o644); err != nil {
			return nil, err
		}
		if err := writeFileAtomicSync(keyPath, keyPEM, 0o600); err != nil {
			return nil, err
		}
	}

	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(derBytes)
	fp := hex.EncodeToString(sum[:])
	fmt.Printf("[API-TLS] Sertifikat ECDSA P-256 perangkat siap (device_id=%s, sha256=%s...)\n", deviceID, fp[:16])
	return &LocalAPITLS{
		CertPath:  certPath,
		KeyPath:   keyPath,
		SHA256Hex: fp,
		DeviceID:  deviceID,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{pair},
		},
	}, nil
}

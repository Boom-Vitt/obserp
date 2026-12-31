// Package kernel implements the sovereign obserpd HTTP/WebSocket front-door:
// hybrid post-quantum TLS 1.3 listeners, encrypted HttpOnly session cookie
// vaults, per-request CSP nonces, DNS-rebinding/CSRF guards, and a
// tenant-isolated WebSocket notification bus.
package kernel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"strings"
	"time"
)

var (
	// pqPreferredCurves prioritizes hybrid ML-KEM key exchanges (FIPS 203 / Go stdlib
	// crypto/tls) before falling back to classical ECDHE groups for legacy local probes.
	pqPreferredCurves = []tls.CurveID{
		tls.X25519MLKEM768,
		tls.SecP256r1MLKEM768,
		tls.SecP384r1MLKEM1024,
		tls.X25519,
		tls.CurveP256,
	}

	errNoCertificates = errors.New("kernel: at least one TLS certificate is required")
)

// PQServerTLSConfig returns a TLS 1.3-only server configuration that prefers
// hybrid post-quantum ML-KEM key exchange (X25519MLKEM768 first).
func PQServerTLSConfig(certs []tls.Certificate) (*tls.Config, error) {
	if len(certs) == 0 {
		return nil, errNoCertificates
	}
	copied := append([]tls.Certificate(nil), certs...)
	curves := append([]tls.CurveID(nil), pqPreferredCurves...)
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		Certificates:     copied,
		CurvePreferences: curves,
		NextProtos:       []string{"h2", "http/1.1"},
	}, nil
}

// PQClientTLSConfig returns a TLS 1.3-only client configuration preferring hybrid
// post-quantum ML-KEM key exchange against rootCAs.
func PQClientTLSConfig(rootCAs *x509.CertPool, serverName string) *tls.Config {
	curves := append([]tls.CurveID(nil), pqPreferredCurves...)
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		RootCAs:          rootCAs,
		ServerName:       serverName,
		CurvePreferences: curves,
		NextProtos:       []string{"h2", "http/1.1"},
	}
}

// IsPostQuantumCurve reports whether id is a hybrid post-quantum ML-KEM named group.
func IsPostQuantumCurve(id tls.CurveID) bool {
	switch id {
	case tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024:
		return true
	default:
		return false
	}
}

// SelfSignedLoopbackCert generates an ephemeral ECDSA P-256 certificate scoped
// strictly to loopback or caller-supplied SAN hosts for local PQ-TLS listeners.
func SelfSignedLoopbackCert(hosts []string, validFor time.Duration) (tls.Certificate, *x509.CertPool, error) {
	if len(hosts) == 0 {
		hosts = []string{"127.0.0.1", "::1", "localhost"}
	}
	if validFor <= 0 {
		validFor = 24 * time.Hour
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now().Add(-time.Minute).UTC()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "obserpd-local",
		},
		NotBefore:             now,
		NotAfter:              now.Add(validFor),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	for _, raw := range hosts {
		host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "["), "]")
		if host == "" {
			continue
		}
		if ip := net.ParseIP(host); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		return tls.Certificate{}, nil, errors.New("kernel: failed to build loopback CA pool")
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
		Leaf:        leaf,
	}, pool, nil
}

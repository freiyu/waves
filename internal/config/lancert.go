package config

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
	certValidity = 365 * 24 * time.Hour
	certRenewAt  = 30 * 24 * time.Hour // a certificate with less time left is replaced
)

func (d Dirs) LANCert() string { return filepath.Join(d.Config, "lan-cert.pem") }
func (d Dirs) LANKey() string  { return filepath.Join(d.Config, "lan-key.pem") }

// LANCertificate returns the self-signed certificate for host (an IP address), creating it when it is missing,
// expired soon, or made for another address. Both files are mode 0600. Any failure is an error: the caller
// must not serve the LAN without TLS.
func LANCertificate(d Dirs, host string, now time.Time) (tls.Certificate, string, error) {
	if c, err := tls.LoadX509KeyPair(d.LANCert(), d.LANKey()); err == nil && keyFilesPrivate(d) {
		if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil && leaf.VerifyHostname(host) == nil && leaf.NotAfter.After(now.Add(certRenewAt)) && leaf.NotBefore.Before(now) {
			return c, fingerprint(leaf.Raw), nil
		}
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: %q is not an IP address", host)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: make key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: serial: %w", err)
	}
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Waves " + host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(certValidity), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{ip}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: sign: %w", err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: encode key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	if err := WriteSecret(d.LANKey(), keyPEM); err != nil {
		return tls.Certificate{}, "", err
	}
	if err := WriteSecret(d.LANCert(), certPEM); err != nil {
		return tls.Certificate{}, "", err
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("LAN certificate: load: %w", err)
	}
	return c, fingerprint(der), nil
}

// LANFingerprint reads the stored certificate's fingerprint without making anything ("" when there is none).
func LANFingerprint(d Dirs) string {
	b, err := os.ReadFile(d.LANCert())
	if err != nil {
		return ""
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return ""
	}
	return fingerprint(blk.Bytes)
}

// keyFilesPrivate refuses files that group or others can read, like the token files.
func keyFilesPrivate(d Dirs) bool {
	for _, p := range []string{d.LANCert(), d.LANKey()} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm()&0o077 != 0 {
			return false
		}
	}
	return true
}

// fingerprint is the SHA-256 of the DER certificate in the grouped form browsers and phones show.
func fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	x := strings.ToUpper(hex.EncodeToString(h[:]))
	parts := make([]string, 0, 32)
	for i := 0; i < len(x); i += 2 {
		parts = append(parts, x[i:i+2])
	}
	return strings.Join(parts, ":")
}

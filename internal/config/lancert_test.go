package config

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLANCertificateIsPrivateReusedAndRemadeForAnotherAddress(t *testing.T) {
	d := Dirs{Config: t.TempDir()}
	now := time.Now()
	c1, fp1, err := LANCertificate(d, "192.168.1.23", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{d.LANCert(), d.LANKey()} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", p, st, err)
		}
	}
	leaf, _ := x509.ParseCertificate(c1.Certificate[0])
	if leaf.VerifyHostname("192.168.1.23") != nil || leaf.VerifyHostname("192.168.1.24") == nil || len(strings.Split(fp1, ":")) != 32 {
		t.Fatalf("certificate does not name exactly its address: %v %q", leaf.IPAddresses, fp1)
	}
	if _, fp2, _ := LANCertificate(d, "192.168.1.23", now); fp2 != fp1 || LANFingerprint(d) != fp1 {
		t.Fatal("the certificate was not reused")
	}
	if _, fp, _ := LANCertificate(d, "192.168.1.24", now); fp == fp1 {
		t.Fatal("the same certificate was kept for another address")
	}
	_, fp3, _ := LANCertificate(d, "192.168.1.24", now)
	if _, fp4, _ := LANCertificate(d, "192.168.1.24", now.Add(certValidity-time.Hour)); fp4 == fp3 {
		t.Fatal("a certificate about to expire was kept")
	}
}

func TestLANCertificateRefusesReadableKeyAndFailsWithoutFallback(t *testing.T) {
	d := Dirs{Config: t.TempDir()}
	_, fp, _ := LANCertificate(d, "10.0.0.5", time.Now())
	os.Chmod(d.LANKey(), 0o644)
	if _, fp2, err := LANCertificate(d, "10.0.0.5", time.Now()); err != nil || fp2 == fp {
		t.Fatalf("a key readable by others was kept: %v", err)
	}
	if st, _ := os.Stat(d.LANKey()); st.Mode().Perm() != 0o600 {
		t.Fatal("the new key is not private")
	}
	if _, _, err := LANCertificate(d, "not-an-ip", time.Now()); err == nil {
		t.Fatal("a certificate for a name that is not an address")
	}
	gone := Dirs{Config: filepath.Join(t.TempDir(), "missing", "dir")}
	if _, _, err := LANCertificate(gone, "10.0.0.5", time.Now()); err == nil {
		t.Fatal("a certificate was 'made' where nothing can be written")
	}
}

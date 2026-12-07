package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"waves/internal/config"
)

func lanSetup(t *testing.T, on bool, host string) (config.Dirs, *lanListener, error) {
	t.Helper()
	root := t.TempDir()
	d := config.Dirs{Config: filepath.Join(root, "c"), Data: filepath.Join(root, "d"), State: filepath.Join(root, "s")}
	c, db, bus, err := openCore(context.Background(), d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close(); db.Close() })
	if on {
		for k, v := range map[string]string{"lan_access": "1", "lan_host": strconv.Quote(host)} {
			if _, err := db.W.Exec(`INSERT INTO settings(key, value_json, updated_at) VALUES (?,?,'2026-01-01T00:00:00Z')`, k, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	ln, err := prepareLAN(context.Background(), c, d, freePort(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	return d, ln, err
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestNoLANListenerWhenLANAccessIsOff(t *testing.T) {
	_, ln, err := lanSetup(t, false, "")
	if err != nil || ln != nil {
		t.Fatalf("off: %v %v", ln, err)
	}
}

func TestLANAddressNotOnThisComputerLeavesLANOffWithoutError(t *testing.T) {
	_, ln, err := lanSetup(t, true, "10.254.254.254")
	if err != nil || ln != nil {
		t.Fatalf("a missing address must not stop the service or open anything: %v %v", ln, err)
	}
}

// The LAN listener speaks TLS only: a plain HTTP request gets no answer, and the pinned certificate verifies.
func TestLANListenerIsTLSOnly(t *testing.T) {
	d, ln, err := lanSetup(t, true, "127.0.0.1")
	if err != nil || ln == nil {
		t.Fatalf("listener: %v %v", ln, err)
	}
	defer ln.ln.Close()
	if ln.tls.MinVersion < tls.VersionTLS13 || len(ln.tls.Certificates) != 1 {
		t.Fatalf("TLS config: %+v", ln.tls)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }), TLSConfig: ln.tls}
	go srv.ServeTLS(ln.ln, "", "")
	defer srv.Close()
	addr := ln.ln.Addr().String()
	pem, _ := os.ReadFile(d.LANCert())
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	res, err := c.Get("https://" + addr + "/")
	if err != nil {
		t.Fatalf("https with the pinned certificate: %v", err)
	}
	res.Body.Close()
	if r, err := http.Get("http://" + addr + "/"); err == nil {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "HTTPS") {
			t.Fatalf("plain HTTP was answered: %q", b)
		}
	}
	if _, err := (&http.Client{}).Get("https://" + addr + "/"); err == nil {
		t.Fatal("an unpinned self-signed certificate was trusted")
	}
}

// A certificate that cannot be written stops the start. There is no HTTP fallback and no listener left behind.
func TestServiceRefusesToStartWhenTheCertificateCannotBeMade(t *testing.T) {
	root := t.TempDir()
	d := config.Dirs{Config: filepath.Join(root, "c"), Data: filepath.Join(root, "d"), State: filepath.Join(root, "s")}
	c, db, bus, err := openCore(context.Background(), d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	defer db.Close()
	db.W.Exec(`INSERT INTO settings(key, value_json, updated_at) VALUES ('lan_access','1','2026-01-01T00:00:00Z'),('lan_host','"127.0.0.1"','2026-01-01T00:00:00Z')`)
	if err := os.Chmod(d.Config, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d.Config, 0o700)
	if f, err := os.Create(filepath.Join(d.Config, "probe")); err == nil {
		f.Close()
		t.Skip("the directory is writable anyway (running as root)")
	}
	port := freePort(t)
	ln, err := prepareLAN(context.Background(), c, d, port, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || ln != nil || !strings.Contains(err.Error(), "will not start") {
		t.Fatalf("expected a refusal to start: %v %v", ln, err)
	}
	if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err != nil {
		t.Fatalf("something is listening after the refusal: %v", err)
	} else {
		l.Close()
	}
}

func TestQRTextDrawsEveryModuleRow(t *testing.T) {
	rows := []string{"111", "101", "111"}
	out := qrText(rows)
	// 3 rows + quiet zone 2 each side = 7 module rows = 4 text lines.
	if n := strings.Count(out, "\n"); n != 4 {
		t.Fatalf("lines: %d\n%s", n, out)
	}
	if !strings.Contains(out, "\x1b[30;47m") || !strings.Contains(out, "█") {
		t.Fatalf("no colours or modules: %q", out)
	}
}

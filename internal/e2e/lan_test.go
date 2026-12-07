//go:build e2e

package e2e

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"waves/internal/api/contract"
)

// privateAddr finds a private network address of this computer, or skips the test.
func privateAddr(t *testing.T) string {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
			return p.Addr().String()
		}
	}
	t.Skip("this computer has no private network address")
	return ""
}

// lanClient trusts only the certificate Waves made, so a wrong certificate fails the request.
func lanClient(t *testing.T, i *inst) *http.Client {
	t.Helper()
	pem, err := os.ReadFile(filepath.Join(i.cfgDir(), "lan-cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func lanDo(t *testing.T, c *http.Client, method, url, cookie, csrf, host string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, url, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "waves_session", Value: cookie})
		req.Header.Set("X-Waves-CSRF", csrf)
	}
	if host != "" {
		req.Host = host
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

// LAN access on the real binary: turned on with the passphrase, served over TLS only, refuses tokens and other hosts,
// pairs a phone through `waves open --lan`, lists and signs out browsers, and ends them when switched off.
func TestLANAccessOnTheRealBinary(t *testing.T) {
	ip := privateAddr(t)
	i := newInst(t)
	dash := i.dashboard()

	// Off by default: nothing listens on the LAN address.
	if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(i.port)), 300*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("something listens on the LAN address before LAN access was turned on")
	}
	if st, code := dash.call("PATCH", "/settings", map[string]any{"lan_access": true, "lan_host": ip}, nil, nil); st != 403 || code != "stepup_required" {
		t.Fatalf("turning it on without the passphrase: %d %s", st, code)
	}
	var s contract.Settings
	dash.must("PATCH", "/settings", map[string]any{"lan_access": true, "lan_host": ip}, &s, elev(dash.stepUp("")))
	if !s.LANEnabled || s.LANActive || !s.LANRestartRequired {
		t.Fatalf("settings after the change: %+v", s)
	}
	i.stop()
	i.start()

	base := fmt.Sprintf("https://%s:%d", ip, i.port)
	c := lanClient(t, i)
	if res, _ := lanDo(t, c, "GET", base+"/api/v1/health", "", "", "", nil); res.StatusCode != 200 || res.TLS == nil {
		t.Fatalf("health over TLS: %v", res.StatusCode)
	}
	// Plain HTTP to the LAN address: the TLS server turns it away (400) or drops it; it never serves the API.
	if res, err := http.Get(fmt.Sprintf("http://%s:%d/api/v1/health", ip, i.port)); err == nil {
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest || strings.Contains(string(b), "version") {
			t.Fatalf("plain HTTP to the LAN address: %d %s", res.StatusCode, b)
		}
	}
	if _, err := (&http.Client{}).Get(base + "/api/v1/health"); err == nil {
		t.Fatal("a client that does not know the certificate was served")
	}
	if res, b := lanDo(t, c, "GET", base+"/api/v1/health", "", "", "127.0.0.1:"+fmt.Sprint(i.port), nil); res.StatusCode != 421 {
		t.Fatalf("a loopback Host on the LAN listener: %d %s", res.StatusCode, b)
	}
	if res, b := lanDo(t, c, "GET", base+"/api/v1/health", "", "", "evil.example", nil); res.StatusCode != 421 {
		t.Fatalf("a foreign Host on the LAN listener: %d %s", res.StatusCode, b)
	}
	req, _ := http.NewRequest("GET", base+"/api/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+i.op)
	if res, err := c.Do(req); err != nil || res.StatusCode != 403 {
		t.Fatalf("the operator token on the LAN listener: %v %v", res, err)
	}
	if res, _ := lanDo(t, c, "POST", base+"/mcp", "", "", "", map[string]any{}); res.StatusCode != 403 {
		t.Fatalf("/mcp on the LAN listener: %d", res.StatusCode)
	}

	// doctor reports the certificate fingerprint.
	if out, code := i.run("", "doctor"); !strings.Contains(out, "lan access") || !regexp.MustCompile(`SHA-256 ([0-9A-F]{2}:){31}[0-9A-F]{2}`).MatchString(out) {
		t.Fatalf("doctor (%d): %s", code, out)
	}

	// Pair a phone: the CLI asks for the passphrase and prints the link, fingerprint and QR code.
	out, err := i.tty([]string{"open", "--lan"}, testPass+"\n")
	m := regexp.MustCompile(`https://\S+/#/signin/(\S+)`).FindStringSubmatch(out)
	if err != nil || m == nil || !strings.Contains(out, "\x1b[30;47m") {
		t.Fatalf("open --lan: %v\n%s", err, out)
	}
	code := m[1]
	res, body := lanDo(t, c, "POST", base+"/api/v1/auth/consume", "", "", "", map[string]string{"code": code})
	if res.StatusCode != 200 {
		t.Fatalf("the phone could not sign in: %d %s", res.StatusCode, body)
	}
	var sess contract.Session
	json.Unmarshal(body, &sess)
	var cookie *http.Cookie
	for _, ck := range res.Cookies() {
		if ck.Name == "waves_session" {
			cookie = ck
		}
	}
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly {
		t.Fatalf("the phone's cookie: %+v", cookie)
	}
	if res, _ := lanDo(t, c, "POST", base+"/api/v1/auth/consume", "", "", "", map[string]string{"code": code}); res.StatusCode != 401 {
		t.Fatalf("the link worked twice: %d", res.StatusCode)
	}
	// An approval still needs the passphrase on the phone: its session has no elevation.
	if res, _ := lanDo(t, c, "POST", base+"/api/v1/audit/acknowledge", cookie.Value, sess.CSRFToken, "", nil); res.StatusCode != 403 {
		t.Fatalf("a human route from the phone without a passphrase: %d", res.StatusCode)
	}
	var list contract.SessionList
	res, body = lanDo(t, c, "GET", base+"/api/v1/auth/sessions", cookie.Value, sess.CSRFToken, "", nil)
	json.Unmarshal(body, &list)
	if res.StatusCode != 200 || len(list.Items) != 2 {
		t.Fatalf("sessions: %d %s", res.StatusCode, body)
	}
	phone := ""
	for _, e := range list.Items {
		if e.Via == "lan" {
			if !e.Current || e.Device == "" {
				t.Fatalf("the phone's entry: %+v", e)
			}
			phone = e.Ref
		}
	}
	// Signing it out from the computer ends it.
	dash.must("DELETE", "/auth/sessions/"+phone, nil, nil)
	if res, _ := lanDo(t, c, "GET", base+"/api/v1/auth/session", cookie.Value, sess.CSRFToken, "", nil); res.StatusCode != 401 {
		t.Fatalf("a signed-out phone still works: %d", res.StatusCode)
	}

	// A second phone, then LAN access off: its session ends and the listener is gone after a restart.
	out, _ = i.tty([]string{"open", "--lan"}, testPass+"\n")
	m = regexp.MustCompile(`https://\S+/#/signin/(\S+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("second pairing: %s", out)
	}
	res, body = lanDo(t, c, "POST", base+"/api/v1/auth/consume", "", "", "", map[string]string{"code": m[1]})
	var sess2 contract.Session
	json.Unmarshal(body, &sess2)
	var cookie2 string
	for _, ck := range res.Cookies() {
		cookie2 = ck.Value
	}
	dash.must("PATCH", "/settings", map[string]any{"lan_access": false}, nil, elev(dash.stepUp("")))
	// The listener still exists until the restart, but it answers nothing once the setting is off.
	if res, b := lanDo(t, c, "GET", base+"/api/v1/auth/session", cookie2, sess2.CSRFToken, "", nil); res.StatusCode != 403 || !strings.Contains(string(b), "lan_off") {
		t.Fatalf("the network listener answered after LAN access was turned off: %d %s", res.StatusCode, b)
	}
	if res, _ := lanDo(t, c, "POST", base+"/api/v1/auth/consume", "", "", "", map[string]string{"code": "wlk_x"}); res.StatusCode != 403 {
		t.Fatalf("a sign-in was possible after LAN access was turned off: %d", res.StatusCode)
	}
	var left int
	i.db().QueryRow(`SELECT count(*) FROM sessions WHERE via = 'lan' AND revoked_at IS NULL`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d network sessions are still valid after LAN access was turned off", left)
	}
	if n := i.count(`SELECT count(*) FROM audit WHERE event = 'lan.changed'`); n != 2 {
		t.Fatalf("lan.changed records: %d", n)
	}
	i.stop()
	i.start()
	if cn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(i.port)), 300*time.Millisecond); err == nil {
		cn.Close()
		t.Fatal("the LAN address still listens after LAN access was turned off")
	}
}

// When the certificate cannot be made the service does not start, and nothing listens on the LAN address:
// there is no plain-HTTP fallback.
func TestServiceDoesNotStartWithoutItsCertificate(t *testing.T) {
	ip := privateAddr(t)
	i := newInst(t)
	if out, _ := i.run("", "lan"); !strings.Contains(out, "LAN access: off") {
		t.Fatalf("waves lan: %s", out)
	}
	if out, err := i.tty([]string{"lan", "on", ip}, testPass+"\n"); err != nil || !strings.Contains(out, "on for "+ip) || !strings.Contains(out, "waves restart") {
		t.Fatalf("waves lan on: %v\n%s", err, out)
	}
	if out, err := i.tty([]string{"lan", "on", "8.8.8.8"}, testPass+"\n"); err == nil || strings.Contains(out, "on for 8.8.8.8") {
		t.Fatalf("a public address was accepted: %v\n%s", err, out)
	}
	i.stop()
	// A directory where the key file belongs: it can be neither read nor replaced.
	if err := os.Mkdir(filepath.Join(i.cfgDir(), "lan-key.pem"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "serve")
	cmd.Env = i.env
	done := make(chan struct{})
	var out []byte
	go func() { out, _ = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the service kept running without a certificate")
	}
	if !strings.Contains(string(out), "will not start") {
		t.Fatalf("no clear message: %s", out)
	}
	if cn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(i.port)), 300*time.Millisecond); err == nil {
		cn.Close()
		t.Fatal("something listens without TLS")
	}
	if res, err := http.Get(i.url("/api/v1/health")); err == nil {
		res.Body.Close()
		t.Fatal("the loopback listener runs although the service was told to refuse")
	}
}

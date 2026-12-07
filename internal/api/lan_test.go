package api

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const lanHost = "192.168.1.23"
const lanPort = 7317

// lanServer is a server that runs both listeners, driven without a network: the handlers are called directly.
type lanServer struct {
	t        *testing.T
	h        *harness
	loop     http.Handler
	lan      http.Handler
	cookie   string
	csrf     string
	lanOn    bool
	hostAddr string
}

func newLAN(t *testing.T, on bool) *lanServer {
	h := newHarness(t)
	s := New(h.core, lanPort, nil, nil)
	if on {
		s.EnableLAN(lanHost, "AA:BB")
	}
	l := &lanServer{t: t, h: h, loop: s.Handler(), hostAddr: lanHost + ":7317"}
	if on { // a process without LAN access has no LAN handler at all
		l.lan = s.LANHandler()
		l.setting(`('lan_access','1','2026-01-01T00:00:00Z'),('lan_host','"` + lanHost + `"','2026-01-01T00:00:00Z')`)
	}
	return l
}

// setting stores the LAN switch directly (the real change goes through SetLAN, tested in core).
func (l *lanServer) setting(rows string) {
	l.t.Helper()
	if _, err := l.h.db.W.Exec(`INSERT OR REPLACE INTO settings(key, value_json, updated_at) VALUES ` + rows); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lanServer) audits(event string) int {
	var n int
	l.h.db.R.QueryRow(`SELECT count(*) FROM audit WHERE event = ?`, event).Scan(&n)
	return n
}

type call struct {
	method, path, host, body, bearer string
	tls                              bool
}

func (l *lanServer) do(h http.Handler, c call, withSession bool) (*httptest.ResponseRecorder, map[string]any) {
	l.t.Helper()
	r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	r.Host = c.host
	if c.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	if c.tls {
		r.TLS = &tls.ConnectionState{}
	}
	if withSession {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: l.cookie})
		r.Header.Set(headerCSRF, l.csrf)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

func TestLANHostIsAcceptedOnlyOnTheLANListener(t *testing.T) {
	l := newLAN(t, true)
	// The loopback listener never learns the LAN address (DNS rebinding stays closed there).
	if w, m := l.do(l.loop, call{method: "GET", path: "/api/v1/health", host: l.hostAddr}, false); w.Code != 421 || errCode(m) != "wrong_host" {
		t.Fatalf("LAN host on the loopback listener: %d %v", w.Code, m)
	}
	if w, _ := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false); w.Code != 200 {
		t.Fatalf("LAN host on the LAN listener: %d", w.Code)
	}
	for _, host := range []string{"127.0.0.1:7317", "localhost:7317", "evil.example:7317", lanHost + ":9999", lanHost, "192.168.1.24:7317"} {
		if w, m := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: host, tls: true}, false); w.Code != 421 || errCode(m) != "wrong_host" {
			t.Errorf("host %q on the LAN listener: %d %v", host, w.Code, m)
		}
	}
	// The loopback listener still answers loopback.
	if w, _ := l.do(l.loop, call{method: "GET", path: "/api/v1/health", host: "127.0.0.1:7317"}, false); w.Code != 200 {
		t.Fatalf("loopback broke: %d", w.Code)
	}
}

func TestLANHostIsRefusedEverywhereWhenLANIsOff(t *testing.T) {
	l := newLAN(t, false)
	if w, m := l.do(l.loop, call{method: "GET", path: "/api/v1/health", host: l.hostAddr}, false); w.Code != 421 || errCode(m) != "wrong_host" {
		t.Fatalf("LAN host with LAN off: %d %v", w.Code, m)
	}
	if w, m := l.do(l.loop, call{method: "POST", path: "/api/v1/auth/pairing", host: "127.0.0.1:7317", body: "{}", bearer: l.h.opTok}, false); w.Code != 403 && w.Code != 409 {
		t.Fatalf("pairing with LAN off: %d %v", w.Code, m)
	}
}

func TestLANListenerTakesNoTokensAndNoAgentRoutes(t *testing.T) {
	l := newLAN(t, true)
	before := l.audits("auth.wrong_scope")
	for _, c := range []call{
		{method: "GET", path: "/api/v1/status", bearer: l.h.opTok},
		{method: "POST", path: "/api/v1/auth/login-links", bearer: l.h.opTok},
		{method: "POST", path: "/mcp", bearer: "wmc_anything"}, // guard:allow fake token shape
		{method: "GET", path: "/mcp"},
		{method: "POST", path: "/api/v1/guard/signal", body: `{"event":"stop","session_id":"s"}`},
		{method: "POST", path: "/api/v1/guard/decide", bearer: "wgd_anything"}, // guard:allow fake token shape
	} {
		c.host, c.tls = l.hostAddr, true
		if w, m := l.do(l.lan, c, false); w.Code != 403 || errCode(m) != "wrong_scope" {
			t.Errorf("%s %s: %d %v", c.method, c.path, w.Code, m)
		}
	}
	if l.audits("auth.wrong_scope") == before {
		t.Fatal("the refusals were not recorded")
	}
	// The same token still works on loopback: nothing was weakened there.
	if w, _ := l.do(l.loop, call{method: "GET", path: "/api/v1/status", host: "127.0.0.1:7317", bearer: l.h.opTok}, false); w.Code != 200 {
		t.Fatalf("operator token on loopback: %d", w.Code)
	}
}

// signInOverLAN gets a session the way a phone does: a link, consumed over TLS on the LAN listener.
func (l *lanServer) signInOverLAN(code string) *httptest.ResponseRecorder {
	w, m := l.do(l.lan, call{method: "POST", path: "/api/v1/auth/consume", host: l.hostAddr, tls: true, body: `{"code":"` + code + `"}`}, false)
	if w.Code == 200 {
		for _, c := range w.Result().Cookies() {
			if c.Name == cookieName {
				l.cookie = c.Value
				if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
					l.t.Fatalf("LAN cookie flags: %+v", c)
				}
			}
		}
		l.csrf = m["csrf_token"].(string)
	}
	return w
}

func TestPairingOverTheLANListener(t *testing.T) {
	l := newLAN(t, true)
	op, _ := l.h.core.Bearer(t.Context(), l.h.opTok, "x")
	first, _, err := l.h.core.CreateLoginLink(t.Context(), op)
	if err != nil {
		t.Fatal(err)
	}
	if w := l.signInOverLAN(first); w.Code != 200 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	// Pairing needs the passphrase, like any human action.
	if w, m := l.do(l.lan, call{method: "POST", path: "/api/v1/auth/pairing", host: l.hostAddr, tls: true, body: `{}`}, true); w.Code != 403 || errCode(m) != "stepup_required" {
		t.Fatalf("pairing without a passphrase: %d %v", w.Code, m)
	}
	su0, _ := json.Marshal(map[string]string{"passphrase": testPass})
	r := httptest.NewRequest("POST", "/api/v1/auth/stepup", strings.NewReader(string(su0)))
	r.Host, r.TLS = l.hostAddr, &tls.ConnectionState{}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(headerCSRF, l.csrf)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: l.cookie})
	w := httptest.NewRecorder()
	l.lan.ServeHTTP(w, r)
	var su map[string]any
	json.Unmarshal(w.Body.Bytes(), &su)
	elev, _ := su["elevation_secret"].(string)
	if elev == "" {
		t.Fatalf("step-up over the LAN: %d %s", w.Code, w.Body)
	}
	pr := httptest.NewRequest("POST", "/api/v1/auth/pairing", strings.NewReader(`{"device":"Kitchen phone"}`))
	pr.Host, pr.TLS = l.hostAddr, &tls.ConnectionState{}
	pr.Header.Set("Content-Type", "application/json")
	pr.Header.Set(headerCSRF, l.csrf)
	pr.Header.Set(headerElev, elev)
	pr.AddCookie(&http.Cookie{Name: cookieName, Value: l.cookie})
	w = httptest.NewRecorder()
	l.lan.ServeHTTP(w, pr)
	if w.Code != 201 {
		t.Fatalf("pairing: %d %s", w.Code, w.Body)
	}
	var p struct {
		URL, Fingerprint string
		QR               []string
	}
	json.Unmarshal(w.Body.Bytes(), &p)
	if !strings.HasPrefix(p.URL, "https://"+lanHost+":7317/#/signin/") || p.Fingerprint != "AA:BB" || len(p.QR) < 21 || len(p.QR[0]) != len(p.QR) {
		t.Fatalf("pairing response: %+v", p)
	}
	// The code a phone would scan: the modules are the encoding of this very link (the same encoder the handler uses, so this
	// shows the link was not swapped), and the shape is a QR code: a valid size and finder squares in three corners. Nothing
	// here decodes it, so a phone's camera is still untested.
	if want, err := qrRows(p.URL); err != nil || strings.Join(want, "") != strings.Join(p.QR, "") {
		t.Fatalf("the QR rows are not the encoding of the link (%v)", err)
	}
	if n := len(p.QR); (n-17)%4 != 0 || !finder(p.QR, 0, 0) || !finder(p.QR, n-7, 0) || !finder(p.QR, 0, n-7) {
		t.Fatalf("not a QR code: size %d", len(p.QR))
	}
	code := p.URL[strings.LastIndex(p.URL, "/")+1:]
	l2 := &lanServer{t: t, h: l.h, lan: l.lan, hostAddr: l.hostAddr}
	if w := l2.signInOverLAN(code); w.Code != 200 {
		t.Fatalf("the phone could not sign in: %d %s", w.Code, w.Body)
	}
	if w := (&lanServer{t: t, h: l.h, lan: l.lan, hostAddr: l.hostAddr}).signInOverLAN(code); w.Code != 401 {
		t.Fatalf("the link worked twice: %d", w.Code)
	}
	// The phone sees itself and the first browser, and can sign the other one out.
	w, m := l2.do(l2.lan, call{method: "GET", path: "/api/v1/auth/sessions", host: l.hostAddr, tls: true}, true)
	items, _ := m["items"].([]any)
	if w.Code != 200 || len(items) != 2 {
		t.Fatalf("sessions: %d %v", w.Code, m)
	}
	var other string
	for _, it := range items {
		e := it.(map[string]any)
		if e["current"] == false {
			other = e["ref"].(string)
		} else if e["device"] != "Kitchen phone" || e["via"] != "lan" {
			t.Fatalf("the phone's own entry: %v", e)
		}
	}
	if w, _ := l2.do(l2.lan, call{method: "DELETE", path: "/api/v1/auth/sessions/" + other, host: l.hostAddr, tls: true}, true); w.Code != 204 {
		t.Fatalf("revoke: %d", w.Code)
	}
	if w, _ := l.do(l.lan, call{method: "GET", path: "/api/v1/auth/session", host: l.hostAddr, tls: true}, true); w.Code != 401 {
		t.Fatalf("the revoked browser still works: %d", w.Code)
	}
}

func TestPairingNeedsALANListener(t *testing.T) {
	l := newLAN(t, false)
	l.h.signIn()
	el := l.h.stepUp("")
	w, m := l.h.do(req{method: "POST", path: "/api/v1/auth/pairing", body: `{}`, cookie: true, hdr: map[string]string{headerElev: el}})
	if w.StatusCode != 409 && w.StatusCode != 404 {
		t.Fatalf("pairing with LAN off: %d %v", w.StatusCode, m)
	}
}

func TestLANSettingOverHTTP(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	if res, m := h.do(req{method: "PATCH", path: "/api/v1/settings", body: `{"lan_access":true,"lan_host":"192.168.1.23"}`, cookie: true}); res.StatusCode != 403 || errCode(m) != "stepup_required" {
		t.Fatalf("LAN setting without a passphrase: %d %v", res.StatusCode, m)
	}
	el := h.stepUp("")
	if res, m := h.do(req{method: "PATCH", path: "/api/v1/settings", body: `{"lan_access":true,"log_retention_days":3}`, cookie: true, hdr: map[string]string{headerElev: el}}); res.StatusCode != 422 {
		t.Fatalf("LAN setting mixed with another: %d %v", res.StatusCode, m)
	}
	if res, m := h.do(req{method: "PATCH", path: "/api/v1/settings", body: `{"lan_access":true,"lan_host":"8.8.8.8"}`, cookie: true, hdr: map[string]string{headerElev: el}}); res.StatusCode != 422 {
		t.Fatalf("a public address: %d %v", res.StatusCode, m)
	}
	// An agent credential never reaches it.
	if res, _ := h.do(req{method: "PATCH", path: "/api/v1/settings", body: `{"lan_access":false}`, bearer: "wgd_nope", hdr: map[string]string{headerElev: el}}); res.StatusCode != 401 && res.StatusCode != 403 { // guard:allow fake token shape
		t.Fatalf("an unknown token changed LAN access: %d", res.StatusCode)
	}
	res, m := h.do(req{method: "GET", path: "/api/v1/settings", cookie: true})
	if res.StatusCode != 200 || m["lan_enabled"] != false || m["lan_active"] != false {
		t.Fatalf("settings: %d %v", res.StatusCode, m)
	}
}

// An unauthenticated device on the network cannot grow the audit chain with what it sends: a flood of refused requests with
// long paths leaves at most the capped number of records, each with a fixed subject.
func TestNetworkRefusalsAreCappedAndCarryNothingTheClientSent(t *testing.T) {
	l := newLAN(t, true)
	before := l.audits("auth.wrong_scope")
	for i := 0; i < 200; i++ {
		l.do(l.lan, call{method: "POST", path: "/api/v1/guard/" + strings.Repeat("a", 5000) + "%1b%5b31m", host: l.hostAddr, tls: true, bearer: "x"}, false)
	}
	n := l.audits("auth.wrong_scope") - before
	if n < 1 || n > 61 {
		t.Fatalf("%d records for 200 refused requests", n)
	}
	var bad int
	l.h.db.R.QueryRow(`SELECT count(*) FROM audit WHERE event = 'auth.wrong_scope' AND (subject LIKE '%/api/v1/guard%' OR length(subject) > 100)`).Scan(&bad)
	if bad != 0 {
		t.Fatalf("%d records hold what the client sent", bad)
	}
	// Operator-side refusals still get their own records: the flood used another bucket.
	h := l.h
	h.signIn()
	for i := 0; i < 3; i++ {
		h.do(req{method: "POST", path: "/api/v1/auth/pairing", body: `{}`, cookie: true})
	}
	if l.audits("stepup.refused") < 3 {
		t.Fatalf("operator refusals were dropped: %d", l.audits("stepup.refused"))
	}
}

func TestTurningLANOffClosesTheListenerAtOnce(t *testing.T) {
	l := newLAN(t, true)
	if w, _ := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false); w.Code != 200 {
		t.Fatalf("health: %d", w.Code)
	}
	l.setting(`('lan_access','0','2026-01-01T00:00:00Z')`)
	if w, m := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false); w.Code != 403 || errCode(m) != "lan_off" {
		t.Fatalf("after switching off: %d %v", w.Code, m)
	}
	if w, m := l.do(l.lan, call{method: "POST", path: "/api/v1/auth/consume", host: l.hostAddr, tls: true, body: `{"code":"x"}`}, false); w.Code != 403 || errCode(m) != "lan_off" {
		t.Fatalf("a sign-in after switching off: %d %v", w.Code, m)
	}
	// Moved to another address: the listener on the old one stops answering too.
	l.setting(`('lan_access','1','2026-01-01T00:00:00Z'),('lan_host','"192.168.1.99"','2026-01-01T00:00:00Z')`)
	if w, m := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false); w.Code != 403 || errCode(m) != "lan_off" {
		t.Fatalf("after the address changed: %d %v", w.Code, m)
	}
}

func TestSessionsWorkOnlyOnTheListenerThatMadeThem(t *testing.T) {
	l := newLAN(t, true)
	l.h.signIn() // a loopback session
	if w, _ := l.h.do(req{method: "GET", path: "/api/v1/auth/session", cookie: true}); w.StatusCode != 200 {
		t.Fatalf("loopback session on loopback: %d", w.StatusCode)
	}
	l.cookie, l.csrf = l.h.cookie, l.h.csrf
	if w, _ := l.do(l.lan, call{method: "GET", path: "/api/v1/auth/session", host: l.hostAddr, tls: true}, true); w.Code != 401 {
		t.Fatalf("a loopback session on the network address: %d", w.Code)
	}
	op, _ := l.h.core.Bearer(t.Context(), l.h.opTok, "x")
	code, _, _ := l.h.core.CreateLoginLink(t.Context(), op)
	if w := l.signInOverLAN(code); w.Code != 200 {
		t.Fatalf("lan sign-in: %d", w.Code)
	}
	if w, _ := l.do(l.loop, call{method: "GET", path: "/api/v1/auth/session", host: "127.0.0.1:7317"}, true); w.Code != 401 {
		t.Fatalf("a network session on loopback: %d", w.Code)
	}
}

func TestSignInAttemptsFromOneAddressAreLimited(t *testing.T) {
	l := newLAN(t, true)
	var limited int
	for i := 0; i < 60; i++ {
		if w, m := l.do(l.lan, call{method: "POST", path: "/api/v1/auth/consume", host: l.hostAddr, tls: true, body: `{"code":"nope"}`}, false); w.Code == 429 && errCode(m) == "rate_limited" {
			limited++
		}
	}
	if limited < 20 || limited > 40 {
		t.Fatalf("%d of 60 attempts were limited", limited)
	}
}

func TestSourceLimitTreatsAnIPv6NetworkAsOneSourceAndForgetsEndedWindows(t *testing.T) {
	var l sourceLimit
	now := time.Now()
	for i := 0; i < perSourcePerMinute; i++ {
		if !l.allow(fmt.Sprintf("[fd00::%x]:5000", i+1), now) {
			t.Fatalf("attempt %d from one /64 was refused early", i+1)
		}
	}
	if l.allow("[fd00::ffff]:5000", now) {
		t.Fatal("another address in the same /64 got a fresh allowance")
	}
	if !l.allow("[fd00:0:0:1::1]:5000", now) {
		t.Fatal("a different /64 was limited")
	}
	if !l.allow("192.168.1.5:1", now) || !l.allow("192.168.1.6:1", now) {
		t.Fatal("two IPv4 addresses share a limit")
	}
	for i := 0; i < 5000; i++ { // many sources, all ended a minute ago, make room again
		l.allow(fmt.Sprintf("10.%d.%d.1:1", i/250, i%250), now)
	}
	if !l.allow("172.16.0.9:1", now.Add(2*time.Minute)) {
		t.Fatal("a new source was refused after every window had ended")
	}
	if n := len(l.m); n > 10 {
		t.Fatalf("%d windows kept after they ended", n)
	}
}

// finder reports whether the 7 x 7 finder pattern (dark ring, light ring, dark 3 x 3 centre) sits at x, y.
func finder(rows []string, x, y int) bool {
	for dy := 0; dy < 7; dy++ {
		for dx := 0; dx < 7; dx++ {
			edge := dx == 0 || dx == 6 || dy == 0 || dy == 6
			ring := dx == 1 || dx == 5 || dy == 1 || dy == 5
			want := edge || (!ring)
			if (rows[y+dy][x+dx] == '1') != want {
				return false
			}
		}
	}
	return true
}

// Health checks have their own budget: a reconnecting page cannot use up the sign-in attempts of the same address.
func TestHealthChecksDoNotUseUpSignInAttempts(t *testing.T) {
	l := newLAN(t, true)
	for i := 0; i < perSourcePerMinute+5; i++ {
		l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false)
	}
	if w, _ := l.do(l.lan, call{method: "GET", path: "/api/v1/health", host: l.hostAddr, tls: true}, false); w.Code != 429 {
		t.Fatalf("health was not limited: %d", w.Code)
	}
	if w, m := l.do(l.lan, call{method: "POST", path: "/api/v1/auth/consume", host: l.hostAddr, tls: true, body: `{"code":"nope"}`}, false); w.Code != 401 {
		t.Fatalf("a sign-in attempt after many health checks: %d %v", w.Code, m)
	}
}

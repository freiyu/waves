package core

import (
	"net"
	"strings"
	"testing"
	"time"
)

// fakeLocalAddrs makes 192.168.1.23 "this computer" for the test.
func fakeLocalAddrs(t *testing.T) {
	t.Helper()
	old := localAddrs
	localAddrs = func() ([]net.Addr, error) {
		var out []net.Addr
		for _, ip := range []string{"192.168.1.23", "192.168.1.24"} {
			_, a, _ := net.ParseCIDR(ip + "/24")
			a.IP = net.ParseIP(ip)
			out = append(out, a)
		}
		return out, nil
	}
	t.Cleanup(func() { localAddrs = old })
}

func to[T any](v T) *T { return &v }

func (e *env) windowSecret(t *testing.T, p Principal) string {
	t.Helper()
	r, err := e.s.StepUp(e.ctx, p, testPass, "")
	if err != nil {
		t.Fatal(err)
	}
	return r.Secret
}

func TestLANSettingNeedsAHumanElevation(t *testing.T) {
	fakeLocalAddrs(t)
	e := newEnv(t).withPassphrase(t)
	p := e.dashboard(t)
	if err := e.s.SetLAN(e.ctx, p, "", to(true), to("192.168.1.23")); code(err) != "stepup_required" {
		t.Fatalf("without an elevation: %v", err)
	}
	if on, _ := e.s.LANSetting(e.ctx); on {
		t.Fatal("LAN access turned on without a passphrase")
	}
	for _, bad := range []Principal{{Kind: KindGuard}, {Kind: KindLease}, {Kind: KindMCP}, {Kind: KindNone}} {
		if err := e.s.SetLAN(e.ctx, bad, e.windowSecret(t, p), to(true), to("192.168.1.23")); code(err) != "wrong_scope" {
			t.Fatalf("%s: %v", bad.Kind, err)
		}
	}
	if err := e.s.SetLAN(e.ctx, p, e.windowSecret(t, p), to(true), to("192.168.1.23")); err != nil {
		t.Fatal(err)
	}
	if on, h := e.s.LANSetting(e.ctx); !on || h != "192.168.1.23" {
		t.Fatalf("stored %v %q", on, h)
	}
	if e.auditCount(t, "lan.changed") != 1 {
		t.Fatal("the change is not in the audit log")
	}
}

func TestLANHostMustBeAPrivateAddressOfThisComputer(t *testing.T) {
	fakeLocalAddrs(t)
	e := newEnv(t).withPassphrase(t)
	p := e.dashboard(t)
	for _, h := range []string{"8.8.8.8", "127.0.0.1", "0.0.0.0", "192.168.1.99", "fe80::1%eth0", "example.com", "192.168.1.23:7317"} {
		if err := e.s.SetLAN(e.ctx, p, e.windowSecret(t, p), to(true), to(h)); code(err) != "validation_failed" {
			t.Errorf("%q accepted: %v", h, err)
		}
	}
	if err := e.s.SetLAN(e.ctx, p, e.windowSecret(t, p), to(true), nil); code(err) != "validation_failed" {
		t.Fatalf("on without an address: %v", err)
	}
}

func TestTurningLANOffEndsLANSessionsOnly(t *testing.T) {
	fakeLocalAddrs(t)
	e := newEnv(t).withPassphrase(t)
	home := e.dashboard(t)
	if err := e.s.SetLAN(e.ctx, home, e.windowSecret(t, home), to(true), to("192.168.1.23")); err != nil {
		t.Fatal(err)
	}
	code1, _, err := e.s.CreatePairing(e.ctx, home, e.windowSecret(t, home), "Kitchen phone")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := e.s.ConsumeLinkFrom(e.ctx, code1, "192.168.1.50:4000", ConsumeOpts{LAN: true, UserAgent: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.s.Session(e.ctx, secret, ""); !ok {
		t.Fatal("phone session does not work")
	}
	if err := e.s.SetLAN(e.ctx, home, e.windowSecret(t, home), to(false), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.s.Session(e.ctx, secret, ""); ok {
		t.Fatal("the phone stayed signed in after LAN access was turned off")
	}
	if _, _, ok := e.s.Session(e.ctx, "wses_nope", ""); ok {
		t.Fatal("a made-up session resolved")
	}
	list, err := e.s.ListSessions(e.ctx, home)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("sessions left: %+v %v", list, err)
	}
}

func TestPairingLinkIsHumanOnlySingleUseAndShortLived(t *testing.T) {
	fakeLocalAddrs(t)
	e := newEnv(t).withPassphrase(t)
	p := e.dashboard(t)
	if _, _, err := e.s.CreatePairing(e.ctx, p, "", ""); code(err) != "stepup_required" {
		t.Fatalf("pairing without a passphrase: %v", err)
	}
	for _, bad := range []Principal{{Kind: KindGuard}, {Kind: KindLease}, {Kind: KindMCP}} {
		if _, _, err := e.s.CreatePairing(e.ctx, bad, e.windowSecret(t, p), ""); code(err) != "wrong_scope" {
			t.Fatalf("%s: %v", bad.Kind, err)
		}
	}
	for _, name := range []string{"phone‮", "a​b", strings.Repeat("x", 61)} {
		if _, _, err := e.s.CreatePairing(e.ctx, p, e.windowSecret(t, p), name); code(err) != "validation_failed" {
			t.Errorf("device name %q accepted: %v", name, err)
		}
	}
	link, exp, err := e.s.CreatePairing(e.ctx, p, e.windowSecret(t, p), "Kitchen phone")
	if err != nil || exp.Sub(e.clock.Now()) != loginLinkTTL {
		t.Fatalf("pairing: %v %v", err, exp)
	}
	if _, err := e.s.ConsumeLinkFrom(e.ctx, link, "192.168.1.50:1", ConsumeOpts{LAN: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ConsumeLinkFrom(e.ctx, link, "192.168.1.50:2", ConsumeOpts{LAN: true}); code(err) != "unauthenticated" {
		t.Fatalf("second use of a link: %v", err)
	}
	if e.auditCount(t, "login_link.replayed") != 1 {
		t.Fatal("the replay was not recorded")
	}
	old, _, err := e.s.CreatePairing(e.ctx, p, e.windowSecret(t, p), "")
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Add(loginLinkTTL + time.Second)
	if _, err := e.s.ConsumeLinkFrom(e.ctx, old, "x", ConsumeOpts{LAN: true}); code(err) != "unauthenticated" {
		t.Fatalf("expired link: %v", err)
	}
	// A phone session is an ordinary operator session: it has no elevation of its own.
	list, _ := e.s.ListSessions(e.ctx, p)
	phone := 0
	for _, s := range list {
		if s.Device == "Kitchen phone" && s.Via == "lan" && !s.Current {
			phone++
		}
	}
	if len(list) != 2 || phone != 1 {
		t.Fatalf("sessions: %+v", list)
	}
}

func TestSessionsListAndRevoke(t *testing.T) {
	e := newEnv(t).withPassphrase(t)
	me := e.dashboard(t)
	other := e.dashboard(t)
	list, err := e.s.ListSessions(e.ctx, me)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
	cur := 0
	var otherRef string
	for _, s := range list {
		if s.Current {
			cur++
		} else {
			otherRef = s.Ref
		}
		if s.Ref == "" || s.Device == "" {
			t.Fatalf("entry without ref or device: %+v", s)
		}
	}
	if cur != 1 {
		t.Fatalf("current sessions: %d", cur)
	}
	if err := e.s.RevokeSession(e.ctx, Principal{Kind: KindLease}, otherRef); code(err) != "wrong_scope" {
		t.Fatalf("a lease revoked a session: %v", err)
	}
	if err := e.s.RevokeSession(e.ctx, me, "ses_nothing"); code(err) != "not_found" {
		t.Fatalf("unknown ref: %v", err)
	}
	if err := e.s.RevokeSession(e.ctx, me, otherRef); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.s.Session(e.ctx, "x", ""); ok {
		t.Fatal("garbage resolved")
	}
	list, _ = e.s.ListSessions(e.ctx, me)
	if len(list) != 1 || !list[0].Current {
		t.Fatalf("after revoke: %+v", list)
	}
	_ = other
	if e.auditCount(t, "session.revoked") != 1 {
		t.Fatal("revoke not recorded")
	}
}

func TestLastSeenIsWrittenAtMostOncePerMinute(t *testing.T) {
	e := newEnv(t).withPassphrase(t)
	op := e.operator(t)
	link, _, _ := e.s.CreateLoginLink(e.ctx, op)
	secret, _ := e.s.ConsumeLink(e.ctx, link, "x")
	e.s.Session(e.ctx, secret, "")
	first := e.count(t, `SELECT count(*) FROM sessions WHERE last_seen_at = ?`, e.s.ts())
	e.clock.Add(10 * time.Second)
	e.s.Session(e.ctx, secret, "")
	if e.count(t, `SELECT count(*) FROM sessions WHERE last_seen_at = ?`, e.s.ts()) != 0 || first != 1 {
		t.Fatal("last use was rewritten within a minute")
	}
	e.clock.Add(time.Minute)
	e.s.Session(e.ctx, secret, "")
	if e.count(t, `SELECT count(*) FROM sessions WHERE last_seen_at = ?`, e.s.ts()) != 1 {
		t.Fatal("last use was not updated after a minute")
	}
}

func TestDeviceFromUserAgent(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36":                       "Chrome on Android",
		"curl/8":      "Browser",
		"":            "Browser",
		"Firefox/120": "Firefox",
	} {
		if got := deviceFromUA(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
}

// Used or expired sign-in links can be sent again by anyone who saw them: the records they leave are capped, and an unknown
// code writes nothing at all.
func TestReplayedLinksLeaveAtMostTheCappedRecords(t *testing.T) {
	e := newEnv(t).withPassphrase(t)
	op := e.operator(t)
	link, _, _ := e.s.CreateLoginLink(e.ctx, op)
	if _, err := e.s.ConsumeLink(e.ctx, link, "x"); err != nil {
		t.Fatal(err)
	}
	before := e.count(t, `SELECT count(*) FROM audit`)
	for i := 0; i < 300; i++ {
		if _, err := e.s.ConsumeLink(e.ctx, link, "x"); code(err) != "unauthenticated" {
			t.Fatalf("replay: %v", err)
		}
	}
	if n := e.auditCount(t, "login_link.replayed"); n < 1 || n > refusalsPerMinute {
		t.Fatalf("%d replay records for 300 replays", n)
	}
	mid := e.count(t, `SELECT count(*) FROM audit`)
	for i := 0; i < 300; i++ {
		e.s.ConsumeLink(e.ctx, "wlk_unknown", "x")
	}
	if e.count(t, `SELECT count(*) FROM audit`) != mid || mid-before > refusalsPerMinute {
		t.Fatalf("audit grew by %d, then by %d for unknown codes", mid-before, e.count(t, `SELECT count(*) FROM audit`)-mid)
	}
}

func TestLANHostIsStoredInTheFormABrowserSends(t *testing.T) {
	old := localAddrs
	localAddrs = func() ([]net.Addr, error) {
		_, a, _ := net.ParseCIDR("fd00::1/64")
		a.IP = net.ParseIP("fd00::1")
		return []net.Addr{a}, nil
	}
	defer func() { localAddrs = old }()
	e := newEnv(t).withPassphrase(t)
	p := e.dashboard(t)
	if err := e.s.SetLAN(e.ctx, p, e.windowSecret(t, p), to(true), to("FD00:0:0::1")); err != nil {
		t.Fatal(err)
	}
	if _, h := e.s.LANSetting(e.ctx); h != "fd00::1" {
		t.Fatalf("stored %q", h)
	}
}

func TestDeviceNameIsOneLineOfPlainText(t *testing.T) {
	for _, n := range []string{"a\nb", "a\tb", "a\x7fb", "a\rb"} {
		if _, err := cleanDevice(n); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

// Moving LAN access to another address signs out the browsers that came in on the old one, and keeps loopback sessions.
func TestChangingTheLANAddressEndsLANSessions(t *testing.T) {
	fakeLocalAddrs(t)
	e := newEnv(t).withPassphrase(t)
	home := e.dashboard(t)
	if err := e.s.SetLAN(e.ctx, home, e.windowSecret(t, home), to(true), to("192.168.1.23")); err != nil {
		t.Fatal(err)
	}
	link, _, err := e.s.CreatePairing(e.ctx, home, e.windowSecret(t, home), "Kitchen phone")
	if err != nil {
		t.Fatal(err)
	}
	phone, err := e.s.ConsumeLinkFrom(e.ctx, link, "192.168.1.50:4000", ConsumeOpts{LAN: true, UserAgent: "x"})
	if err != nil {
		t.Fatal(err)
	}
	here, _, err := e.s.CreateLoginLink(e.ctx, e.operator(t))
	if err != nil {
		t.Fatal(err)
	}
	loopback, err := e.s.ConsumeLink(e.ctx, here, "127.0.0.1:5000")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetLAN(e.ctx, home, e.windowSecret(t, home), nil, to("192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.s.Session(e.ctx, phone, ""); ok {
		t.Fatal("the phone stayed signed in after the address changed")
	}
	if _, _, ok := e.s.Session(e.ctx, loopback, ""); !ok {
		t.Fatal("the session on this computer was signed out")
	}
}

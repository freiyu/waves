package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"waves/internal/api/contract"
	"waves/internal/store"
)

// localAddrs lists this machine's addresses; a test replaces it (there is no flag or variable for it).
var localAddrs = net.InterfaceAddrs

const (
	maxDeviceRunes = 60
	seenEvery      = time.Minute // a session's last-use time is written at most this often
)

// LANSetting returns the stored LAN switch and address. It is read once, when the service starts.
func (s *Service) LANSetting(ctx context.Context) (bool, string) {
	var raw string
	var host string
	if s.db.R.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = 'lan_host'`).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &host)
	}
	return s.settingInt(ctx, "lan_access") == 1, host
}

// lanSettingIn reads the LAN setting inside a write transaction, so a change is judged against what is stored now.
func (s *Service) lanSettingIn(ctx context.Context, t *Tx) (bool, string) {
	var on int
	var raw, host string
	if t.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = 'lan_access'`).Scan(&raw) == nil {
		on, _ = strconv.Atoi(raw)
	}
	if t.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = 'lan_host'`).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &host)
	}
	return on == 1, host
}

// OnThisMachine reports whether ip is one of this computer's addresses.
func OnThisMachine(ip string) bool {
	want, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addrs, err := localAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr() == want {
			return true
		}
	}
	return false
}

// validLANHost accepts a private unicast address that belongs to this machine. A public address is refused:
// LAN access is for a home or office network, never for the internet.
func validLANHost(h string) error {
	a, err := netip.ParseAddr(h)
	if err != nil || a.Zone() != "" || !a.IsPrivate() {
		return errValidation("The LAN address must be a private network address of this computer, such as 192.168.1.23.", "Find it with: ip -4 addr")
	}
	if !OnThisMachine(h) {
		return errValidation("This computer has no network interface with that address.", "Use the address your phone's network gives this computer: ip -4 addr")
	}
	return nil
}

// SetLAN changes the LAN switch and address. It always needs a human elevation. Turning LAN access off, or
// moving it to another address, signs out every browser that came in through the LAN listener.
func (s *Service) SetLAN(ctx context.Context, p Principal, elevation string, access *bool, host *string) error {
	if !p.IsOperator() {
		return errWrongScope
	}
	if access == nil && host == nil {
		return nil
	}
	return s.tx(ctx, func(t *Tx) error {
		// The passphrase comes first: nothing about this computer's addresses is revealed to a caller without it.
		if err := s.RequireElevation(ctx, t, p, elevation); err != nil {
			return err
		}
		oldOn, oldHost := s.lanSettingIn(ctx, t)
		on, h := oldOn, oldHost
		if access != nil {
			on = *access
		}
		if host != nil {
			h = strings.TrimSpace(*host)
			if a, err := netip.ParseAddr(h); err == nil {
				h = a.String() // the form a browser sends in the Host header
			}
		}
		if h != "" && h != oldHost {
			if err := validLANHost(h); err != nil {
				return err
			}
		}
		if on && h == "" {
			return errValidation("LAN access needs the address of this computer on your network.", "Set lan_host, for example 192.168.1.23.")
		}
		if on == oldOn && h == oldHost {
			return nil
		}
		hb, _ := json.Marshal(h)
		for k, v := range map[string]string{"lan_access": map[bool]string{true: "1", false: "0"}[on], "lan_host": string(hb)} {
			if _, err := t.ExecContext(ctx, `INSERT INTO settings(key, value_json, updated_at) VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`, k, v, s.ts()); err != nil {
				return wrap(err, "store setting %s", k)
			}
		}
		ended := 0
		if !on || h != oldHost {
			var err error
			if ended, err = s.endLANSessions(ctx, t); err != nil {
				return err
			}
		}
		return t.audit(ctx, store.AuditRecord{Event: "lan.changed", ActorScope: "human", ActorRef: p.ActorRef(),
			Detail: map[string]any{"access": on, "host": h, "sessions_ended": ended}})
	})
}

func (s *Service) endLANSessions(ctx context.Context, t *Tx) (int, error) {
	if _, err := t.ExecContext(ctx, `UPDATE elevations SET consumed_at = ? WHERE consumed_at IS NULL AND session_id IN (SELECT id_hash FROM sessions WHERE via = 'lan' AND revoked_at IS NULL)`, s.ts()); err != nil {
		return 0, wrap(err, "end LAN elevations")
	}
	r, err := t.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE via = 'lan' AND revoked_at IS NULL`, s.ts())
	if err != nil {
		return 0, wrap(err, "end LAN sessions")
	}
	n, _ := r.RowsAffected()
	return int(n), nil
}

// cleanDevice turns what a person typed into a device name, or says why it cannot be used.
func cleanDevice(s string) (string, error) {
	s = strings.TrimSpace(s)
	if e := plainText("The device name", s); e != nil {
		return "", e
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errValidation("The device name contains a control character.", "Use plain text on one line.")
		}
	}
	if len([]rune(s)) > maxDeviceRunes {
		return "", errValidation("The device name is too long.", "Use at most 60 characters.")
	}
	return s, nil
}

// deviceFromUA names a browser from its User-Agent for the sessions list. It is a label for a human to
// recognise, never a security decision, and it always comes out as plain text.
func deviceFromUA(ua string) string {
	os, br := "Browser", ""
	for _, k := range []struct{ in, name string }{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"}, {"Mac OS X", "Mac"}, {"Linux", "Linux"}} {
		if strings.Contains(ua, k.in) {
			os = k.name
			break
		}
	}
	for _, k := range []struct{ in, name string }{{"Firefox/", "Firefox"}, {"Edg/", "Edge"}, {"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, k.in) {
			br = k.name
			break
		}
	}
	switch {
	case br == "":
		return os
	case os == "Browser":
		return br
	}
	return br + " on " + os
}

// CreatePairing makes a one-time sign-in link for a phone: 60 seconds, single use, with the device name the
// human gave. It needs the same passphrase step-up as any human action; the session it leads to is an
// ordinary operator session, so approvals on the phone still ask for the passphrase.
func (s *Service) CreatePairing(ctx context.Context, p Principal, elevation, device string) (string, time.Time, error) {
	if !p.IsOperator() {
		return "", time.Time{}, errWrongScope
	}
	device, err := cleanDevice(device)
	if err != nil {
		return "", time.Time{}, err
	}
	code := NewSecret(PrefixLink)
	exp := s.now().Add(loginLinkTTL)
	err = s.tx(ctx, func(t *Tx) error {
		if err := s.RequireElevation(ctx, t, p, elevation); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO login_links(code_hash, created_at, expires_at, device) VALUES (?,?,?,?)`, HashSecret(code), s.ts(), store.FormatTime(exp), device); err != nil {
			return wrap(err, "store login link")
		}
		return t.audit(ctx, store.AuditRecord{Event: "login_link.created", ActorScope: "human", ActorRef: p.ActorRef(), Detail: map[string]any{"lan": true, "device": device}})
	})
	return code, exp, err
}

// ListSessions returns the browsers that are signed in now.
func (s *Service) ListSessions(ctx context.Context, p Principal) ([]contract.SessionEntry, error) {
	if !p.IsOperator() {
		return nil, errWrongScope
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id_hash, COALESCE(ref,''), device, via, created_at, last_seen_at, expires_at FROM sessions WHERE revoked_at IS NULL AND expires_at > ? ORDER BY created_at DESC, rowid DESC`, s.ts())
	if err != nil {
		return nil, wrap(err, "list sessions")
	}
	defer rows.Close()
	out := []contract.SessionEntry{}
	for rows.Next() {
		var id, ref, dev, via, cr, exp string
		var seen sql.NullString
		if err := rows.Scan(&id, &ref, &dev, &via, &cr, &seen, &exp); err != nil {
			return nil, wrap(err, "read session")
		}
		e := contract.SessionEntry{Ref: ref, Device: Visible(dev), Via: via, CreatedAt: store.ParseTime(cr), ExpiresAt: store.ParseTime(exp), Current: p.Kind == KindSession && id == p.SessionID}
		if e.Device == "" {
			e.Device = "Browser"
		}
		if seen.Valid {
			t := store.ParseTime(seen.String)
			e.LastSeenAt = &t
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RevokeSession signs one browser out by its public ref. Signing out is never a way to gain a power, so the
// operator scope is enough; the record names who did it.
func (s *Service) RevokeSession(ctx context.Context, p Principal, ref string) error {
	if !p.IsOperator() {
		return errWrongScope
	}
	return s.tx(ctx, func(t *Tx) error {
		var id string
		err := t.QueryRowContext(ctx, `SELECT id_hash FROM sessions WHERE ref = ? AND revoked_at IS NULL`, ref).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound("signed-in browser", "Reload the list.")
		}
		if err != nil {
			return wrap(err, "find session")
		}
		if _, err := t.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE id_hash = ?`, s.ts(), id); err != nil {
			return wrap(err, "revoke session")
		}
		if _, err := t.ExecContext(ctx, `UPDATE elevations SET consumed_at = ? WHERE session_id = ? AND consumed_at IS NULL`, s.ts(), id); err != nil {
			return wrap(err, "revoke elevations")
		}
		return t.audit(ctx, store.AuditRecord{Event: "session.revoked", ActorScope: "operator", ActorRef: p.ActorRef(), Detail: map[string]any{"ref": ref, "self": id == p.SessionID}})
	})
}

// touchSession writes a session's last-use time, at most once a minute per session and only when a request
// arrives (no timer). A failed write is not an error for the request.
func (s *Service) touchSession(ctx context.Context, id string) {
	now := s.now()
	if v, ok := s.seen.Load(id); ok && now.Sub(v.(time.Time)) < seenEvery {
		return
	}
	if err := s.tx(ctx, func(t *Tx) error {
		_, err := t.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, s.ts(), id)
		return err
	}); err != nil {
		s.log.Warn("record session use", "err", err)
		return
	}
	s.seen.Store(id, now)
}

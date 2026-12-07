// Package api is the HTTP face of the Core Service: the JSON API under
// /api/v1, the server-sent event stream, and the embedded web UI. Handlers
// authenticate and translate; every rule lives in core.
package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"waves/internal/api/contract"
	"waves/internal/core"
)

const (
	apiPrefix  = "/api/v1"
	maxBody    = 1 << 20
	cookieName = "waves_session"
	headerCSRF = "X-Waves-CSRF"
	headerElev = "X-Waves-Elevation"
	headerTTY  = "X-Waves-TTY"
)

// Server serves the API and the UI on one loopback port.
type Server struct {
	core *core.Service
	port int
	ui   fs.FS
	log  *slog.Logger
	mux  *http.ServeMux
	lan  *lanState   // set before serving when the LAN listener runs
	lim  sourceLimit // sign-in attempts from one address
	hlim sourceLimit // health checks from one address: its own budget, so they never use up the sign-in one
}

// lanState is what the server knows about the LAN listener this process runs.
type lanState struct {
	host, fingerprint string
}

// EnableLAN tells the server it serves the dashboard on host (with TLS) as well as on loopback. fingerprint is
// the certificate's SHA-256, shown with pairing. Call it before Handler or LANHandler.
func (s *Server) EnableLAN(host, fingerprint string) {
	s.lan = &lanState{host: host, fingerprint: fingerprint}
}

// lanCurrent reports whether the LAN listener may answer now: the stored switch is on and still names the address this
// process listens on. Turning LAN access off or moving it closes the listener at once, before the restart that removes it.
func (s *Server) lanCurrent(ctx context.Context) bool {
	on, host := s.core.LANSetting(ctx)
	return s.lan != nil && on && host == s.lan.host
}

func (s *Server) lanAddr() string { return net.JoinHostPort(s.lan.host, strconv.Itoa(s.port)) }

// handler is an API handler. It returns an error the server maps to the
// contract error body.
type handler func(w http.ResponseWriter, r *http.Request, p core.Principal) error

type route struct {
	method, path, scope string
	h                   handler
}

// New builds the server. port is the listening port (for Host and Origin
// checks); ui is the built web app, or nil.
func New(c *core.Service, port int, ui fs.FS, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{core: c, port: port, ui: ui, log: log, mux: http.NewServeMux()}
	for _, rt := range s.routes() {
		s.mux.Handle(rt.method+" "+apiPrefix+rt.path, s.wrap(rt))
	}
	s.mux.HandleFunc("GET /{$}", s.serveUI)
	s.mux.HandleFunc("GET /assets/", s.serveUI)
	s.mux.HandleFunc("GET /favicon.svg", s.serveUI)
	s.mux.HandleFunc("GET /licenses/", s.serveUI) // the licenses of the embedded fonts
	return s
}

// Mount adds a handler outside /api/v1 (for example /mcp). It must do its own
// authentication; Host and Origin checks still apply.
func (s *Server) Mount(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// Handler returns the root handler for the loopback listener, with the loopback checks in front.
func (s *Server) Handler() http.Handler {
	hosts := map[string]bool{"127.0.0.1:" + strconv.Itoa(s.port): true, "localhost:" + strconv.Itoa(s.port): true}
	origins := map[string]bool{"http://127.0.0.1:" + strconv.Itoa(s.port): true, "http://localhost:" + strconv.Itoa(s.port): true}
	return s.guard(s.mux, hosts, origins, false)
}

// LANHandler is the handler for the TLS listener on the LAN address. It answers only that address, takes only a
// dashboard session (never a bearer token, so operator, guard, lease and MCP credentials do not work here), and
// does not serve /mcp or the guard routes.
func (s *Server) LANHandler() http.Handler {
	a := s.lanAddr()
	return s.guard(s.mux, map[string]bool{a: true}, map[string]bool{"https://" + a: true}, true)
}

// guard refuses requests for other hosts (DNS rebinding) and cross-origin
// writes, and sets the security headers on every response.
func (s *Server) guard(next http.Handler, hosts, origins map[string]bool, lan bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// Svelte components use style attributes, so inline styles are allowed; scripts are not.
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if !hosts[r.Host] {
			writeErr(w, &core.Error{Status: http.StatusMisdirectedRequest, Code: "wrong_host", Message: "This service answers only on its own address.", NextStep: "Open the address that waves open prints."})
			return
		}
		if lan && (r.Header.Get("Authorization") != "" || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, apiPrefix+"/guard/")) {
			// Only a dashboard session comes in over the network. This is a gate attempt, so it is recorded.
			s.core.AuditLANRefused(r.Context(), r.RemoteAddr)
			writeErr(w, &core.Error{Status: http.StatusForbidden, Code: "wrong_scope", Message: "Tokens and agent routes are not accepted on the network address.", NextStep: "Use the dashboard, or the CLI on the computer that runs Waves."})
			return
		}
		if lan && !s.lanCurrent(r.Context()) {
			writeErr(w, &core.Error{Status: http.StatusForbidden, Code: "lan_off", Message: "LAN access is turned off.", NextStep: "Turn it on again in Settings or with: waves lan on <address>, then: waves restart"})
			return
		}
		// The routes that need no sign-in are limited per address: they are what a stranger on the network can reach.
		if lan {
			lim := &s.lim
			if r.URL.Path == apiPrefix+"/health" {
				lim = &s.hlim
			}
			if (lim == &s.hlim || r.URL.Path == apiPrefix+"/auth/consume" || strings.HasPrefix(r.URL.Path, apiPrefix+"/auth/link/")) && !lim.allow(r.RemoteAddr, time.Now()) {
				w.Header().Set("Retry-After", "60")
				writeErr(w, &core.Error{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "Too many requests from this address.", NextStep: "Wait a minute and try again."})
				return
			}
		}

		if o := r.Header.Get("Origin"); o != "" && r.Method != http.MethodGet && r.Method != http.MethodHead && !origins[o] {
			writeErr(w, &core.Error{Status: http.StatusForbidden, Code: "bad_origin", Message: "Requests from other sites are refused.", NextStep: "Use the Waves dashboard."})
			return
		}
		if fs := r.Header.Get("Sec-Fetch-Site"); fs == "cross-site" && r.Method != http.MethodGet {
			writeErr(w, &core.Error{Status: http.StatusForbidden, Code: "bad_origin", Message: "Requests from other sites are refused.", NextStep: "Use the Waves dashboard."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Authenticate resolves the caller from a bearer token or the session cookie.
// For cookie sessions it also returns the CSRF token the request must carry.
func (s *Server) Authenticate(r *http.Request) (core.Principal, string) {
	src := r.RemoteAddr
	if a := r.Header.Get("Authorization"); a != "" {
		tok, ok := strings.CutPrefix(a, "Bearer ")
		if !ok {
			return core.Principal{Kind: core.KindNone, Source: src}, ""
		}
		p, _ := s.core.Bearer(r.Context(), strings.TrimSpace(tok), src)
		if p.Kind == core.KindOperator {
			p.TTY = r.Header.Get(headerTTY) == "1"
		}
		return p, ""
	}
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
		p, csrf, ok := s.core.Session(r.Context(), c.Value, src)
		// A session works only on the listener that made it: over TLS (the network address) it must be a LAN session.
		if ok && (r.TLS != nil) == (p.Via == "lan") {
			return p, csrf
		}
	}
	return core.Principal{Kind: core.KindNone, Source: src}, ""
}

func (s *Server) wrap(rt route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		if write && r.ContentLength != 0 {
			if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
				writeErr(w, &core.Error{Status: http.StatusUnsupportedMediaType, Code: "unsupported", Message: "Requests must be JSON.", NextStep: "Send Content-Type: application/json."})
				return
			}
		}
		p, csrf := s.Authenticate(r)
		err := s.authorize(r, rt, p, csrf, write)
		if err == nil {
			err = rt.h(w, r, p)
		}
		if err != nil {
			// A human-only action tried without a valid passphrase step-up, or while
			// the audit chain is broken, is a gate attempt: record it.
			if e := core.AsError(err); e != nil && (e.Code == "stepup_required" || e.Code == "audit_chain_broken") {
				s.core.AuditStepUpRefused(r.Context(), p, rt.method+" "+rt.path, e.Code+": "+e.Message)
			}
			s.fail(w, r, err)
		}
	})
}

func (s *Server) authorize(r *http.Request, rt route, p core.Principal, csrf string, write bool) error {
	if rt.scope == "none" {
		return nil
	}
	if p.Kind == core.KindNone {
		return &core.Error{Status: http.StatusUnauthorized, Code: "unauthenticated", Message: "Your session ended.", NextStep: "Open a fresh link: waves open."}
	}
	switch rt.scope {
	case "op", "human", "operator_token":
		if !p.IsOperator() || (rt.scope == "operator_token" && p.Kind != core.KindOperator) {
			// Lease, guard and MCP credentials never reach operator or human routes (AH-1, AH-4).
			s.core.AuditRejected(r.Context(), p, rt.method+" "+rt.path)
			return &core.Error{Status: http.StatusForbidden, Code: "wrong_scope", Message: "This credential cannot do that.", NextStep: "Use the dashboard or the CLI as the human operator."}
		}
	case "guard":
		if p.Kind != core.KindGuard {
			s.core.AuditRejected(r.Context(), p, rt.method+" "+rt.path)
			return &core.Error{Status: http.StatusForbidden, Code: "wrong_scope", Message: "Only the guard hook may call this.", NextStep: ""}
		}
	default:
		return fmt.Errorf("route %s has unknown scope %q", rt.path, rt.scope)
	}
	// A human route without an elevation stops here, so a handler cannot
	// silently act with operator scope. Rejecting a task-level approval is
	// the one operator decision on a human route; core checks the rest.
	if rt.scope == "human" && r.Header.Get(headerElev) == "" && rt.path != "/approvals/{id}/decision" {
		return &core.Error{Status: http.StatusForbidden, Code: "stepup_required", Message: "This action needs your approval passphrase.", NextStep: "Enter the approval passphrase and try again."}
	}
	if write && p.Kind == core.KindSession && !core.SameHash(r.Header.Get(headerCSRF), csrf) {
		return &core.Error{Status: http.StatusForbidden, Code: "csrf_failed", Message: "The request did not carry the CSRF token.", NextStep: "Reload the page."}
	}
	return nil
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if e := core.AsError(err); e != nil {
		writeErr(w, e)
		return
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeErr(w, &core.Error{Status: http.StatusRequestEntityTooLarge, Code: "limit_exceeded", Message: "The request body is too large.", NextStep: "Send at most 1 MiB."})
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	id := core.NewID("req")
	s.log.Error("request failed", "request_id", id, "method", r.Method, "path", r.URL.Path, "err", err)
	writeErr(w, &core.Error{Status: http.StatusInternalServerError, Code: "internal", Message: "Something went wrong inside Waves (request " + id + ").", NextStep: "Run waves doctor; the service log has the details."})
}

func writeErr(w http.ResponseWriter, e *core.Error) {
	body := contract.ErrorBody{Error: contract.ErrorDetail{Code: e.Code, Message: e.Message, NextStep: e.NextStep}}
	if v, ok := e.Extra["attempts_left"]; ok {
		body.Error.AttemptsLeft = &v
	}
	if v, ok := e.Extra["retry_after_s"]; ok {
		body.Error.RetryAfterS = &v
		w.Header().Set("Retry-After", strconv.Itoa(v))
	}
	if v, ok := e.Extra["record"]; ok {
		body.Error.Record = &v
	}
	writeJSON(w, e.Status, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

// decode reads a JSON body into v and refuses unknown fields.
func decode(r *http.Request, v any) error {
	if r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return &core.Error{Status: http.StatusBadRequest, Code: "validation_failed", Message: "The request body is not valid: " + jsonProblem(err), NextStep: "Check the fields you sent."}
	}
	return nil
}

func jsonProblem(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "json: "); i >= 0 {
		msg = msg[i+6:]
	}
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return msg
}

// clientOf returns p unchanged: the client (cli or dashboard) follows from
// the credential kind, never from a request header.
func clientOf(_ *http.Request, p core.Principal) core.Principal { return p }

func (s *Server) serveUI(w http.ResponseWriter, r *http.Request) {
	if s.ui == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, "The dashboard was not built into this binary. Build it with: make build\n")
		return
	}
	// Only hashed asset names may be cached for a year.
	if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/licenses/") {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	font := strings.HasSuffix(r.URL.Path, ".woff2")
	if font {
		w.Header().Set("Content-Type", "font/woff2")
	}
	// A woff2 file is compressed already; compressing it again only costs time.
	if !font && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		r.Header.Del("Range")
		w.Header().Set("Vary", "Accept-Encoding")
		gz := &gzipWriter{ResponseWriter: w}
		defer gz.close()
		w = gz
	}
	http.FileServerFS(s.ui).ServeHTTP(w, r)
}

// gzipWriter compresses the dashboard's static files on the fly (they are small).
type gzipWriter struct {
	http.ResponseWriter
	zw *gzip.Writer
}

func (g *gzipWriter) WriteHeader(code int) {
	if code == http.StatusOK {
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
		g.zw = gzip.NewWriter(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if g.zw == nil {
		return g.ResponseWriter.Write(b)
	}
	return g.zw.Write(b)
}

func (g *gzipWriter) close() {
	if g.zw != nil {
		g.zw.Close()
	}
}

// sourceLimit allows a small number of requests a minute from one address (the part of RemoteAddr before the port).
type sourceLimit struct {
	mu sync.Mutex
	m  map[string]*srcWindow
}

type srcWindow struct {
	start time.Time
	n     int
}

const perSourcePerMinute = 30

func (l *sourceLimit) allow(remote string, now time.Time) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	// One IPv6 network (/64) is one source: a device has many addresses in it, and privacy addresses change at will.
	if a, err := netip.ParseAddr(host); err == nil && a.Is6() && !a.Is4In6() {
		host = netip.PrefixFrom(a, 64).Masked().String()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*srcWindow{}
	}
	if len(l.m) > 4096 { // a flood of addresses cannot grow this without bound: drop what has already ended
		for k, w := range l.m {
			if now.Sub(w.start) >= time.Minute {
				delete(l.m, k)
			}
		}
	}
	w := l.m[host]
	if w == nil || now.Sub(w.start) >= time.Minute {
		if w == nil && len(l.m) > 8192 {
			return false // still full of live windows: refuse new sources rather than forget the old ones
		}
		w = &srcWindow{start: now}
		l.m[host] = w
	}
	w.n++
	return w.n <= perSourcePerMinute
}

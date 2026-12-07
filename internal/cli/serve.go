package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	stdlog "log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"waves/internal/api"
	"waves/internal/config"
	"waves/internal/core"
	"waves/internal/events"
	"waves/internal/mcp"
	"waves/internal/store"
)

// UI is the embedded web app; cmd/waves sets it.
var UI fs.FS

// Version is the binary version; cmd/waves sets it.
var Version = "dev"

// openCore opens the database and builds the Core Service.
func openCore(ctx context.Context, d config.Dirs, log *slog.Logger) (*core.Service, *store.DB, *events.Bus, error) {
	if err := d.Ensure(); err != nil {
		return nil, nil, nil, err
	}
	db, err := store.Open(ctx, d.DB())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open database: %w", err)
	}
	bus := events.New()
	c := core.New(core.Options{DB: db, Bus: bus, Dirs: d, Version: Version, Log: log})
	return c, db, bus, nil
}

// serve runs the service in the foreground until SIGINT or SIGTERM.
func serve(ctx context.Context, d config.Dirs) error {
	cfg, err := config.Load(d)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)
	c, db, bus, err := openCore(ctx, d, log)
	if err != nil {
		return err
	}
	defer db.Close()
	defer bus.Close()
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("listen on %s: %w (is another waves running? try: waves status)", cfg.Addr(), err)
	}
	lan, err := prepareLAN(ctx, c, d, cfg.Port, log)
	if err != nil {
		ln.Close()
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := c.Start(ctx); err != nil {
		ln.Close()
		lan.close()
		return err
	}
	defer c.Stop()
	srv := api.New(c, cfg.Port, UI, log)
	if lan != nil {
		srv.EnableLAN(lan.host, lan.fingerprint)
	}
	mh := mcp.Handler(c)
	for _, m := range []string{"GET", "POST", "DELETE"} {
		srv.Mount(m+" /mcp", mh)
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	if err := config.WriteSecret(d.PIDFile(), []byte(fmt.Sprintf("%d\n", os.Getpid()))); err != nil {
		log.Warn("write pid file", "err", err)
	}
	defer os.Remove(d.PIDFile())
	errc := make(chan error, 2)
	go func() { errc <- hs.Serve(ln) }()
	var ls *http.Server
	if lan != nil {
		ls = &http.Server{Handler: srv.LANHandler(), TLSConfig: lan.tls, ReadHeaderTimeout: hs.ReadHeaderTimeout, ReadTimeout: hs.ReadTimeout, WriteTimeout: hs.WriteTimeout,
			IdleTimeout: hs.IdleTimeout, BaseContext: hs.BaseContext,
			ErrorLog: stdlog.New(io.Discard, "", 0)} // a failed handshake from the network is not worth a line in service.log each time
		go func() { errc <- ls.ServeTLS(lan.ln, "", "") }()
		log.Info("waves answers on the local network", "addr", "https://"+lan.ln.Addr().String(), "certificate_sha256", lan.fingerprint)
	}
	log.Info("waves is running", "addr", "http://"+cfg.Addr(), "version", Version)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shut); err != nil {
		log.Warn("shutdown", "err", err)
	}
	if ls != nil {
		shutLAN, cancelLAN := context.WithTimeout(context.Background(), 5*time.Second) // its own time: streams on loopback may use all of the first
		defer cancelLAN()
		if err := ls.Shutdown(shutLAN); err != nil {
			log.Warn("shutdown LAN listener", "err", err)
		}
	}
	log.Info("waves stopped")
	return nil
}

// lanListener is the TLS listener on the LAN address, ready to serve.
type lanListener struct {
	ln          net.Listener
	tls         *tls.Config
	host        string
	fingerprint string
}

func (l *lanListener) close() {
	if l != nil {
		l.ln.Close()
	}
}

// prepareLAN opens the LAN listener when LAN access is on. A certificate or listener that cannot be made is an
// error that stops the service: the LAN is never served without TLS. An address that is not on this computer
// (the network changed) only leaves the LAN off, so the owner can still open Waves and fix the setting.
func prepareLAN(ctx context.Context, c *core.Service, d config.Dirs, port int, log *slog.Logger) (*lanListener, error) {
	on, host := c.LANSetting(ctx)
	if !on {
		return nil, nil
	}
	if !core.OnThisMachine(host) {
		log.Warn("LAN access is on but this computer has no such address; the LAN stays off until it is fixed", "lan_host", host)
		return nil, nil
	}
	cert, fp, err := config.LANCertificate(d, host, time.Now())
	if err != nil {
		return nil, fmt.Errorf("LAN access is on but its certificate could not be made, so Waves will not start: %w", err)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("LAN access is on but %s cannot be opened, so Waves will not start: %w", addr, err)
	}
	return &lanListener{ln: ln, host: host, fingerprint: fp, tls: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}}, nil
}

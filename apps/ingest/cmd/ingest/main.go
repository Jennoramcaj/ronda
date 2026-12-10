// Command ingest receives Sentry envelopes and writes events, issues and
// client outcomes to Postgres (docs/architecture.md, "Ingestion").
package main

import (
	// Check-ins name the time zone of their monitor, and the distroless image
	// has no zoneinfo: the database is in the binary.
	_ "time/tzdata"

	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ronda/ingest/internal/batch"
	"ronda/ingest/internal/config"
	"ronda/ingest/internal/projects"
	"ronda/ingest/internal/server"
	"ronda/ingest/internal/store"
)

// version is the tag or commit of the build, set at link time with
// -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if os.Getenv("RONDA_LOG_FORMAT") == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	}
	slog.Info("ingest starting", "version", version)
	if err := run(); err != nil {
		slog.Error("ingest stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	keys := &projects.Cache{}
	buf := batch.New(db, batch.Options{
		MaxRows: cfg.BufferRows, MaxBytes: cfg.BufferBytes, FlushRows: cfg.FlushRows,
		Interval: cfg.FlushInterval, Retries: cfg.WriteRetries,
	})
	srv := server.New(cfg, keys, buf)
	httpServer := server.HTTPServer(cfg.Addr, srv.Handler())

	// Background work stops after the HTTP server, so nothing in flight is lost.
	workCtx, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		if start(ctx, db, keys) != nil {
			return
		}
		srv.SetReady()
		slog.Info("ingest ready", "addr", cfg.Addr)
		go keys.Refresh(workCtx, db, cfg.KeyRefresh)
		go every(workCtx, time.Minute, func() { srv.LogStats(); srv.Prune() })
		buf.Run(workCtx)
	}()

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.ListenAndServe() }()
	slog.Info("ingest listening", "addr", cfg.Addr)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down", "timeout", cfg.ShutdownWait)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownWait)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Warn("closing connections", "error", err)
	}
	stopWork()
	<-flushed
	buf.Flush(shutdownCtx)
	srv.LogStats()
	return nil
}

// start waits for the schema and loads the keys, retrying with backoff,
// until it succeeds or ctx ends.
func start(ctx context.Context, db *store.Store, keys *projects.Cache) error {
	wait := time.Second
	for {
		err := db.CheckSchema(ctx)
		if err == nil {
			err = keys.Load(ctx, db)
		}
		if err == nil {
			return nil
		}
		slog.Warn("waiting for the database schema", "error", err, "retry_in", wait)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 30*time.Second)
	}
}

func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

// healthcheck asks the local ingest for /healthz, for the container's
// healthcheck: the image has no shell or curl. It exits 0 when ingest is ready.
func healthcheck() int {
	addr := os.Getenv("RONDA_INGEST_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8090"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "RONDA_INGEST_ADDR:", err)
		return 1
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "/healthz answered", res.Status)
		return 1
	}
	return 0
}

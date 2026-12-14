package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/services"
	"app/support/version"
)

// The container's processes (docs/architecture.md, "Processi"). Laravel Go
// can't run a command from another one's code, so these run the same binary
// with `migrate --force`, then replace themselves with the long-running
// command: the container's main process then gets SIGTERM directly and stops
// the framework's way. With web and worker starting together, the
// framework's migration lock runs each migration once.

// StartWeb migrates and serves the dashboard.
type StartWeb struct{}

func (*StartWeb) Name() string        { return "ronda:web" }
func (*StartWeb) Description() string { return "Migrate the database, then serve the dashboard" }

func (*StartWeb) Run(ctx context.Context, c *console.Console) error {
	return migrateThenExec(ctx, "web", "serve")
}

// StartWorker migrates and runs the queue worker, where the alert ticks run.
type StartWorker struct{}

func (*StartWorker) Name() string { return "ronda:worker" }
func (*StartWorker) Description() string {
	return "Migrate the database, then run the queue worker and its ticks"
}

func (*StartWorker) Run(ctx context.Context, c *console.Console) error {
	return migrateThenExec(ctx, "worker", "queue:work")
}

func migrateThenExec(ctx context.Context, process, command string) error {
	slog.InfoContext(ctx, "ronda starting", "process", process, "version", version.Version)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	migrate := exec.CommandContext(ctx, self, "migrate", "--force")
	migrate.Stdout, migrate.Stderr = os.Stdout, os.Stderr
	if err := migrate.Run(); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return syscall.Exec(self, []string{self, command}, os.Environ())
}

// HeartbeatKey is where the worker's tick writes the time it last ran.
const HeartbeatKey = "ronda:worker:heartbeat"

// HeartbeatMaxAge is how old the heartbeat may be before the worker counts as stuck.
const HeartbeatMaxAge = 2 * time.Minute

func heartbeat(ctx context.Context) error {
	return cache.Put(ctx, HeartbeatKey, date.Now(ctx).Unix(), 10*time.Minute)
}

// Healthcheck is the container healthcheck: there is no shell or curl in the image.
type Healthcheck struct {
	web, worker, mcp bool
}

func (*Healthcheck) Name() string { return "ronda:healthcheck" }
func (*Healthcheck) Description() string {
	return "Check the database and the web server, the worker or the MCP server"
}

func (h *Healthcheck) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&h.web, "web", false, "Check the web server's /healthz")
	flags.BoolVar(&h.worker, "worker", false, "Check that the worker's ticks ran in the last 2 minutes")
	flags.BoolVar(&h.mcp, "mcp", false, "Check the MCP server's /healthz")
}

func (h *Healthcheck) Run(ctx context.Context, c *console.Console) error {
	if n := btoi(h.web) + btoi(h.worker) + btoi(h.mcp); n != 1 {
		return errors.New("pass one of --web, --worker or --mcp")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := db.SelectOne[int](ctx, "select 1"); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if h.web {
		cfg := config.From(ctx)
		port := cfg.Server.Port
		if port == 0 {
			port = 8000
		}
		return checkHealthz(ctx, "web", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), cfg.App.URL)
	}
	if h.mcp {
		s := services.From(ctx)
		_, port, err := net.SplitHostPort(s.MCPAddr)
		if err != nil {
			return fmt.Errorf("RONDA_MCP_ADDR: %w", err)
		}
		return checkHealthz(ctx, "mcp", net.JoinHostPort("127.0.0.1", port), s.MCPURL)
	}
	at, ok, err := cache.Get[int64](ctx, HeartbeatKey)
	if err != nil {
		return fmt.Errorf("heartbeat: %w", err)
	}
	if !ok {
		return errors.New("the worker has written no heartbeat yet")
	}
	if age := date.Now(ctx).Sub(time.Unix(at, 0)); age > HeartbeatMaxAge {
		return fmt.Errorf("the worker's last heartbeat is %s old", age.Round(time.Second))
	}
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// checkHealthz asks a local server for /healthz with the host of its public
// URL, the only one a production server answers.
func checkHealthz(ctx context.Context, name, addr, publicURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return err
	}
	if u, err := url.Parse(publicURL); err == nil && u.Host != "" {
		req.Host = u.Host
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: /healthz answered %d", name, res.StatusCode)
	}
	return nil
}

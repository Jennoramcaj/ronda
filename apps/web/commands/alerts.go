package commands

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"app/actions"
)

// Alert work runs in ticks of the queue workers only, never in the web
// server (docs/architecture.md, "Worker"). Several workers may tick at once:
// each takes its rows with FOR UPDATE SKIP LOCKED.
var Ticks = []laravel.Tick{
	{Name: "alerts.outbox", Every: 10 * time.Second, Jitter: 2 * time.Second, When: inWorker, Run: processOutbox},
	{Name: "alerts.deliver", Every: 10 * time.Second, Jitter: 2 * time.Second, When: inWorker, Run: deliverAlerts},
	{Name: "alerts.prune", Every: time.Hour, Jitter: 5 * time.Minute, When: inWorker, Run: actions.PruneDeliveries},
	// The worker's healthcheck reads this heartbeat (ronda:healthcheck --worker).
	{Name: "worker.heartbeat", Every: 30 * time.Second, Immediately: true, When: inWorker, Run: heartbeat},
}

// Per tick: at most this many deliveries, within this time.
const (
	deliveriesPerTick = 25
	deliverTimeout    = 60 * time.Second
)

func inWorker(host laravel.Host) bool { return host.IsWorker() }

func processOutbox(ctx context.Context) error {
	_, err := actions.ProcessOutbox(ctx, actions.OutboxBatch)
	return err
}

func deliverAlerts(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	_, err := actions.DeliverDue(ctx, deliveriesPerTick)
	return err
}

// RunAlerts runs the alert ticks once, for debugging and end-to-end tests:
// the outbox, then the deliveries that are due.
type RunAlerts struct{}

func (*RunAlerts) Name() string { return "ronda:alerts:run" }
func (*RunAlerts) Description() string {
	return "Turn the issue outbox into alert deliveries and send the due ones, once"
}

func (*RunAlerts) Run(ctx context.Context, c *console.Console) error {
	lines, err := actions.ProcessOutbox(ctx, actions.OutboxBatch)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	sent, err := actions.DeliverDue(ctx, deliveriesPerTick)
	if err != nil {
		return err
	}
	c.Infof("%d outbox lines, %d deliveries attempted", lines, sent)
	return nil
}

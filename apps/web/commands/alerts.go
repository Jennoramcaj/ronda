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
	{Name: "api.prune", Every: time.Hour, Jitter: 5 * time.Minute, When: inWorker, Run: actions.PruneAPIKeyCalls},
	{Name: "monitors.evaluate", Every: 30 * time.Second, Jitter: 3 * time.Second, When: inWorker, Run: evaluateMonitors},
	// Hourly, to prune weekly whatever the worker's restarts (actions.PruneSpanGroupsWeekly).
	{Name: "span_groups.prune", Every: time.Hour, Jitter: 5 * time.Minute, When: inWorker, Run: actions.PruneSpanGroupsWeekly},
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
	if _, err := actions.ProcessOutbox(ctx, actions.OutboxBatch); err != nil {
		return err
	}
	_, err := actions.ProcessMonitorOutbox(ctx, actions.OutboxBatch)
	return err
}

// evaluateMonitors evaluates batches until one comes back short, within
// half the tick's interval: more monitors due than a batch wait one tick,
// not until the next ones fall due.
func evaluateMonitors(ctx context.Context) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		n, err := actions.EvaluateMonitors(ctx, actions.MonitorBatch)
		if err != nil || n < actions.MonitorBatch || time.Now().After(deadline) {
			return err
		}
	}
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
	return "Evaluate the monitors, turn the outboxes into alert deliveries and send the due ones, once"
}

func (*RunAlerts) Run(ctx context.Context, c *console.Console) error {
	monitors, err := actions.EvaluateMonitors(ctx, actions.MonitorBatch)
	if err != nil {
		return err
	}
	lines, err := actions.ProcessOutbox(ctx, actions.OutboxBatch)
	if err != nil {
		return err
	}
	monitorLines, err := actions.ProcessMonitorOutbox(ctx, actions.OutboxBatch)
	if err != nil {
		return err
	}
	lines += monitorLines
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	sent, err := actions.DeliverDue(ctx, deliveriesPerTick)
	if err != nil {
		return err
	}
	c.Infof("%d monitors evaluated, %d outbox lines, %d deliveries attempted", monitors, lines, sent)
	return nil
}

// Package batch buffers events, traces and client outcomes in memory, within fixed
// limits, and writes them to the store every interval or when enough rows
// wait (docs/architecture.md, "Elaborazione nell'ingestion").
package batch

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"ronda/ingest/internal/store"
)

var (
	ErrFull        = errors.New("batch: buffer full")
	ErrUnavailable = errors.New("batch: database unavailable")
)

type Writer interface {
	Write(context.Context, []store.Row, []store.Items, map[store.OutcomeKey]int64) (store.Result, error)
	Ping(context.Context) error
}

type Options struct {
	MaxRows, MaxBytes, FlushRows int
	Interval                     time.Duration
	Retries                      int
}

type Buffer struct {
	opt Options
	w   Writer

	// MaxRows and FlushRows count events plus item rows: a transaction with
	// 50 spans is 51, a log item with 100 logs is 100.
	mu        sync.Mutex
	rows      []store.Row
	traces    []store.Items
	traceRows int
	bytes     int
	outcomes  map[store.OutcomeKey]int64
	// perProject counts each project's queued rows (overShare): a project
	// sending more than the writer keeps up with gets the 503s, not the others
	// (docs/security-review.md, ingest 3).
	perProject map[int64]int

	down atomic.Bool   // the last write failed: refuse new data until the database answers
	kick chan struct{} // FlushRows reached

	// Totals since the process started, for the log and /metrics.
	Written, Dropped, DroppedBatches   atomic.Int64
	TraceRowsWritten, TraceRowsDropped atomic.Int64
}

func New(w Writer, opt Options) *Buffer {
	return &Buffer{opt: opt, w: w, outcomes: map[store.OutcomeKey]int64{}, perProject: map[int64]int{}, kick: make(chan struct{}, 1)}
}

func rowSize(r store.Row) int {
	return len(r.Payload) + len(r.User) + len(r.Title) + len(r.Culprit) + 256
}

func traceSize(t store.Items) int {
	n := 0
	for _, x := range t.Transactions {
		n += len(x.Payload) + len(x.User) + len(x.Name) + 256
	}
	for _, sp := range t.Spans {
		n += len(sp.Description) + len(sp.SegmentName) + len(sp.Op) + 192
	}
	n += len(t.CheckIns) * 512
	for _, l := range t.Logs {
		n += len(l.Body) + len(l.Template) + 64*len(l.Attributes) + 256
	}
	return n
}

// overShare reports whether n more rows of a project would take more than
// its share: past a quarter of MaxRows, a project adds only while the buffer
// stays under three quarters full. A project alone uses up to three quarters,
// and a project flooding ingest leaves the last quarter to the others
// (docs/security-review.md, ingest 3). A project with nothing queued may
// always add, so an envelope larger than a quarter is not refused forever.
func (b *Buffer) overShare(projectID int64, n int) bool {
	queued := b.perProject[projectID]
	if queued == 0 || queued+n <= max(1, b.opt.MaxRows/4) {
		return false
	}
	return len(b.rows)+b.traceRows+n > b.opt.MaxRows*3/4
}

// Down reports whether the last write failed, so new data is refused until
// the database answers again.
func (b *Buffer) Down() bool { return b.down.Load() }

// AddEvent queues one event, or fails with ErrFull or ErrUnavailable.
func (b *Buffer) AddEvent(r store.Row) error {
	if b.down.Load() {
		return ErrUnavailable
	}
	size := rowSize(r)
	b.mu.Lock()
	if len(b.rows)+b.traceRows >= b.opt.MaxRows || b.bytes+size > b.opt.MaxBytes || b.overShare(r.ProjectID, 1) {
		b.mu.Unlock()
		return ErrFull
	}
	b.rows = append(b.rows, r)
	b.bytes += size
	b.perProject[r.ProjectID]++
	full := len(b.rows)+b.traceRows >= b.opt.FlushRows
	b.mu.Unlock()
	b.kickIf(full)
	return nil
}

// AddItems queues the transactions, spans, check-ins and logs of one
// envelope, or fails with ErrFull or ErrUnavailable.
func (b *Buffer) AddItems(t store.Items) error {
	if b.down.Load() {
		return ErrUnavailable
	}
	size, n := traceSize(t), t.Rows()
	b.mu.Lock()
	if len(b.rows)+b.traceRows+n > b.opt.MaxRows || b.bytes+size > b.opt.MaxBytes || b.overShare(t.ProjectID, n) {
		b.mu.Unlock()
		return ErrFull
	}
	b.traces = append(b.traces, t)
	b.traceRows += n
	b.bytes += size
	b.perProject[t.ProjectID] += n
	full := len(b.rows)+b.traceRows >= b.opt.FlushRows
	b.mu.Unlock()
	b.kickIf(full)
	return nil
}

func (b *Buffer) unqueue(projectID int64, n int) {
	if b.perProject[projectID] -= n; b.perProject[projectID] <= 0 {
		delete(b.perProject, projectID)
	}
}

func (b *Buffer) kickIf(full bool) {
	if full {
		select {
		case b.kick <- struct{}{}:
		default:
		}
	}
}

// AddOutcomes adds client report counts. Distinct keys count against MaxRows.
func (b *Buffer) AddOutcomes(counts map[store.OutcomeKey]int64) error {
	if b.down.Load() {
		return ErrUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	added := 0
	for k := range counts {
		if _, ok := b.outcomes[k]; !ok {
			added++
		}
	}
	if len(b.outcomes)+added > b.opt.MaxRows {
		return ErrFull
	}
	for k, q := range counts {
		b.outcomes[k] = min(b.outcomes[k]+q, store.MaxQuantity)
	}
	return nil
}

// Run flushes until ctx ends. Call Flush afterwards to drain what is left.
func (b *Buffer) Run(ctx context.Context) {
	t := time.NewTicker(b.opt.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-b.kick:
		}
		if b.down.Load() && b.w.Ping(ctx) == nil {
			b.down.Store(false)
			slog.Info("database reachable again, accepting events")
		}
		b.Flush(ctx)
	}
}

// Flush writes everything buffered, about FlushRows rows at a time: events
// first, then whole traces up to what is left of FlushRows (at least one).
func (b *Buffer) Flush(ctx context.Context) {
	for {
		b.mu.Lock()
		n := min(len(b.rows), b.opt.FlushRows)
		rows := b.rows[:n:n]
		b.rows = b.rows[n:]
		for _, r := range rows {
			b.bytes -= rowSize(r)
			b.unqueue(r.ProjectID, 1)
		}
		budget, k := b.opt.FlushRows-n, 0
		for k < len(b.traces) && (k == 0 && n == 0 || budget >= b.traces[k].Rows()) {
			budget -= b.traces[k].Rows()
			k++
		}
		traces := b.traces[:k:k]
		b.traces = b.traces[k:]
		traceRows := 0
		for _, t := range traces {
			traceRows += t.Rows()
			b.bytes -= traceSize(t)
			b.unqueue(t.ProjectID, t.Rows())
		}
		b.traceRows -= traceRows
		if len(b.traces) == 0 {
			b.traces = nil
		}
		var outcomes map[store.OutcomeKey]int64
		if len(b.outcomes) > 0 {
			outcomes, b.outcomes = b.outcomes, map[store.OutcomeKey]int64{}
		}
		if len(b.rows) == 0 {
			b.rows = nil // let the backing array go
		}
		b.mu.Unlock()

		if len(rows) == 0 && len(traces) == 0 && outcomes == nil {
			return
		}
		b.write(ctx, rows, traces, traceRows, outcomes)
	}
}

// write tries 1+Retries times, then drops the batch: never block forever.
// A failure the database gives for the rows themselves (store.Refused: a
// value Postgres refuses, a project deleted while its key was cached), while
// it answers a ping, is the batch's own fault: the batch is written in parts
// instead, and only what the database refuses is dropped. One project's hostile row must not cost the other projects' rows
// of the batch, nor put ingest in 503 (docs/security-review.md, ingest 1).
func (b *Buffer) write(ctx context.Context, rows []store.Row, traces []store.Items, traceRows int, outcomes map[store.OutcomeKey]int64) {
	var err error
	for attempt := 0; attempt <= b.opt.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(100<<attempt) * time.Millisecond):
			}
		}
		var res store.Result
		if res, err = b.w.Write(ctx, rows, traces, outcomes); err == nil {
			b.down.Store(false)
			b.Written.Add(int64(len(rows)))
			b.TraceRowsWritten.Add(int64(traceRows))
			if res.NewIssues > 0 || res.Regressed > 0 {
				slog.Info("batch written", "events", len(rows), "inserted", res.Inserted, "new_issues", res.NewIssues, "regressed", res.Regressed)
			}
			return
		}
		if store.Refused(err) && ctx.Err() == nil && b.w.Ping(ctx) == nil {
			b.apart(ctx, part{rows, traces, outcomes}, err)
			return
		}
		if !b.down.Swap(true) {
			slog.Error("writing a batch failed, refusing new events until the database answers", "error", err)
		}
		if ctx.Err() != nil && attempt > 0 {
			break // shutting down: one retry is all the time we have
		}
	}
	b.Dropped.Add(int64(len(rows)))
	b.TraceRowsDropped.Add(int64(traceRows))
	b.DroppedBatches.Add(1)
	slog.Error("dropping batch after retries", "events", len(rows), "trace_rows", traceRows, "outcome_keys", len(outcomes), "error", err)
}

// part is some of a batch: events, the items of some envelopes, outcomes.
type part struct {
	rows     []store.Row
	traces   []store.Items
	outcomes map[store.OutcomeKey]int64
}

func (p part) traceRows() int {
	n := 0
	for _, t := range p.traces {
		n += t.Rows()
	}
	return n
}

// split divides a part by kind, then in halves, down to one event, the items
// of one envelope, or one outcome key; nil when it is one of those already.
func (p part) split() []part {
	var kinds []part
	if len(p.rows) > 0 {
		kinds = append(kinds, part{rows: p.rows})
	}
	if len(p.traces) > 0 {
		kinds = append(kinds, part{traces: p.traces})
	}
	if len(p.outcomes) > 0 {
		kinds = append(kinds, part{outcomes: p.outcomes})
	}
	switch {
	case len(kinds) > 1:
		return kinds
	case len(p.rows) > 1:
		return []part{{rows: p.rows[:len(p.rows)/2]}, {rows: p.rows[len(p.rows)/2:]}}
	case len(p.traces) > 1:
		return []part{{traces: p.traces[:len(p.traces)/2]}, {traces: p.traces[len(p.traces)/2:]}}
	case len(p.outcomes) > 1:
		a, b := map[store.OutcomeKey]int64{}, map[store.OutcomeKey]int64{}
		for k, q := range p.outcomes {
			if len(a) < len(p.outcomes)/2 {
				a[k] = q
			} else {
				b[k] = q
			}
		}
		return []part{{outcomes: a}, {outcomes: b}}
	}
	return nil
}

// apart writes a part the database refused, piece by piece: each piece in
// its own transaction, the refused ones split again. A refused event or
// envelope is dropped and logged; nothing of it was written, since a failed
// transaction rolls back whole.
func (b *Buffer) apart(ctx context.Context, p part, cause error) {
	pieces := p.split()
	if pieces == nil {
		b.Dropped.Add(int64(len(p.rows)))
		b.TraceRowsDropped.Add(int64(p.traceRows()))
		projectID := int64(0)
		if len(p.rows) > 0 {
			projectID = p.rows[0].ProjectID
		} else if len(p.traces) > 0 {
			projectID = p.traces[0].ProjectID
		}
		slog.Error("dropping rows the database refused", "project", projectID, "events", len(p.rows),
			"trace_rows", p.traceRows(), "outcome_keys", len(p.outcomes), "error", cause)
		return
	}
	for _, q := range pieces {
		if _, err := b.w.Write(ctx, q.rows, q.traces, q.outcomes); err != nil {
			b.apart(ctx, q, err)
			continue
		}
		b.Written.Add(int64(len(q.rows)))
		b.TraceRowsWritten.Add(int64(q.traceRows()))
	}
}

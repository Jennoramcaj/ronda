package batch

import (
	"context"
	"errors"
	"testing"
	"time"

	"ronda/ingest/internal/store"
	"ronda/telemetry/event"
)

type countingWriter struct {
	batches [][2]int // events and trace rows of each write
}

func (w *countingWriter) Write(_ context.Context, rows []store.Row, traces []store.Items, _ map[store.OutcomeKey]int64) (store.Result, error) {
	n := 0
	for _, t := range traces {
		n += t.Rows()
	}
	w.batches = append(w.batches, [2]int{len(rows), n})
	return store.Result{}, nil
}

func (w *countingWriter) Ping(context.Context) error { return nil }

func trace(spans int) store.Items {
	return store.Items{Transactions: []*event.Transaction{{Payload: []byte("{}")}}, Spans: make([]event.Span, spans)}
}

func TestTracesCountTheirRows(t *testing.T) {
	w := &countingWriter{}
	b := New(w, Options{MaxRows: 120, MaxBytes: 1 << 20, FlushRows: 60, Interval: time.Hour})

	// 1 transaction + 50 spans = 51 rows: two fit in 120, a third doesn't.
	// Each of another project: a project alone gets a quarter of the buffer.
	for i := range 2 {
		it := trace(50)
		it.ProjectID = int64(i + 1)
		if err := b.AddItems(it); err != nil {
			t.Fatalf("trace %d: %v", i, err)
		}
	}
	third := trace(50)
	third.ProjectID = 3
	if err := b.AddItems(third); !errors.Is(err, ErrFull) {
		t.Fatalf("third trace: %v, want ErrFull", err)
	}
	if err := b.AddEvent(store.Row{ProjectID: 4}); err != nil {
		t.Fatalf("an event still fits: %v", err)
	}

	// FlushRows 60: the event with one trace (52 rows), then the other trace.
	b.Flush(context.Background())
	if len(w.batches) != 2 || w.batches[0] != [2]int{1, 51} || w.batches[1] != [2]int{0, 51} {
		t.Errorf("batches %v, want [[1 51] [0 51]]", w.batches)
	}
	if b.traceRows != 0 || b.bytes != 0 || b.TraceRowsWritten.Load() != 102 {
		t.Errorf("after flush: %d rows, %d bytes, %d written", b.traceRows, b.bytes, b.TraceRowsWritten.Load())
	}
}

func TestATraceLargerThanFlushRowsIsWrittenAlone(t *testing.T) {
	w := &countingWriter{}
	b := New(w, Options{MaxRows: 2000, MaxBytes: 1 << 20, FlushRows: 100, Interval: time.Hour})
	if err := b.AddItems(trace(1000)); err != nil {
		t.Fatal(err)
	}
	b.Flush(context.Background())
	if len(w.batches) != 1 || w.batches[0] != [2]int{0, 1001} {
		t.Errorf("batches %v", w.batches)
	}
}

// One project can't fill the buffer the projects share: past a quarter of
// it, it adds only while the buffer is under three quarters full, so the
// last quarter stays for the others (docs/security-review.md, ingest 3).
func TestAProjectLeavesAQuarterOfTheBufferToTheOthers(t *testing.T) {
	b := New(&countingWriter{}, Options{MaxRows: 400, MaxBytes: 1 << 20, FlushRows: 1000, Interval: time.Hour})
	project := func(id int64, spans int) store.Items {
		it := trace(spans)
		it.ProjectID = id
		return it
	}
	for i := range 3 { // 300 rows: alone, a project uses three quarters
		if err := b.AddItems(project(1, 99)); err != nil {
			t.Fatalf("project 1, trace %d: %v", i, err)
		}
	}
	if err := b.AddItems(project(1, 0)); !errors.Is(err, ErrFull) {
		t.Errorf("project 1 past three quarters: %v, want ErrFull", err)
	}
	if err := b.AddEvent(store.Row{ProjectID: 1}); !errors.Is(err, ErrFull) {
		t.Errorf("an event of project 1 past three quarters: %v, want ErrFull", err)
	}
	if err := b.AddItems(project(2, 98)); err != nil { // the last quarter is the others'
		t.Errorf("project 2: %v", err)
	}
	if err := b.AddEvent(store.Row{ProjectID: 3}); err != nil {
		t.Errorf("an event of project 3: %v", err)
	}
	b.Flush(context.Background())
	if err := b.AddItems(project(1, 99)); err != nil {
		t.Errorf("project 1 after a flush: %v", err)
	}
}

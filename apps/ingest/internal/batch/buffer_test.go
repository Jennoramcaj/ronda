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
	for i := range 2 {
		if err := b.AddItems(trace(50)); err != nil {
			t.Fatalf("trace %d: %v", i, err)
		}
	}
	if err := b.AddItems(trace(50)); !errors.Is(err, ErrFull) {
		t.Fatalf("third trace: %v, want ErrFull", err)
	}
	if err := b.AddEvent(store.Row{}); err != nil {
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

package telemetry

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
)

// fixtureTrace reads envelopes of fixtures/envelopes the way ingest does
// (ronda/telemetry/event) into what the database would hold of their
// trace: transactions, spans with their groups, events. project is per file.
func fixtureTrace(t *testing.T, files map[string]int64) TraceData {
	t.Helper()
	var d TraceData
	for file, project := range files {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "envelopes", file))
		if err != nil {
			t.Fatal(err)
		}
		env, err := envelope.Parse(data, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range env.Items {
			var txs []*event.Transaction
			var spans []event.Span
			switch it.Type {
			case "transaction":
				tx, err := event.ParseTransaction(it.Payload, env.Header.SampleRate(), event.DefaultLimits)
				if err != nil {
					t.Fatal(err)
				}
				txs, spans = []*event.Transaction{tx}, tx.Spans
			case "span":
				txs, spans, _, err = event.ParseSpans(it.Payload, env.Header.SampleRate(), event.DefaultLimits)
				if err != nil {
					t.Fatal(err)
				}
			case "event":
				e, err := event.Parse(it.Payload, env.Header.EventID, event.DefaultLimits)
				if err != nil {
					t.Fatal(err)
				}
				d.Events = append(d.Events, traceEvent{ProjectID: project, EventID: hex.EncodeToString(e.ID[:]), TS: e.Timestamp,
					Title: e.Title, Level: e.Level, SpanID: spanIDOf(e.Payload)})
			}
			for _, x := range txs {
				d.Transactions = append(d.Transactions, traceTx{ProjectID: project, TS: x.Start, SegmentID: int64(x.SegmentID),
					Parent: parentOf(x.Payload), Name: x.Name, Op: x.Op, Status: x.Status, HTTPMethod: x.HTTPMethod,
					DurationMS: x.DurationMS, Payload: x.Payload})
			}
			for _, s := range spans {
				ts := traceSpan{ProjectID: project, TS: s.Start, SegmentID: int64(s.SegmentID), SpanID: int64(s.SpanID),
					Op: s.Op, GroupHash: s.GroupHash, Description: s.Description, Status: s.Status, DurationMS: s.DurationMS}
				if s.ParentSpanID != 0 {
					p := int64(s.ParentSpanID)
					ts.Parent = &p
				}
				d.Spans = append(d.Spans, ts)
			}
		}
	}
	return d
}

// parentOf reads the parent span id of a stored transaction payload, as
// LoadTrace does in SQL: contexts.trace of a transaction item, the top level
// of a span v2 segment.
func parentOf(payload []byte) string {
	var m struct {
		Contexts struct {
			Trace struct {
				Parent string `json:"parent_span_id"`
			} `json:"trace"`
		} `json:"contexts"`
		Parent string `json:"parent_span_id"`
	}
	jsonUnmarshal(payload, &m)
	if m.Contexts.Trace.Parent != "" {
		return m.Contexts.Trace.Parent
	}
	return m.Parent
}

func spanIDOf(payload []byte) string {
	var m struct {
		Contexts struct {
			Trace struct {
				SpanID string `json:"span_id"`
			} `json:"trace"`
		} `json:"contexts"`
	}
	jsonUnmarshal(payload, &m)
	return m.Contexts.Trace.SpanID
}

// all walks the rows and the members of the collapsed ones.
func all(rows []WaterfallRow) []WaterfallRow {
	var out []WaterfallRow
	for _, r := range rows {
		out = append(out, r)
		out = append(out, all(r.Members)...)
	}
	return out
}

func TestFixtureTraces(t *testing.T) {
	const laravel, vue = "sentry.php.laravel/4.31.0/", "sentry.javascript.vue/11.23.0/"

	t.Run("n-plus-one collapses the 12 queries", func(t *testing.T) {
		v := BuildTrace("x", fixtureTrace(t, map[string]int64{laravel + "n-plus-one-transaction.envelope": 1}))
		i := slices.IndexFunc(v.Rows, func(r WaterfallRow) bool { return r.Repeat > 0 })
		if i < 0 || v.Rows[i].Repeat != 12 || len(v.Rows[i].Members) != 12 || v.Missing != 0 {
			t.Fatalf("collapsed row %+v, missing %d", v.Rows[max(i, 0)], v.Missing)
		}
		if got := v.Rows[i].Description; got != "select * from `posts` where `posts`.`author_id` = ? and `posts`.`author_id` is not null" {
			t.Errorf("collapsed query %q", got)
		}
	})

	t.Run("unhandled-exception marks the event's span", func(t *testing.T) {
		d := fixtureTrace(t, map[string]int64{laravel + "unhandled-exception-transaction.envelope": 1, laravel + "unhandled-exception-event.envelope": 1})
		if len(d.Events) != 1 || d.Events[0].SpanID == "" {
			t.Fatalf("events %+v", d.Events)
		}
		v := BuildTrace("x", d)
		marked := slices.IndexFunc(all(v.Rows), func(r WaterfallRow) bool { return len(r.Errors) > 0 })
		if v.Errors != 1 || marked < 0 || all(v.Rows)[marked].ID != d.Events[0].SpanID {
			t.Errorf("errors %d, marked row %d, want the span %s", v.Errors, marked, d.Events[0].SpanID)
		}
	})

	t.Run("frontend to backend, static and streaming", func(t *testing.T) {
		for _, files := range []map[string]int64{
			{vue + "distributed-transaction.envelope": 2, laravel + "distributed-transaction.envelope": 1},
			{vue + "distributed-stream-span.envelope": 2, laravel + "distributed-stream-transaction.envelope": 1},
		} {
			v := BuildTrace("x", fixtureTrace(t, files))
			rows := all(v.Rows)
			client := slices.IndexFunc(rows, func(r WaterfallRow) bool { return r.Op == "http.client" && r.ProjectID == 2 })
			backend := slices.IndexFunc(rows, func(r WaterfallRow) bool { return r.Kind == "transaction" && r.ProjectID == 1 })
			if client < 0 || backend != client+1 || rows[backend].Depth != rows[client].Depth+1 || rows[0].ProjectID != 2 || rows[0].Depth != 0 {
				t.Errorf("%v: http.client at %d, backend root at %d: %+v", files, client, backend, shapeOps(rows))
			}
			if slices.ContainsFunc(rows, func(r WaterfallRow) bool { return r.ParentMissing }) {
				t.Errorf("%v: a span without its parent", files)
			}
		}
	})

	t.Run("Vue static and streaming have the same tree", func(t *testing.T) {
		static := BuildTrace("x", fixtureTrace(t, map[string]int64{vue + "pageload-transaction.envelope": 2}))
		stream := BuildTrace("x", fixtureTrace(t, map[string]int64{vue + "pageload-stream-span.envelope": 2}))
		if a, b := treeOps(all(static.Rows)), treeOps(all(stream.Rows)); fmt.Sprint(a) != fmt.Sprint(b) {
			t.Errorf("static %v\nstream %v", a, b)
		}
	})
}

// treeOps is the depth and op of every row, in order, without the spans
// that depend on the browser's cache in one page load (resources, cache).
func treeOps(rows []WaterfallRow) []string {
	var out []string
	for _, r := range rows {
		if r.Repeat > 0 || strings.HasPrefix(r.Op, "resource.") || r.Op == "browser.cache" {
			continue
		}
		out = append(out, fmt.Sprintf("%d %s", r.Depth, r.Op))
	}
	return out
}

func shapeOps(rows []WaterfallRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%d:%s:%d", r.Depth, r.Op, r.ProjectID))
	}
	return out
}

func jsonUnmarshal(data []byte, v any) { _ = json.Unmarshal(data, v) }

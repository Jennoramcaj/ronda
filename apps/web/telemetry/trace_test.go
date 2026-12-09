package telemetry

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func tx(project, segment int64, parent string, atMS, durMS float64) traceTx {
	return traceTx{ProjectID: project, SegmentID: segment, Parent: parent, TS: t0.Add(ms(atMS)), DurationMS: durMS,
		Name: fmt.Sprintf("/tx/%d", segment), Op: "http.server", HTTPMethod: "GET", Payload: []byte(`{}`)}
}

func sp(project, segment, id int64, parent int64, group int64, atMS, durMS float64) traceSpan {
	s := traceSpan{ProjectID: project, SegmentID: segment, SpanID: id, GroupHash: group, Op: "db.sql.query",
		Description: fmt.Sprintf("q%d", group), TS: t0.Add(ms(atMS)), DurationMS: durMS}
	if parent != 0 {
		s.Parent = &parent
	}
	return s
}

func hexID(id int64) string { return fmt.Sprintf("%016x", uint64(id)) }

// shape is the rows as "depth:id" (×N for a collapsed row), for comparison.
func shape(rows []WaterfallRow) []string {
	var out []string
	for _, r := range rows {
		s := fmt.Sprintf("%d:%s", r.Depth, r.ID)
		if r.Repeat > 0 {
			s = fmt.Sprintf("%d:×%d", r.Depth, r.Repeat)
		}
		out = append(out, s)
	}
	return out
}

func TestBuildTrace(t *testing.T) {
	tests := []struct {
		name  string
		data  TraceData
		check func(t *testing.T, v TraceView)
	}{
		{
			name: "simple tree, self time",
			data: TraceData{
				Transactions: []traceTx{tx(1, 100, "", 0, 100)},
				Spans:        []traceSpan{sp(1, 100, 2, 100, 7, 10, 50), sp(1, 100, 3, 2, 8, 20, 10)},
			},
			check: func(t *testing.T, v TraceView) {
				if got := fmt.Sprint(shape(v.Rows)); got != fmt.Sprint([]string{"0:" + hexID(100), "1:" + hexID(2), "2:" + hexID(3)}) {
					t.Fatalf("rows %s", got)
				}
				if v.Rows[0].SelfMS != 50 || v.Rows[1].SelfMS != 40 || v.Rows[2].SelfMS != 10 {
					t.Errorf("self times %v %v %v, want 50 40 10", v.Rows[0].SelfMS, v.Rows[1].SelfMS, v.Rows[2].SelfMS)
				}
				if v.Rows[2].OffsetMS != 20 || v.DurationMS != 100 || v.Spans != 2 || v.Rows[0].Description != "GET /tx/100" {
					t.Errorf("offset %v, duration %v, spans %d, name %q", v.Rows[2].OffsetMS, v.DurationMS, v.Spans, v.Rows[0].Description)
				}
			},
		},
		{
			name: "frontend to backend across projects",
			data: TraceData{
				Transactions: []traceTx{tx(2, 500, "", 0, 300), tx(1, 600, hexID(51), 20, 200)},
				Spans: []traceSpan{
					func() traceSpan { s := sp(2, 500, 51, 500, 9, 10, 250); s.Op = "http.client"; return s }(),
					sp(1, 600, 61, 600, 7, 30, 50),
				},
			},
			check: func(t *testing.T, v TraceView) {
				want := []string{"0:" + hexID(500), "1:" + hexID(51), "2:" + hexID(600), "3:" + hexID(61)}
				if got := shape(v.Rows); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("rows %v, want %v", got, want)
				}
				if v.Rows[2].ProjectID != 1 || v.Rows[2].Kind != "transaction" || v.Rows[1].SelfMS != 50 {
					t.Errorf("backend root %+v; client self %v, want 50", v.Rows[2], v.Rows[1].SelfMS)
				}
			},
		},
		{
			name: "parent missing",
			data: TraceData{
				Transactions: []traceTx{tx(1, 100, "", 0, 100)},
				Spans:        []traceSpan{sp(1, 100, 2, 999, 7, 10, 5)},
			},
			check: func(t *testing.T, v TraceView) {
				if len(v.Rows) != 2 || v.Rows[1].Depth != 1 || !v.Rows[1].ParentMissing {
					t.Errorf("rows %+v, want the span under its transaction, parent missing", v.Rows)
				}
			},
		},
		{
			name: "N+1 collapsed",
			data: func() TraceData {
				d := TraceData{Transactions: []traceTx{tx(1, 100, "", 0, 200)}}
				d.Spans = append(d.Spans, sp(1, 100, 2, 100, 5, 1, 1), sp(1, 100, 3, 100, 5, 2, 1)) // 2: not collapsed
				for i := range 12 {
					d.Spans = append(d.Spans, sp(1, 100, int64(10+i), 100, 7, float64(10+i), 1))
				}
				d.Spans = append(d.Spans, sp(1, 100, 30, 100, 8, 50, 1))
				return d
			}(),
			check: func(t *testing.T, v TraceView) {
				want := []string{"0:" + hexID(100), "1:" + hexID(2), "1:" + hexID(3), "1:×12", "1:" + hexID(30)}
				if got := shape(v.Rows); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("rows %v, want %v", got, want)
				}
				r := v.Rows[3]
				if len(r.Members) != 12 || r.OffsetMS != 10 || r.DurationMS != 12 || r.SelfMS != 12 || r.Description != "q7" {
					t.Errorf("collapsed row %+v", r)
				}
			},
		},
		{
			name: "more than 2000 spans",
			data: func() TraceData {
				d := TraceData{Transactions: []traceTx{tx(1, 100, "", 0, 5000)}}
				for i := range 2500 {
					d.Spans = append(d.Spans, sp(1, 100, int64(1000+i), 100, int64(i), float64(i), 1))
				}
				return d
			}(),
			check: func(t *testing.T, v TraceView) {
				if len(v.Rows) != MaxWaterfallRows || v.Missing != 2501-MaxWaterfallRows || v.Spans != 2500 {
					t.Errorf("%d rows, %d missing, %d spans", len(v.Rows), v.Missing, v.Spans)
				}
			},
		},
		{
			name: "zero duration",
			data: TraceData{
				Transactions: []traceTx{tx(1, 100, "", 0, 10)},
				Spans:        []traceSpan{sp(1, 100, 2, 100, 7, 5, 0)},
			},
			check: func(t *testing.T, v TraceView) {
				if r := v.Rows[1]; r.DurationMS != 0 || r.SelfMS != 0 || r.OffsetMS != 5 || v.Rows[0].SelfMS != 10 {
					t.Errorf("rows %+v", v.Rows)
				}
			},
		},
		{
			name: "child outside its parent: another clock",
			data: TraceData{
				Transactions: []traceTx{tx(2, 500, "", 100, 50), tx(1, 600, hexID(500), 80, 120)},
			},
			check: func(t *testing.T, v TraceView) {
				back := v.Rows[1]
				if v.Rows[0].OffsetMS != 20 || back.OffsetMS != 0 || back.DurationMS != 120 || v.DurationMS != 120 {
					t.Errorf("rows %+v, trace %v ms: the child is drawn as it is", v.Rows, v.DurationMS)
				}
				if v.Rows[0].SelfMS != 0 {
					t.Errorf("parent self %v, want 0: the child covers it", v.Rows[0].SelfMS)
				}
			},
		},
		{
			name: "a cycle of parent ids ends",
			data: TraceData{
				Transactions: []traceTx{tx(1, 100, hexID(2), 0, 100)}, // the root's parent is its own span
				Spans:        []traceSpan{sp(1, 100, 2, 100, 7, 10, 5), sp(1, 100, 3, 4, 8, 20, 5), sp(1, 100, 4, 3, 9, 30, 5)},
			},
			check: func(t *testing.T, v TraceView) {
				if len(v.Rows) == 0 || len(v.Rows) > 4 || v.Missing+len(v.Rows) != 4 {
					t.Errorf("%d rows, %d missing, want the 4 nodes accounted for", len(v.Rows), v.Missing)
				}
			},
		},
		{
			name: "errors on their span, or on their transaction",
			data: TraceData{
				Transactions: []traceTx{tx(1, 100, "", 0, 100)},
				Spans:        []traceSpan{sp(1, 100, 2, 100, 7, 10, 5)},
				Events: []traceEvent{
					{ProjectID: 1, EventID: "a", SpanID: hexID(2), Title: "on the span"},
					{ProjectID: 1, EventID: "b", SpanID: "", Title: "no span"},
				},
			},
			check: func(t *testing.T, v TraceView) {
				if v.Errors != 2 || len(v.Rows[1].Errors) != 1 || v.Rows[1].Errors[0].EventID != "a" ||
					len(v.Rows[0].Errors) != 1 || v.Rows[0].Errors[0].EventID != "b" {
					t.Errorf("errors %d: root %+v, span %+v", v.Errors, v.Rows[0].Errors, v.Rows[1].Errors)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, BuildTrace("abc", tt.data))
		})
	}
}

// FuzzBuildTrace builds traces whose parent ids come from the input, as
// they come from the SDKs: cycles, self parents, missing ids. It must end,
// without panics, with every node drawn or counted as missing.
func FuzzBuildTrace(f *testing.F) {
	f.Add([]byte{1, 2, 2, 1, 3, 3, 0, 5})
	f.Add([]byte{0, 1, 1, 0})
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) < 2 || len(in) > 400 {
			return
		}
		d := TraceData{Transactions: []traceTx{tx(1, 100, hexID(int64(in[0]%8)+1), 0, 50)}}
		for i := 1; i+1 < len(in); i += 2 {
			id, parent := int64(i/2+1), int64(in[i]%8)
			if in[i+1]%5 == 0 {
				parent = 100
			}
			d.Spans = append(d.Spans, sp(1, 100, id, parent, int64(in[i+1]%3), float64(in[i+1]%40), float64(in[i]%7)))
		}
		v := BuildTrace("x", d)
		drawn := 0
		for _, r := range all(v.Rows) {
			if r.Repeat == 0 {
				drawn++
			}
		}
		if nodes := 1 + v.Spans; drawn+v.Missing != nodes {
			t.Fatalf("%d drawn + %d missing, %d nodes", drawn, v.Missing, nodes)
		}
	})
}

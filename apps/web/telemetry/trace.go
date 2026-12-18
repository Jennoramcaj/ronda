package telemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/db"
)

// Limits of a trace page (docs/architecture.md, "Traces").
const (
	MaxWaterfallRows  = 2000   // rows the page draws; the rest are counted
	maxTraceTxs       = 200    // transactions read
	maxTraceSpans     = 20_000 // spans read to build the tree
	maxTraceEvents    = 100    // errors read
	collapseThreshold = 3      // consecutive siblings of one group that become a "× N" row
	traceWindow       = time.Hour
	traceLookback     = 7 * 24 * time.Hour // without a time hint: the retention of spans
)

// TraceProject is a project of the organization a trace touches.
type TraceProject struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// TraceWindow is the time a trace is searched in: ts ± 1 hour with a hint
// from the link, else the last 7 days.
func TraceWindow(ts *time.Time, now time.Time) (time.Time, time.Time) {
	if ts != nil {
		return ts.Add(-traceWindow), ts.Add(traceWindow)
	}
	return now.Add(-traceLookback), now.Add(time.Minute)
}

// traceTx is a transaction of a trace as stored.
type traceTx struct {
	ProjectID    int64     `db:"project_id"`
	TS           time.Time `db:"ts"`
	SegmentID    int64     `db:"segment_id"`
	Parent       string    `db:"parent"`
	Name         string    `db:"name"`
	Op           string    `db:"op"`
	Status       string    `db:"status"`
	HTTPMethod   string    `db:"http_method"`
	HTTPStatus   *int64    `db:"http_status"`
	DurationMS   float64   `db:"duration_ms"`
	Environment  string    `db:"environment"`
	Release      string    `db:"release"`
	SpansDropped int64     `db:"spans_dropped"`
	Payload      []byte    `db:"payload"`
}

// traceSpan is a span of a trace as stored, with its group's description.
type traceSpan struct {
	ProjectID   int64     `db:"project_id"`
	TS          time.Time `db:"ts"`
	SegmentID   int64     `db:"segment_id"`
	SpanID      int64     `db:"span_id"`
	Parent      *int64    `db:"parent_span_id"`
	Op          string    `db:"op"`
	GroupHash   int64     `db:"group_hash"`
	Description string    `db:"description"`
	Status      string    `db:"status"`
	DurationMS  float64   `db:"duration_ms"`
	HTTPStatus  *int64    `db:"http_status"`
	CacheHit    *bool     `db:"cache_hit"`
}

// traceEvent is an error of a trace.
type traceEvent struct {
	ProjectID int64     `db:"project_id"`
	EventID   string    `db:"event_id"`
	TS        time.Time `db:"ts"`
	Title     string    `db:"title"`
	Level     string    `db:"level"`
	SpanID    string    `db:"span_id"`
	IssueID   *int64    `db:"issue_id"`
}

// TraceData is what the database holds of a trace in an organization.
type TraceData struct {
	Projects     []TraceProject
	Transactions []traceTx
	Spans        []traceSpan
	Events       []traceEvent
	SpansCapped  bool // more spans than maxTraceSpans
}

// LoadTrace reads a trace from the projects of an organization only, their
// ids computed here from the organization, never taken from the request,
// within [from, to). No transaction there is db.IsNotFound: a trace that
// exists only in another organization looks missing.
func LoadTrace(ctx context.Context, organizationID int64, traceID string, from, to time.Time) (TraceData, error) {
	var d TraceData
	projects, err := db.Select[TraceProject](ctx, `
		select id, name, slug from projects where organization_id = ? and deletion_requested_at is null`, organizationID)
	if err != nil || len(projects) == 0 {
		return d, notFoundOr(err)
	}
	ids := make([]int64, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}

	d.Transactions, err = db.Select[traceTx](ctx, `
		select project_id, ts, segment_id, name, op, coalesce(status, '') as status, coalesce(http_method, '') as http_method,
			http_status, duration_ms, coalesce(environment, '') as environment, coalesce(release, '') as release,
			spans_dropped, payload::text as payload,
			coalesce(payload->'contexts'->'trace'->>'parent_span_id', payload->>'parent_span_id', '') as parent
		from transactions
		where project_id in (?) and trace_id = ?::uuid and ts >= ? and ts < ?
		order by ts limit ?`, db.In(ids), traceID, from, to, maxTraceTxs)
	if err != nil || len(d.Transactions) == 0 {
		return d, notFoundOr(err)
	}
	segments := make([]int64, len(d.Transactions))
	involved := map[int64]bool{}
	for i, t := range d.Transactions {
		segments[i] = t.SegmentID
		involved[t.ProjectID] = true
	}
	for _, p := range projects {
		if involved[p.ID] {
			d.Projects = append(d.Projects, p)
		}
	}

	d.Spans, err = db.Select[traceSpan](ctx, `
		select s.project_id, s.ts, s.segment_id, s.span_id, s.parent_span_id, s.op, s.group_hash,
			coalesce(g.description, '') as description, coalesce(s.status, '') as status, s.duration_ms, s.http_status, s.cache_hit
		from spans s left join span_groups g on g.project_id = s.project_id and g.group_hash = s.group_hash
		where s.project_id in (?) and s.segment_id in (?) and s.trace_id = ?::uuid and s.ts >= ? and s.ts < ?
		order by s.ts limit ?`, db.In(ids), db.In(segments), traceID, from, to.Add(traceWindow), maxTraceSpans+1)
	if err != nil {
		return d, err
	}
	if len(d.Spans) > maxTraceSpans {
		d.Spans, d.SpansCapped = d.Spans[:maxTraceSpans], true
	}

	d.Events, err = db.Select[traceEvent](ctx, `
		select e.project_id, e.event_id::text as event_id, e.ts, e.title, e.level,
			coalesce(e.payload->'contexts'->'trace'->>'span_id', '') as span_id, `+issueOfEvent+` as issue_id
		from events e`+eventIssue+`
		where e.project_id in (?) and e.trace_id = ?::uuid and e.ts >= ? and e.ts < ?
		order by e.ts limit ?`, db.In(ids), traceID, from, to.Add(traceWindow), maxTraceEvents)
	return d, err
}

func notFoundOr(err error) error {
	if err != nil {
		return err
	}
	return &db.NotFoundError{Table: "transactions"}
}

// TraceView is the trace page: a header and the waterfall rows.
type TraceView struct {
	TraceID      string            `json:"trace_id"`
	Start        time.Time         `json:"start"`
	DurationMS   float64           `json:"duration_ms"`
	Projects     []TraceProject    `json:"projects"`
	Spans        int               `json:"spans"`
	Errors       int               `json:"errors"`
	Rows         []WaterfallRow    `json:"rows"`
	Missing      int               `json:"missing"`       // nodes past MaxWaterfallRows, or never read
	SpansDropped int64             `json:"spans_dropped"` // by the SDK or ingest, before storing
	Transactions []TransactionView `json:"transactions"`
}

// WaterfallRow is a line of the waterfall: a transaction root, a span, or a
// "× N" row of N consecutive siblings of one group, whose Members are the N
// rows with their subtrees.
type WaterfallRow struct {
	ID            string         `json:"id"` // 16 hex characters, a span id
	Depth         int            `json:"depth"`
	Kind          string         `json:"kind"` // transaction, span
	ProjectID     int64          `json:"project_id"`
	Op            string         `json:"op"`
	Description   string         `json:"description"`
	GroupHash     string         `json:"group_hash"`
	OffsetMS      float64        `json:"offset_ms"`
	DurationMS    float64        `json:"duration_ms"`
	SelfMS        float64        `json:"self_ms"`
	Status        string         `json:"status"`
	HTTPStatus    *int64         `json:"http_status"`
	CacheHit      *bool          `json:"cache_hit"`
	ParentMissing bool           `json:"parent_missing"`
	Errors        []TraceError   `json:"errors"`
	Repeat        int            `json:"repeat"` // > 0 on a "× N" row
	Members       []WaterfallRow `json:"members"`
}

// TraceError is an error marker on a row.
type TraceError struct {
	ProjectID int64     `json:"project_id"`
	EventID   string    `json:"event_id"`
	IssueID   *int64    `json:"issue_id"`
	Title     string    `json:"title"`
	Level     string    `json:"level"`
	TS        time.Time `json:"ts"`
}

// node is a transaction root or a span in the tree.
type node struct {
	id, segment   int64
	kind          string
	projectID     int64
	op, desc      string
	group         int64
	start, end    time.Time
	status        string
	httpStatus    *int64
	cacheHit      *bool
	parentMissing bool
	errors        []TraceError
	children      []*node
}

// BuildTrace turns what the database holds into the waterfall
// (docs/architecture.md, "Traces"): a tree by parent span id,
// across projects; spans whose parent is missing under the root of their
// transaction, transactions whose parent is missing at the top; times in
// milliseconds from the start of the trace; runs of 3 or more consecutive
// siblings of one group collapsed; at most MaxWaterfallRows rows.
func BuildTrace(traceID string, d TraceData) TraceView {
	v := TraceView{TraceID: traceID, Projects: d.Projects, Rows: []WaterfallRow{}, Transactions: []TransactionView{}}
	nodes := map[int64]*node{}
	var order []*node // transactions first, then spans, as read
	for _, t := range d.Transactions {
		if nodes[t.SegmentID] != nil {
			continue
		}
		n := &node{id: t.SegmentID, segment: t.SegmentID, kind: "transaction", projectID: t.ProjectID, op: t.Op,
			desc: routeName(t), start: t.TS, end: t.TS.Add(ms(t.DurationMS)), status: t.Status, httpStatus: t.HTTPStatus}
		nodes[n.id], order = n, append(order, n)
		v.SpansDropped += t.SpansDropped
		v.Transactions = append(v.Transactions, NewTransactionView(t))
	}
	for _, s := range d.Spans {
		if nodes[s.SpanID] != nil {
			continue
		}
		n := &node{id: s.SpanID, segment: s.SegmentID, kind: "span", projectID: s.ProjectID, op: s.Op, desc: s.Description,
			group: s.GroupHash, start: s.TS, end: s.TS.Add(ms(s.DurationMS)), status: s.Status, httpStatus: s.HTTPStatus, cacheHit: s.CacheHit}
		nodes[n.id], order = n, append(order, n)
		v.Spans++
	}

	parents := map[int64]int64{}
	for _, t := range d.Transactions {
		parents[t.SegmentID] = parseSpanID(t.Parent)
	}
	for _, s := range d.Spans {
		if s.Parent != nil {
			parents[s.SpanID] = *s.Parent
		}
	}
	var roots []*node
	for _, n := range order {
		parent := nodes[parents[n.id]]
		switch {
		case parent != nil && parent != n:
			parent.children = append(parent.children, n)
		case n.kind == "span" && nodes[n.segment] != nil:
			n.parentMissing = parents[n.id] != 0
			nodes[n.segment].children = append(nodes[n.segment].children, n)
		default:
			roots = append(roots, n)
		}
	}
	if len(roots) == 0 { // a cycle of parents: break it at the earliest node
		roots = []*node{slices.MinFunc(order, func(a, b *node) int { return a.start.Compare(b.start) })}
	}

	for _, e := range d.Events {
		mark := TraceError{ProjectID: e.ProjectID, EventID: e.EventID, IssueID: e.IssueID, Title: e.Title, Level: e.Level, TS: e.TS}
		target := nodes[parseSpanID(e.SpanID)]
		if target == nil {
			target = firstRoot(order, e.ProjectID, roots)
		}
		target.errors = append(target.errors, mark)
		v.Errors++
	}

	v.Start, v.DurationMS = bounds(order)
	sortTree(roots, map[*node]bool{})
	b := builder{start: v.Start, budget: MaxWaterfallRows, drawn: map[*node]bool{}}
	v.Rows = b.rows(roots, 0)
	v.Missing = len(order) - b.nodes
	if d.SpansCapped {
		v.Missing++ // at least one more, never read
	}
	return v
}

// routeName names a transaction root: an http.server one with its method.
func routeName(t traceTx) string {
	if t.Op == "http.server" && t.HTTPMethod != "" {
		return t.HTTPMethod + " " + t.Name
	}
	return t.Name
}

// firstRoot is where an error without a known span goes: the first
// transaction of its project, or the top of the trace.
func firstRoot(order []*node, projectID int64, roots []*node) *node {
	for _, n := range order {
		if n.kind == "transaction" && n.projectID == projectID {
			return n
		}
	}
	return roots[0]
}

func bounds(nodes []*node) (time.Time, float64) {
	start, end := nodes[0].start, nodes[0].end
	for _, n := range nodes {
		start, end = minTime(start, n.start), maxTime(end, n.end)
	}
	return start, float64(end.Sub(start)) / float64(time.Millisecond)
}

// sortTree orders siblings by start. Parent ids come from the SDKs: seen
// stops at a cycle.
func sortTree(nodes []*node, seen map[*node]bool) {
	slices.SortStableFunc(nodes, func(a, b *node) int {
		return cmp.Or(a.start.Compare(b.start), cmp.Compare(a.id, b.id))
	})
	for _, n := range nodes {
		if !seen[n] {
			seen[n] = true
			sortTree(n.children, seen)
		}
	}
}

type builder struct {
	start  time.Time
	budget int            // rows left
	nodes  int            // nodes drawn
	drawn  map[*node]bool // each node once, even in a cycle of parent ids
}

// rows draws siblings and their subtrees in order, collapsing runs of one
// group, until the budget ends.
func (b *builder) rows(siblings []*node, depth int) []WaterfallRow {
	var out []WaterfallRow
	for i := 0; i < len(siblings) && b.budget > 0; {
		j := i + 1
		for j < len(siblings) && siblings[i].kind == "span" && siblings[j].kind == "span" && siblings[j].group == siblings[i].group {
			j++
		}
		if j-i < collapseThreshold {
			j = i + 1
			out = append(out, b.row(siblings[i], depth)...)
			i = j
			continue
		}
		run := siblings[i:j]
		b.budget--
		group := b.single(run[0], depth)
		group.Repeat = j - i
		group.ID = group.ID + "x"
		end := run[0].end
		group.Errors = []TraceError{}
		for _, n := range run {
			end = maxTime(end, n.end)
			group.Errors = append(group.Errors, n.errors...)
		}
		group.DurationMS = millis(end.Sub(run[0].start))
		for _, n := range run {
			if b.budget <= 0 {
				break
			}
			group.Members = append(group.Members, b.row(n, depth)...)
		}
		for _, m := range group.Members {
			if m.Depth == depth {
				group.SelfMS += m.SelfMS
			}
		}
		out = append(out, group)
		i = j
	}
	return out
}

// row draws a node and its subtree.
func (b *builder) row(n *node, depth int) []WaterfallRow {
	if b.budget <= 0 || b.drawn[n] {
		return nil
	}
	b.drawn[n] = true
	b.budget--
	b.nodes++
	r := b.single(n, depth)
	r.SelfMS = millis(selfTime(n))
	return append([]WaterfallRow{r}, b.rows(n.children, depth+1)...)
}

func (b *builder) single(n *node, depth int) WaterfallRow {
	r := WaterfallRow{
		ID: fmt.Sprintf("%016x", uint64(n.id)), Depth: depth, Kind: n.kind, ProjectID: n.projectID, Op: n.op,
		Description: cut(n.desc, maxText), OffsetMS: millis(n.start.Sub(b.start)), DurationMS: millis(n.end.Sub(n.start)),
		Status: n.status, HTTPStatus: n.httpStatus, CacheHit: n.cacheHit, ParentMissing: n.parentMissing,
		Errors: n.errors, Members: []WaterfallRow{},
	}
	if r.Errors == nil {
		r.Errors = []TraceError{}
	}
	if n.kind == "span" {
		r.GroupHash = strconv.FormatInt(n.group, 10)
	}
	return r
}

// selfTime is a node's duration less the union of its children's, each
// clipped to the node: children that start early or end late (another
// service's clock) don't make it negative.
func selfTime(n *node) time.Duration {
	type span struct{ from, to time.Time }
	var kids []span
	for _, c := range n.children {
		from, to := maxTime(c.start, n.start), minTime(c.end, n.end)
		if to.After(from) {
			kids = append(kids, span{from, to})
		}
	}
	slices.SortFunc(kids, func(a, b span) int { return a.from.Compare(b.from) })
	covered, at := time.Duration(0), n.start
	for _, k := range kids {
		from := maxTime(k.from, at)
		if k.to.After(from) {
			covered += k.to.Sub(from)
			at = k.to
		}
	}
	return n.end.Sub(n.start) - covered
}

// parseSpanID reads 16 hex characters as Postgres stores a span id.
func parseSpanID(s string) int64 {
	if len(s) != 16 {
		return 0
	}
	u, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0
	}
	return int64(u)
}

func ms(v float64) time.Duration     { return time.Duration(v * float64(time.Millisecond)) }
func millis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// TransactionView is a transaction as its panel on the trace page shows it:
// the fields of the row and the parts of its payload the event view has too,
// normalized the same way.
type TransactionView struct {
	ID          string    `json:"id"`
	ProjectID   int64     `json:"project_id"`
	TS          time.Time `json:"ts"`
	Name        string    `json:"name"`
	Op          string    `json:"op"`
	Status      string    `json:"status"`
	HTTPMethod  string    `json:"http_method"`
	HTTPStatus  *int64    `json:"http_status"`
	DurationMS  float64   `json:"duration_ms"`
	Environment string    `json:"environment"`
	Release     string    `json:"release"`
	Server      string    `json:"server"` // the host that served it (server_name)
	PayloadDetails
}

func NewTransactionView(t traceTx) TransactionView {
	v := TransactionView{
		ID: fmt.Sprintf("%016x", uint64(t.SegmentID)), ProjectID: t.ProjectID, TS: t.TS, Name: cut(t.Name, maxText),
		Op: cut(t.Op, 100), Status: cut(t.Status, 32), HTTPMethod: cut(t.HTTPMethod, 16), HTTPStatus: t.HTTPStatus,
		DurationMS: t.DurationMS, Environment: cut(t.Environment, maxText), Release: cut(t.Release, maxText),
		PayloadDetails: payloadDetails(nil),
	}
	var m map[string]any
	if json.Unmarshal(t.Payload, &m) != nil {
		return v
	}
	v.PayloadDetails = payloadDetails(m)
	v.Server = cut(text(m["server_name"]), 200)
	// A span v2 segment has typed attributes instead of contexts.
	if len(v.Contexts) == 0 {
		if attrs := pairs(m["attributes"]); len(attrs) > 0 {
			v.Contexts = []Section{{Name: "attributes", Pairs: attrs}}
		}
	}
	return v
}

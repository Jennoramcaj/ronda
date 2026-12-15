package server

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
)

// expectedRows parses an envelope as ingest does and counts the transactions,
// spans and distinct span groups it should write.
func expectedRows(t *testing.T, body []byte) (txs, spans, groups int) {
	t.Helper()
	env, err := envelope.Parse(body, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, it := range env.Items {
		var tt []*event.Transaction
		var ss []event.Span
		switch it.Type {
		case "transaction":
			tx, err := event.ParseTransaction(it.Payload, env.Header.SampleRate(), event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			tt, ss = []*event.Transaction{tx}, tx.Spans
		case "span":
			tt, ss, _, err = event.ParseSpans(it.Payload, env.Header.SampleRate(), event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
		}
		txs, spans = txs+len(tt), spans+len(ss)
		for _, s := range ss {
			seen[s.GroupHash] = true
		}
	}
	return txs, spans, len(seen)
}

func traceCounts(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	return query[string](t, admin, `select (select count(*) from transactions) || ' ' || (select count(*) from spans) || ' ' || (select count(*) from span_groups)`)
}

func truncateTraces(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	if _, err := admin.Exec(context.Background(), `truncate transactions, spans, span_groups, query_repeats`); err != nil {
		t.Fatal(err)
	}
}

func refreshAggregates(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	for _, view := range []string{"transaction_stats_1m", "span_stats_1m", "issue_counts_1m", "transaction_stats_1h", "span_stats_1h", "issue_counts_1h", "transaction_stats_1d", "span_stats_1d"} {
		if _, err := admin.Exec(context.Background(), `call refresh_continuous_aggregate('aggregates.`+view+`', null, null)`); err != nil {
			t.Fatalf("refreshing %s: %v", view, err)
		}
	}
}

func TestIntegrationTraceFixturesWriteTheirRows(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	for _, sdk := range []struct {
		name    string
		project int64
		key     string
	}{{"sentry.php.laravel", 1, keyA}, {"sentry.javascript.vue", 2, keyB}} {
		for _, f := range fixtureFiles(t, sdk.name) {
			body := readFile(t, f)
			txs, spans, groups := expectedRows(t, body)
			if txs+spans == 0 {
				continue
			}
			t.Run(filepath.Base(f), func(t *testing.T) {
				truncateTraces(t, admin)
				for range 2 { // the second time is a resent envelope: nothing changes
					if got := h.do(t, request{project: sdk.project, key: sdk.key, body: body}).StatusCode; got != 200 {
						t.Fatalf("status %d", got)
					}
					h.buf.Flush(context.Background())
					if got, want := traceCounts(t, admin), fmt.Sprintf("%d %d %d", txs, spans, groups); got != want {
						t.Fatalf("transactions, spans, groups: %s, want %s", got, want)
					}
				}
			})
		}
	}
}

func TestIntegrationDuplicateTracesLeaveTheAggregatesAlone(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	send := func() {
		for _, f := range fixtureFiles(t, "sentry.php.laravel") {
			if got := h.do(t, request{key: keyA, body: readFile(t, f)}).StatusCode; got != 200 {
				t.Fatalf("%s: %d", filepath.Base(f), got)
			}
		}
		h.buf.Flush(context.Background())
		refreshAggregates(t, admin)
	}
	stats := func() string {
		return query[string](t, admin, `select (select sum(count) from aggregates.transaction_stats_1h) || ' ' ||
			(select sum(count) from aggregates.span_stats_1h) || ' ' || (select count(*) from span_groups)`)
	}
	send()
	first := stats()
	send()
	if again := stats(); again != first {
		t.Errorf("after resending: %s, before: %s", again, first)
	}
	if n := query[int64](t, admin, `select count(*) from events where trace_id is null`); n != 0 {
		t.Errorf("%d Laravel events without trace_id", n)
	}
	// The route of a request's error, as its transaction names it.
	if n := query[int64](t, admin, `select count(*) from events e join transactions x
		on x.project_id = e.project_id and x.trace_id = e.trace_id and x.name = e.transaction`); n == 0 {
		t.Error("no event names the transaction of its trace")
	}
	// An error and the transaction of the same request share the trace.
	if n := query[int64](t, admin, `select count(*) from events e join transactions x using (project_id, trace_id)`); n == 0 {
		t.Error("no event joins a transaction by trace_id")
	}
}

func TestIntegrationSampleRateWeighsTheCount(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	f := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "sample-rate-transaction.envelope")
	if got := h.do(t, request{key: keyA, body: readFile(t, f)}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	refreshAggregates(t, admin)

	// The hourly view reads only materialized buckets: this is what the refresh wrote.
	got := query[string](t, admin, `select weighted_count || ' ' || count from aggregates.transaction_stats_1h`)
	if got != "4 1" {
		t.Errorf("weighted and raw count: %s, want 4 1", got)
	}
	if w := query[float64](t, admin, `select sum(weighted_count) from aggregates.span_stats_1h`); w != 4*query[float64](t, admin, `select count(*) from spans`) {
		t.Errorf("span weighted count %v", w)
	}
}

func TestIntegrationSpanWithoutItsSegment(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	item := `{"version":2,"items":[{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"a742618269424ef0","parent_span_id":"b742618269424ef0",` +
		`"name":"GET /api/items/7","status":"ok","is_segment":false,"start_timestamp":%d.1,"end_timestamp":%d.3,"attributes":{` +
		`"sentry.op":{"type":"string","value":"http.client"},"http.request.method":{"type":"string","value":"GET"},` +
		`"url.full":{"type":"string","value":"https://api.test/items/7?x=1"},` +
		`"sentry.segment.id":{"type":"string","value":"b742618269424ef0"},"sentry.segment.name":{"type":"string","value":"/home"}}}]}`
	now := h.srv.now().Unix()
	payload := fmt.Sprintf(item, now, now)
	body := []byte(`{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","sample_rate":"0.5"}}` + "\n" +
		`{"type":"span","item_count":1,"content_type":"application/vnd.sentry.items.span.v2+json"}` + "\n" + payload + "\n")
	for range 2 {
		if got := h.do(t, request{project: 2, key: keyB, body: body}).StatusCode; got != 200 {
			t.Fatal(got)
		}
		h.buf.Flush(context.Background())
	}
	got := query[string](t, admin, `select s.segment_id || ' ' || s.segment_name || ' ' || coalesce(s.segment_op, '-') || ' ' || s.sample_rate || ' ' || g.description
		from spans s join span_groups g using (project_id, group_hash)`)
	if got != fmt.Sprint(int64(-0x48bd9e7d96bdb110))+" /home - 0.5 GET https://api.test/items/{id}" {
		t.Errorf("span: %s", got)
	}
	if n := query[int64](t, admin, `select count(*) from transactions`); n != 0 {
		t.Errorf("%d transactions from a span item without a segment", n)
	}
}

func TestIntegrationSpansPastTheLimit(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	now := h.srv.now().Unix()
	spans := make([]string, 1500)
	for i := range spans {
		spans[i] = fmt.Sprintf(`{"span_id":"%016x","parent_span_id":"b742618269424ef0","op":"db.sql.query","description":"select * from t where id = %d",`+
			`"start_timestamp":%d,"timestamp":%d.%03d}`, i+1, i, now, now+int64(i/1000), i%1000)
	}
	payload := fmt.Sprintf(`{"start_timestamp":%d,"timestamp":%d,"transaction":"/big","transaction_info":{"source":"route"},`+
		`"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"http.server","status":"ok"}},"spans":[%s]}`,
		now, now+2, strings.Join(spans, ","))
	body := []byte("{}\n{\"type\":\"transaction\"}\n" + payload + "\n")
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())

	got := query[string](t, admin, `select (select spans_dropped from transactions) || ' ' || (select count(*) from spans) || ' ' ||
		(select min(duration_ms) from spans) || ' ' || (select count(*) from span_groups)`)
	// The 1000 slowest last 500 to 1499 ms; every query differs only in its number: one group.
	if got != "500 1000 500 1" {
		t.Errorf("spans_dropped, spans, fastest kept, groups: %s, want 500 1000 500 1", got)
	}
}

func TestIntegrationNPlusOneRepeatsAGroupInItsSegment(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	f := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "n-plus-one-transaction.envelope")
	if got := h.do(t, request{key: keyA, body: readFile(t, f)}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	got := query[string](t, admin, `
		select count(*) || ' ' || g.description from spans s join span_groups g using (project_id, group_hash)
		group by s.segment_id, g.description order by count(*) desc limit 1`)
	want := "12 select * from `posts` where `posts`.`author_id` = ? and `posts`.`author_id` is not null"
	if got != want {
		t.Errorf("most repeated group: %s\nwant %s", got, want)
	}
}

// TestIntegrationPercentilesFromTheSketches compares the percentiles of the
// aggregates with the exact ones of the raw rows: uddsketch promises a
// relative error, which error() reports for each sketch.
func TestIntegrationPercentilesFromTheSketches(t *testing.T) {
	_, admin, _, _ := integrationHarness(t)
	ctx := context.Background()
	_, err := admin.Exec(ctx, `
		select setseed(0.42);
		insert into transactions (ts, received_at, project_id, trace_id, segment_id, name, op, duration_ms, sample_rate, payload)
		select date_trunc('hour', now()) - interval '3 hours' + (i % 180) * interval '1 minute', now(), 1, gen_random_uuid(), i,
		       case when i % 3 = 0 then '/slow' else '/fast' end, 'http.server',
		       case when i % 3 = 0 then exp(random() * 8) else 5 + random() * 50 end, 1, '{}'
		from generate_series(1, 30000) i`)
	if err != nil {
		t.Fatal(err)
	}
	refreshAggregates(t, admin)

	rows, err := admin.Query(ctx, `
		with exact as (
			select name,
			       percentile_disc(0.5) within group (order by duration_ms) as p50,
			       percentile_disc(0.95) within group (order by duration_ms) as p95,
			       percentile_disc(0.99) within group (order by duration_ms) as p99
			from transactions group by name
		), minutes as (
			select name, rollup(durations) as s from aggregates.transaction_stats_1m group by name
		), hours as (
			select name, rollup(durations) as s from aggregates.transaction_stats_1h group by name
		)
		select e.name, e.p50, e.p95, e.p99,
		       approx_percentile(0.5, m.s), approx_percentile(0.95, m.s), approx_percentile(0.99, m.s), error(m.s),
		       approx_percentile(0.5, h.s), approx_percentile(0.95, h.s), approx_percentile(0.99, h.s), error(h.s)
		from exact e join minutes m using (name) join hours h using (name) order by e.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		var exact [3]float64
		var minute, hour [4]float64
		if err := rows.Scan(&name, &exact[0], &exact[1], &exact[2], &minute[0], &minute[1], &minute[2], &minute[3], &hour[0], &hour[1], &hour[2], &hour[3]); err != nil {
			t.Fatal(err)
		}
		n++
		for i, p := range []string{"p50", "p95", "p99"} {
			for _, a := range []struct {
				view   string
				approx [4]float64
			}{{"1m", minute}, {"1h", hour}} {
				// The relative error of the sketch, and a little for the rank: the
				// exact percentile is one row, the sketch's a bucket around it.
				limit := exact[i] * (a.approx[3] + 0.005)
				if d := a.approx[i] - exact[i]; d > limit || -d > limit {
					t.Errorf("%s %s from %s: %.3f, exact %.3f (sketch error %.4f)", name, p, a.view, a.approx[i], exact[i], a.approx[3])
				}
			}
		}
		t.Logf("%s exact p50/p95/p99 %.2f/%.2f/%.2f, 1h %.2f/%.2f/%.2f (error %.4f)", name, exact[0], exact[1], exact[2], hour[0], hour[1], hour[2], hour[3])
	}
	if err := rows.Err(); err != nil || n != 2 {
		t.Fatalf("%d routes, %v", n, err)
	}
	if got := query[string](t, admin, `select sum(count) || ' ' || sum(weighted_count) from aggregates.transaction_stats_1h`); got != "30000 30000" {
		t.Errorf("hourly counts: %s", got)
	}
}

func laravelFixture(t *testing.T, name string) []byte {
	t.Helper()
	return readFile(t, filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", name))
}

// The N+1 of a static transaction is counted at ingest, once per transaction.
func TestIntegrationQueryRepeats(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	send := func(name string) {
		if got := h.do(t, request{key: keyA, body: laravelFixture(t, name)}).StatusCode; got != 200 {
			t.Fatalf("%s: %d", name, got)
		}
		h.buf.Flush(context.Background())
	}
	repeats := `select coalesce(string_agg(r.repeats || ' ' || x.name || ' ' || g.description, '; ' order by r.repeats desc), '')
		from query_repeats r join span_groups g using (project_id, group_hash)
		join transactions x on x.project_id = r.project_id and x.segment_id = r.segment_id and x.ts = r.ts
		where r.repeats >= 5`

	send("queries-transaction.envelope")
	if got := query[string](t, admin, repeats); got != "" {
		t.Errorf("queries: %s, want no repeat over the default threshold", got)
	}

	send("n-plus-one-transaction.envelope")
	want := "12 /scenarios/n-plus-one select * from `posts` where `posts`.`author_id` = ? and `posts`.`author_id` is not null"
	if got := query[string](t, admin, repeats); got != want {
		t.Errorf("n-plus-one: %s\nwant %s", got, want)
	}
	total := query[float64](t, admin, `select total_duration_ms from query_repeats where repeats = 12`)
	if sum := query[float64](t, admin, `select sum(s.duration_ms) from spans s join query_repeats r using (project_id, segment_id, group_hash) where r.repeats = 12`); total != sum {
		t.Errorf("total_duration_ms %v, the spans sum to %v", total, sum)
	}

	before := query[int64](t, admin, `select count(*) from query_repeats`)
	send("n-plus-one-transaction.envelope")
	if after := query[int64](t, admin, `select count(*) from query_repeats`); after != before {
		t.Errorf("resending the transaction: %d rows, before %d", after, before)
	}
}

// Past the span group limit, new groups go to group 0 and are counted.
func TestIntegrationSpanGroupLimit(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	send := func(name string) {
		if got := h.do(t, request{key: keyA, body: laravelFixture(t, name)}).StatusCode; got != 200 {
			t.Fatalf("%s: %d", name, got)
		}
		h.buf.Flush(ctx)
	}
	send("queries-transaction.envelope")
	groups := query[int64](t, admin, `select count(*) from span_groups`)
	// A query group keeps its connection, the SDK's db.name; other groups have none.
	if c := query[string](t, admin, `select string_agg(distinct coalesce(connection, '-'), ',') from span_groups where op like 'db%'`); c != "sandbox" {
		t.Errorf("query groups' connections: %q, want the fixture's db.name", c)
	}
	known := query[int64](t, admin, `select count(*) from spans`)

	h.srv.cfg.MaxSpanGroups = groups
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	send("n-plus-one-transaction.envelope")

	got := query[string](t, admin, `
		select (select count(*) from span_groups where group_hash <> 0) || ' ' ||
		       (select description from span_groups where group_hash = 0) || ' ' ||
		       (select count(*) from spans where group_hash = 0) || ' ' ||
		       (select coalesce(sum(quantity), 0) from client_outcomes where reason = 'span_group_limit' and category = 'span') || ' ' ||
		       (select count(*) from query_repeats r where not exists (
		           select 1 from span_groups g where g.project_id = r.project_id and g.group_hash = r.group_hash))`)
	moved := query[int64](t, admin, `select count(*) from spans where group_hash = 0`)
	if n := query[int64](t, admin, `select count(*) from span_groups where group_hash = 0 and connection is not null`); n != 0 {
		t.Error("the group past the limit took a connection")
	}
	if moved == 0 {
		t.Fatalf("no span went to group 0: %s", got)
	}
	want := fmt.Sprintf("%d (group limit reached) %d %d 0", groups, moved, moved)
	if got != want {
		t.Errorf("groups, group 0, its spans, outcomes, orphan repeats: %s, want %s", got, want)
	}
	// Spans of groups already known keep theirs.
	if n := query[int64](t, admin, `select count(*) from spans where group_hash <> 0`); n <= known {
		t.Errorf("%d spans in known groups, want more than the %d of the first transaction", n, known)
	}
}

// Emails and credentials in outgoing URLs never reach span_groups.
func TestIntegrationNoEmailInSpanGroups(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	now := h.srv.now().Unix()
	payload := fmt.Sprintf(`{"start_timestamp":%d,"timestamp":%d,"transaction":"/users","transaction_info":{"source":"route"},`+
		`"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"http.server","status":"ok"}},"spans":[`+
		`{"span_id":"a742618269424ef0","parent_span_id":"b742618269424ef0","op":"http.client","description":"GET https://bob:hunter2@api.example.com/users/jane.doe@example.com?token=abc","start_timestamp":%d,"timestamp":%d},`+
		`{"span_id":"c742618269424ef0","parent_span_id":"b742618269424ef0","op":"cache.get","description":"profile:jane.doe@example.com","start_timestamp":%d,"timestamp":%d}]}`,
		now, now+1, now, now+1, now, now+1)
	if got := h.do(t, request{key: keyA, body: []byte("{}\n{\"type\":\"transaction\"}\n" + payload + "\n")}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	got := query[string](t, admin, `select string_agg(description, ' | ' order by description) from span_groups`)
	if want := "GET https://api.example.com/users/{email} | profile:{email}"; got != want {
		t.Errorf("span_groups: %s, want %s", got, want)
	}
}

// A server's envelope with an error and a transaction, the transactions over
// their limit: the error is written, the transaction dropped and counted.
func TestIntegrationRateLimitPerCategory(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	if _, err := admin.Exec(ctx, `update projects set transactions_per_minute = 1, errors_per_minute = 1000 where id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	tx := laravelFixture(t, "queries-transaction.envelope")
	if got := h.do(t, request{key: keyA, body: tx}).StatusCode; got != 200 {
		t.Fatalf("first transaction: %d", got)
	}

	// The event and transaction items of two fixtures, in one envelope.
	mixed := []byte("{}\n")
	for name, kind := range map[string]string{"unhandled-exception-event.envelope": "event", "queries-transaction.envelope": "transaction"} {
		env, err := envelope.Parse(laravelFixture(t, name), envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range env.Items {
			if it.Type == kind {
				mixed = append(append(append(mixed, `{"type":"`+kind+`"}`+"\n"...), it.Payload...), '\n')
			}
		}
	}
	resp := h.do(t, request{key: keyA, body: mixed})
	if resp.StatusCode != 200 || resp.Header.Get("X-Sentry-Rate-Limits") == "" ||
		!strings.HasSuffix(resp.Header.Get("X-Sentry-Rate-Limits"), ":transaction:project:project_rate_limit") {
		t.Fatalf("mixed envelope: %d %q", resp.StatusCode, resp.Header.Get("X-Sentry-Rate-Limits"))
	}
	h.buf.Flush(ctx)
	got := query[string](t, admin, `select (select count(*) from events) || ' ' || (select count(*) from transactions) || ' ' ||
		(select coalesce(string_agg(category || '=' || quantity, ',' order by category), '') from client_outcomes where reason = 'rate_limited')`)
	spans := query[int64](t, admin, `select count(*) from spans`)
	if want := fmt.Sprintf("1 1 span=%d,transaction=1", spans); got != want {
		t.Errorf("events, transactions, outcomes: %s, want %s", got, want)
	}

	// Everything over the limit: 429.
	resp = h.do(t, request{key: keyA, body: tx})
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("only a limited transaction: %d %v", resp.StatusCode, resp.Header)
	}
}

// The IP limit is for browsers: a server sends everything from one address.
func TestIntegrationIPLimitOnlyWithOrigin(t *testing.T) {
	h, _, _, _ := integrationHarness(t)
	h.srv.cfg.IPPerMinute = 2
	body := laravelFixture(t, "unhandled-exception-event.envelope")
	for i := range 5 {
		if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
			t.Fatalf("server request %d: %d", i, got)
		}
	}
	browser := map[string]string{"Origin": "http://127.0.0.1:4173"}
	var codes []int
	for range 3 {
		codes = append(codes, h.do(t, request{project: 2, key: keyB, body: body, header: browser}).StatusCode)
	}
	if !slices.Equal(codes, []int{200, 200, 429}) {
		t.Errorf("browser requests: %v, want 200 200 429", codes)
	}
}

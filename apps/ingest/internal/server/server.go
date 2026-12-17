// Package server is the ingest HTTP API: the Sentry envelope and store
// endpoints, CORS preflight and the health check (docs/architecture.md,
// "Ingestion: protocollo Sentry").
package server

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"ronda/ingest/internal/batch"
	"ronda/ingest/internal/config"
	"ronda/ingest/internal/projects"
	"ronda/ingest/internal/store"
	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
	"ronda/telemetry/ratelimit"
)

type Server struct {
	cfg          config.Config
	keys         *projects.Cache
	buf          *batch.Buffer
	ipLimit      *ratelimit.Limiter
	projectLimit *ratelimit.Limiter
	ready        atomic.Bool
	now          func() time.Time
	// slots bounds the requests decoding a body at once: each may
	// hold its decompressed body and decoded events in memory.
	slots chan struct{}
}

// unsupportedReason marks, in client_outcomes, items ingest accepts and does
// not store yet (sessions, replays...), and span items in a format it doesn't
// read. droppedSpanReason counts the spans of a span v2 item that were
// invalid or past the limit; a transaction counts its own in spans_dropped.
// droppedLogReason counts the logs of a log item that were invalid or past
// the limit per item.
const (
	unsupportedReason = "unsupported_item"
	droppedSpanReason = "span_limit_or_invalid"
	droppedLogReason  = "log_limit_or_invalid"
	// sessionInvalidReason counts session items ingest can't read (no release,
	// unknown status) and groups past the limit of a sessions item.
	sessionInvalidReason = "session_invalid"
	rateLimitedReason    = "rate_limited"
	tooOldReason         = "too_old" // older than store.LateAfter, outside events
)

// itemCategories maps item types to Sentry data categories; other types are
// counted under their own name.
var itemCategories = map[string]string{
	"transaction": "transaction", "span": "span", "session": "session", "sessions": "session",
	"check_in": "monitor", "otel_log": "log_item", "attachment": "attachment",
	"profile": "profile", "profile_chunk": "profile_chunk", "replay_event": "replay",
	"replay_recording": "replay", "replay_video": "replay", "feedback": "feedback",
	"user_report": "user_report", "statsd": "metric_bucket", "trace_metric": "trace_metric",
}

func New(cfg config.Config, keys *projects.Cache, buf *batch.Buffer) *Server {
	s := &Server{
		cfg: cfg, keys: keys, buf: buf,
		ipLimit:      ratelimit.New(cfg.RateLimitKeys),
		projectLimit: ratelimit.New(cfg.RateLimitKeys),
		now:          time.Now,
		slots:        make(chan struct{}, max(1, cfg.MaxConcurrent)),
	}
	return s
}

// SetReady opens the API once the schema is verified and the keys are loaded.
func (s *Server) SetReady() { s.ready.Store(true) }

// HTTPServer bounds how long a client may hold a connection and how large
// its headers may be.
func HTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/{project_id}/envelope/", func(w http.ResponseWriter, r *http.Request) { s.ingest(w, r, true) })
	mux.HandleFunc("POST /api/{project_id}/store/", func(w http.ResponseWriter, r *http.Request) { s.ingest(w, r, false) })
	mux.HandleFunc("OPTIONS /api/{project_id}/{endpoint}/", s.preflight)
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /metrics", s.metrics)
	return mux
}

// metrics exposes the totals in the Prometheus text format. Losses live here
// and not in /healthz: its status drives restarts, and restarting would lose
// the buffer too.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, m := range []struct {
		name, help string
		value      int64
	}{
		{"ronda_ingest_events_written_total", "Events written to the database.", s.buf.Written.Load()},
		{"ronda_ingest_events_dropped_total", "Events lost in batches dropped after every write attempt failed.", s.buf.Dropped.Load()},
		{"ronda_ingest_batches_dropped_total", "Batches dropped after every write attempt failed.", s.buf.DroppedBatches.Load()},
		{"ronda_ingest_trace_rows_written_total", "Transactions, spans, check-ins and logs written to the database, duplicates included.", s.buf.TraceRowsWritten.Load()},
		{"ronda_ingest_trace_rows_dropped_total", "Transactions, spans, check-ins and logs lost in batches dropped after every write attempt failed.", s.buf.TraceRowsDropped.Load()},
	} {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", m.name, m.help, m.name, m.name, m.value)
	}
}

// healthz is 503 while ingest starts and while the database doesn't answer,
// when every new event is refused anyway: monitors and healthchecks see the
// outage. Docker marks the container unhealthy without restarting it, so the
// buffer survives; lost events show in /metrics.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	if !s.ready.Load() {
		fail(w, http.StatusServiceUnavailable, "starting")
		return
	}
	if s.buf.Down() {
		fail(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	w.Write([]byte("ok\n"))
}

func fail(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"detail": detail})
}

// rateLimitCategories are the Sentry data categories a 429 of the IP limit
// covers: it applies to whole requests, so every category.
const rateLimitCategories = "default;error;transaction;span;security;attachment;session;profile;profile_chunk;" +
	"replay;feedback;monitor;log_item;log_byte;trace_metric"

// tooMany answers 429 in Sentry's format
// (retry_after:categories:scope:reason_code), so SDKs back off on their own.
func (s *Server) tooMany(w http.ResponseWriter, wait time.Duration, reason string) {
	secs := max(1, int(wait.Seconds()+0.999))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("X-Sentry-Rate-Limits", fmt.Sprintf("%d:%s:key:%s", secs, rateLimitCategories, reason))
	fail(w, http.StatusTooManyRequests, "rate limited")
}

func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() {
		fail(w, http.StatusServiceUnavailable, "starting")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("project_id"), 10, 64)
	p, ok := s.keys.Project(id)
	if err != nil || !ok || !s.cors(w, r, p) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "content-type, x-sentry-auth, sentry-trace, baggage")
	w.Header().Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

// cors sets the CORS headers when the request's origin is one the project
// allows. An empty list allows none.
func (s *Server) cors(w http.ResponseWriter, r *http.Request, p store.Project) bool {
	w.Header().Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	if origin == "" || !slices.Contains(p.AllowedOrigins, origin) {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	return true
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request, isEnvelope bool) {
	if !s.ready.Load() {
		fail(w, http.StatusServiceUnavailable, "starting")
		return
	}
	// Only browsers are limited by IP: a server sends all its traffic from one.
	if r.Header.Get("Origin") != "" {
		if ok, wait := s.ipLimit.Allow(s.clientIP(r), s.cfg.IPPerMinute); !ok {
			s.tooMany(w, wait, "ip_rate_limit")
			return
		}
	}
	projectID, err := strconv.ParseInt(r.PathValue("project_id"), 10, 64)
	if err != nil || projectID <= 0 {
		fail(w, http.StatusNotFound, "unknown project")
		return
	}

	key := sentryKey(r)
	if key == "" {
		fail(w, http.StatusUnauthorized, "missing sentry_key")
		return
	}
	// Unknown, revoked and other-project keys get the same answer.
	project, ok := s.keys.Key(key)
	if !ok || project.ID != projectID {
		fail(w, http.StatusForbidden, "invalid key")
		return
	}
	// A browser request from an origin the project does not list is refused
	// before reading the body. Requests without Origin (server-side SDKs) pass.
	if !s.cors(w, r, project) && r.Header.Get("Origin") != "" && len(project.AllowedOrigins) > 0 {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	// The body arrives before a decode slot is taken, within bodyTimeout: a
	// client sending it a few bytes at a time holds only its own connection
	// (docs/security-review.md, ingest 2). The slots bound what costs memory,
	// decompression and parsing.
	raw, status, err := s.readRaw(w, r)
	if err != nil {
		fail(w, status, err.Error())
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		unavailable(w, errors.New("too many requests in progress"))
		return
	}

	body, status, err := s.decode(r, raw)
	if err != nil {
		fail(w, status, err.Error())
		return
	}

	received := s.now().UTC()
	var items []envelope.Item
	var headerEventID, sampleRate string
	var sentAt time.Time
	if isEnvelope {
		env, err := envelope.Parse(body, envelope.Limits{MaxItems: s.cfg.MaxItems, MaxItemSize: s.cfg.MaxItemBytes})
		if err != nil {
			var perr *envelope.Error
			if errors.As(err, &perr) && perr.Kind != envelope.Malformed {
				fail(w, http.StatusRequestEntityTooLarge, err.Error())
			} else {
				fail(w, http.StatusBadRequest, err.Error())
			}
			return
		}
		items, headerEventID, sampleRate, sentAt = env.Items, env.Header.EventID, env.Header.SampleRate(), env.Header.SentTime()
	} else {
		if len(body) > s.cfg.MaxItemBytes {
			fail(w, http.StatusRequestEntityTooLarge, "event too large")
			return
		}
		items = []envelope.Item{{Type: "event", Payload: body}}
	}

	drift := clockDrift(sentAt, received)

	// Parse everything before buffering anything, so a bad item rejects the
	// whole request; then rate limit item by item.
	var parsed []limitedItem
	free := 0 // items without a limit of their own: client reports, unsupported ones
	outcomes := map[store.OutcomeKey]int64{}
	for _, it := range items {
		switch it.Type {
		case "event":
			row, err := s.row(it.Payload, headerEventID, projectID, received, drift)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			row.KeepNew = project.KeptEvents < store.MaxKeptEvents
			parsed = append(parsed, limitedItem{category: "error", cost: 1, row: &row})
		case "transaction":
			tx, err := event.ParseTransaction(it.Payload, sampleRate, event.DefaultLimits)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			move(drift, []*event.Transaction{tx}, tx.Spans)
			s.shift(tx.Start, received, []*event.Transaction{tx}, tx.Spans)
			spans := tx.Spans
			tx.Spans = nil
			if s.tooOld(tx.Start, received) {
				dropOld(outcomes, projectID, received, map[string]int{"transaction": 1, "span": len(spans)})
				continue
			}
			spans = s.spansInWindow(spans, received, projectID, outcomes)
			parsed = append(parsed, limitedItem{category: "transaction", cost: 1, txs: []*event.Transaction{tx}, spans: spans})
		case "span":
			// Only span v2 containers; older single spans are counted as unsupported.
			txs, spans, dropped, err := event.ParseSpans(it.Payload, sampleRate, event.DefaultLimits)
			if err != nil {
				unsupported(it, projectID, received, outcomes)
				free++
				continue
			}
			move(drift, txs, spans)
			s.shift(earliest(txs, spans), received, txs, spans)
			if s.tooOld(earliest(txs, spans), received) {
				dropOld(outcomes, projectID, received, map[string]int{"transaction": len(txs), "span": len(spans)})
				continue
			}
			if dropped > 0 {
				outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: "span", Reason: droppedSpanReason}] += int64(dropped)
			}
			txs = s.segmentsInWindow(txs, received, projectID, outcomes)
			spans = s.spansInWindow(spans, received, projectID, outcomes)
			// Each segment is a transaction; spans without theirs cost one, as an
			// item that writes rows (docs/security-review.md, ingest 3).
			parsed = append(parsed, limitedItem{category: "span", cost: max(len(txs), min(len(spans), 1)), txs: txs, spans: spans})
		case "check_in":
			c, err := event.ParseCheckIn(it.Payload, event.DefaultLimits)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			// The item has no timestamp: sent_at, which a resent envelope repeats,
			// corrected once per check-in, not once per item before it.
			ts := sentAt
			if !ts.IsZero() {
				ts = ts.Add(drift)
			}
			if s.tooOld(ts, received) {
				dropOld(outcomes, projectID, received, map[string]int{"monitor": 1})
				continue
			}
			checkIn := store.CheckIn{TS: s.eventTime(ts, received), CheckIn: c}
			parsed = append(parsed, limitedItem{category: "monitor", checkIns: []store.CheckIn{checkIn}})
		case "session", "sessions":
			rows, dropped := s.sessionRows(it, projectID, received, drift)
			if dropped > 0 {
				outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: "session", Reason: sessionInvalidReason}] += int64(dropped)
			}
			if len(rows) == 0 {
				free++
				continue
			}
			parsed = append(parsed, limitedItem{category: "session", cost: len(rows), sessions: rows})
		case "log":
			logs, dropped, err := event.ParseLogs(it.Payload, event.DefaultLimits)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			kept := logs[:0]
			for _, l := range logs {
				if !l.Timestamp.IsZero() {
					l.Timestamp = l.Timestamp.Add(drift)
				}
				if s.tooOld(l.Timestamp, received) {
					continue
				}
				l.Timestamp = s.eventTime(l.Timestamp, received)
				kept = append(kept, l)
			}
			dropOld(outcomes, projectID, received, map[string]int{"log_item": len(logs) - len(kept)})
			logs = kept
			if dropped > 0 {
				outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: "log_item", Reason: droppedLogReason}] += int64(dropped)
			}
			parsed = append(parsed, limitedItem{category: "log_item", cost: len(logs), logs: logs})
		case "client_report":
			if err := clientReport(it.Payload, projectID, received, outcomes); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			free++
		default:
			unsupported(it, projectID, received, outcomes)
			free++
		}
	}

	var rows []store.Row
	batch := store.Items{ProjectID: projectID, ReceivedAt: received, GroupLimited: project.SpanGroups >= s.cfg.MaxSpanGroups}
	limits := map[string]time.Duration{} // limited category -> retry after
	for _, it := range parsed {
		if ok, wait := s.allow(project, it); !ok {
			limits[it.category] = max(limits[it.category], wait)
			it.countDropped(outcomes, projectID, received)
			continue
		}
		if it.row != nil {
			rows = append(rows, *it.row)
		}
		batch.Transactions = append(batch.Transactions, it.txs...)
		batch.Spans = append(batch.Spans, it.spans...)
		batch.CheckIns = append(batch.CheckIns, it.checkIns...)
		batch.Logs = append(batch.Logs, it.logs...)
		batch.Sessions = append(batch.Sessions, it.sessions...)
	}
	if len(limits) > 0 {
		longest := setRateLimits(w, limits)
		// Every item limited: 429, and the SDK backs off. The outcomes are
		// best effort, like the request.
		if len(rows)+batch.Rows()+free == 0 {
			_ = s.buf.AddOutcomes(outcomes)
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(longest.Seconds()+0.999))))
			fail(w, http.StatusTooManyRequests, "rate limited")
			return
		}
	}

	// More rows than the whole buffer would be refused forever: say so for good.
	if batch.Rows() > s.cfg.BufferRows {
		fail(w, http.StatusRequestEntityTooLarge, "too many transactions, spans and logs in one envelope")
		return
	}
	for _, row := range rows {
		if err := s.buf.AddEvent(row); err != nil {
			unavailable(w, err)
			return
		}
	}
	if batch.Rows() > 0 {
		if err := s.buf.AddItems(batch); err != nil {
			unavailable(w, err)
			return
		}
	}
	if len(outcomes) > 0 {
		if err := s.buf.AddOutcomes(outcomes); err != nil {
			unavailable(w, err)
			return
		}
	}

	id := ""
	if len(rows) > 0 {
		id = hex.EncodeToString(rows[0].EventID[:])
	} else if b, err := hex.DecodeString(strings.ReplaceAll(headerEventID, "-", "")); err == nil && len(b) == 16 {
		id = hex.EncodeToString(b)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": id})
}

// limitedItem is a parsed item, with a rate limit: an event (category
// error), a transaction, a span v2 container whose segments are
// transactions, a log container (log_item); or without one: a check-in.
type limitedItem struct {
	category string // the Sentry category of X-Sentry-Rate-Limits
	cost     int    // tokens: one per event, transaction or log, 0 for no limit
	row      *store.Row
	txs      []*event.Transaction
	spans    []event.Span
	checkIns []store.CheckIn
	logs     []event.Log
	sessions []store.SessionRow
}

// allow takes the item's tokens from its project's bucket: errors_per_minute
// for events, transactions_per_minute for transactions and segments
// (docs/architecture.md, "Rate limit"), logs_per_minute for logs.
func (s *Server) allow(p store.Project, it limitedItem) (bool, time.Duration) {
	if it.cost == 0 {
		return true, 0
	}
	switch it.category {
	case "error":
		return s.projectLimit.AllowN(fmt.Sprintf("%d:error", p.ID), p.ErrorsPerMinute, it.cost)
	case "session":
		// Sessions are as many as app launches: the transactions' limit, in a bucket of their own.
		return s.projectLimit.AllowN(fmt.Sprintf("%d:session", p.ID), p.TransactionsPerMinute, it.cost)
	case "log_item":
		return s.projectLimit.AllowN(fmt.Sprintf("%d:log_item", p.ID), p.LogsPerMinute, it.cost)
	}
	return s.projectLimit.AllowN(fmt.Sprintf("%d:transaction", p.ID), p.TransactionsPerMinute, it.cost)
}

// countDropped counts a rate limited item in client_outcomes.
func (it limitedItem) countDropped(outcomes map[store.OutcomeKey]int64, projectID int64, received time.Time) {
	add := func(category string, n int) {
		if n > 0 {
			outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: category, Reason: rateLimitedReason}] += int64(n)
		}
	}
	if it.row != nil {
		add("error", 1)
	}
	add("transaction", len(it.txs))
	add("span", len(it.spans))
	add("log_item", len(it.logs))
	add("session", len(it.sessions))
}

// setRateLimits tells the SDK which categories to hold back and for how
// long, in Sentry's retry_after:categories:scope:reason_code format.
// It returns the longest wait.
func setRateLimits(w http.ResponseWriter, limits map[string]time.Duration) time.Duration {
	var entries []string
	longest := time.Duration(0)
	for _, category := range slices.Sorted(maps.Keys(limits)) {
		secs := max(1, int(limits[category].Seconds()+0.999))
		entries = append(entries, fmt.Sprintf("%d:%s:project:project_rate_limit", secs, category))
		longest = max(longest, limits[category])
	}
	w.Header().Set("X-Sentry-Rate-Limits", strings.Join(entries, ", "))
	return longest
}

func unavailable(w http.ResponseWriter, err error) {
	w.Header().Set("Retry-After", "5")
	fail(w, http.StatusServiceUnavailable, err.Error())
}

// unsupported counts an item ingest does not store, so the loss is visible in
// client_outcomes like the SDK's own discards.
func unsupported(it envelope.Item, projectID int64, received time.Time, outcomes map[store.OutcomeKey]int64) {
	category, ok := itemCategories[it.Type]
	if !ok {
		category = "other" // the type is the SDK's text, as a client report's names
	}
	var h struct {
		ItemCount int64 `json:"item_count"`
	}
	json.Unmarshal(it.Header, &h)
	quantity := int64(1)
	if h.ItemCount > 0 && h.ItemCount <= 1e6 {
		quantity = h.ItemCount // span and log containers carry several
	}
	outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: category, Reason: unsupportedReason}] += quantity
}

// bodyTimeout is how long a client has to send its whole body.
const bodyTimeout = 10 * time.Second

// readRaw reads the body as sent, at most MaxBodyBytes, within bodyTimeout.
func (s *Server) readRaw(w http.ResponseWriter, r *http.Request) ([]byte, int, error) {
	tooLarge := errors.New("request body too large")
	if r.ContentLength > s.cfg.MaxBodyBytes {
		return nil, http.StatusRequestEntityTooLarge, tooLarge
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, http.StatusRequestEntityTooLarge, tooLarge
		}
		return nil, http.StatusBadRequest, errors.New("reading the request body failed")
	}
	return raw, 0, nil
}

// decode decompresses a body read by readRaw (gzip, deflate, br, zstd), at
// most MaxDecompressedBytes.
func (s *Server) decode(r *http.Request, raw []byte) ([]byte, int, error) {
	var dec io.Reader
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
		return raw, 0, nil
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, http.StatusBadRequest, errors.New("invalid gzip body")
		}
		dec = zr
	case "deflate":
		// HTTP deflate is zlib-wrapped; some clients send raw deflate.
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			dec = zr
		} else {
			dec = flate.NewReader(bytes.NewReader(raw))
		}
	case "br":
		dec = brotli.NewReader(bytes.NewReader(raw))
	case "zstd":
		// MaxMemory also caps the window the frame header may ask for.
		zr, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxMemory(uint64(s.cfg.MaxDecompressedBytes)))
		if err != nil {
			return nil, http.StatusBadRequest, errors.New("invalid zstd body")
		}
		defer zr.Close()
		dec = zr
	default:
		return nil, http.StatusUnsupportedMediaType, fmt.Errorf("unsupported Content-Encoding %q", enc)
	}
	// One limit for every encoding: a decompression bomb stops here.
	body, err := io.ReadAll(io.LimitReader(dec, s.cfg.MaxDecompressedBytes+1))
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid compressed body")
	}
	if int64(len(body)) > s.cfg.MaxDecompressedBytes {
		return nil, http.StatusRequestEntityTooLarge, errors.New("decompressed body too large")
	}
	return body, 0, nil
}

func (s *Server) row(payload []byte, headerEventID string, projectID int64, received time.Time, drift time.Duration) (store.Row, error) {
	e, err := event.Parse(payload, headerEventID, event.DefaultLimits)
	if err != nil {
		return store.Row{}, err
	}
	if e.ID == [16]byte{} {
		rand.Read(e.ID[:])
	}
	if !e.Timestamp.IsZero() {
		e.Timestamp = e.Timestamp.Add(drift) // the payload keeps the SDK's
	}
	ts := s.eventTime(e.Timestamp, received)
	occurred := ts
	if !e.Timestamp.IsZero() && !e.Timestamp.After(received.Add(time.Minute)) {
		occurred = e.Timestamp
	}
	return store.Row{
		TS:               ts,
		OccurredAt:       occurred,
		ReceivedAt:       received,
		ProjectID:        projectID,
		EventID:          e.ID,
		Fingerprint:      e.Fingerprint,
		FingerprintParts: e.FingerprintParts,
		Level:            e.Level,
		Platform:         e.Platform,
		Environment:      e.Environment,
		Release:          e.Release,
		Title:            e.Title,
		Culprit:          e.Culprit,
		TraceID:          e.TraceID,
		Transaction:      e.Transaction,
		User:             e.User,
		Tags:             e.Tags,
		Payload:          e.Payload,
		Keep:             len(e.Payload) <= store.MaxKeptBytes,
	}, nil
}

// eventTime is the event's own timestamp unless it is missing, older than
// store.LateAfter (or the retention) or more than a minute in the future. The
// original stays in the payload.
func (s *Server) eventTime(ts, received time.Time) time.Time {
	if ts.IsZero() || ts.Before(s.oldest(received)) || ts.After(received.Add(time.Minute)) {
		return received
	}
	return ts
}

// tooOld reports whether a timestamp of a row outside events is older than
// store.LateAfter (or the retention): the row is dropped rather than written
// to a compressed chunk (docs/architecture.md, "Timestamp vecchi nelle altre
// tabelle").
func (s *Server) tooOld(ts, received time.Time) bool {
	return !ts.IsZero() && ts.Before(s.oldest(received))
}

// oldest is the oldest timestamp kept as sent: store.LateAfter, or the events
// retention if shorter (its bounds keep it at a week or more). Before the
// first key load the retention is unknown, and LateAfter applies.
func (s *Server) oldest(received time.Time) time.Time {
	limit := store.LateAfter
	if r := s.keys.EventsRetention(); r > 0 {
		limit = min(limit, r)
	}
	return received.Add(-limit)
}

// inWindow reports whether a row's time may be written: not older than the
// rows ingest accepts (oldest), at most a minute in the future. Only the
// start of an item is shifted and checked as a whole; each of its rows is
// checked here, since an SDK sets each one's time (docs/security-review.md,
// ingest 4).
func (s *Server) inWindow(ts, received time.Time) bool {
	return !ts.IsZero() && !ts.Before(s.oldest(received)) && !ts.After(received.Add(time.Minute))
}

// spansInWindow keeps the spans inWindow and counts the others: too_old,
// or invalid when in the future.
func (s *Server) spansInWindow(spans []event.Span, received time.Time, projectID int64, outcomes map[store.OutcomeKey]int64) []event.Span {
	kept := spans[:0]
	old, future := 0, 0
	for _, sp := range spans {
		switch {
		case s.inWindow(sp.Start, received):
			kept = append(kept, sp)
		case sp.Start.IsZero() || sp.Start.After(received):
			future++
		default:
			old++
		}
	}
	dropOld(outcomes, projectID, received, map[string]int{"span": old})
	if future > 0 {
		outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: "span", Reason: droppedSpanReason}] += int64(future)
	}
	return kept
}

// segmentsInWindow does for the segments of span items what spansInWindow does for spans.
func (s *Server) segmentsInWindow(txs []*event.Transaction, received time.Time, projectID int64, outcomes map[store.OutcomeKey]int64) []*event.Transaction {
	kept := txs[:0]
	for _, t := range txs {
		if s.inWindow(t.Start, received) {
			kept = append(kept, t)
			continue
		}
		dropOld(outcomes, projectID, received, map[string]int{"transaction": 1})
	}
	return kept
}

// dropOld counts rows dropped by tooOld, per category.
func dropOld(outcomes map[store.OutcomeKey]int64, projectID int64, received time.Time, counts map[string]int) {
	for category, n := range counts {
		if n > 0 {
			outcomes[store.OutcomeKey{Bucket: received.Truncate(time.Minute), ProjectID: projectID, Source: store.SourceServer, Category: category, Reason: tooOldReason}] += int64(n)
		}
	}
}

// shift moves transactions and spans to the arrival when the trace starts
// more than a minute in the future, all by the same correction, so a trace
// whose clock is ahead keeps its shape. Old traces are not moved: tooOld
// drops them after the shift.
func (s *Server) shift(start, received time.Time, txs []*event.Transaction, spans []event.Span) {
	if start.IsZero() || !start.After(received.Add(time.Minute)) {
		return
	}
	move(received.Sub(start), txs, spans)
}

// move shifts transactions and spans by d.
func move(d time.Duration, txs []*event.Transaction, spans []event.Span) {
	if d == 0 {
		return
	}
	for _, t := range txs {
		t.Start = t.Start.Add(d)
	}
	for i := range spans {
		spans[i].Start = spans[i].Start.Add(d)
	}
}

// Clock drift correction, as Sentry's Relay does it (ClockDriftProcessor in
// relay-event-normalization, docs/architecture.md, "Elaborazione
// nell'ingestion"): the envelope's sent_at is the SDK's clock when it sent
// it, so received - sent_at is how far that clock is off, and every
// timestamp of the envelope moves by it before the rules on old and future
// rows. Like Relay, from 55 minutes: below, the difference is network
// delay, retries and envelopes kept offline. SDKs write sent_at when they
// send, also an envelope kept on disk (sentry-javascript's offline
// transport rewrites it, sentry-cocoa and sentry-java set it before the
// request), so a late envelope has a right sent_at and old timestamps: the
// rules on old rows take it, not this correction.
const (
	minDrift = 55 * time.Minute
	// maxDrift: sent_at comes from the SDK. A larger "drift" is a hostile or
	// broken header, and is ignored rather than trusted.
	maxDrift = 30 * 24 * time.Hour
)

// clockDrift is the correction for an envelope sent at sentAt, in whole
// seconds, so the retry of an envelope, sent again with a new sent_at, gets
// the same timestamps unless the network delay crosses a second; 0 without
// sent_at, within minDrift or beyond maxDrift.
func clockDrift(sentAt, received time.Time) time.Duration {
	if sentAt.IsZero() {
		return 0
	}
	d := received.Sub(sentAt)
	if d.Abs() <= minDrift || d.Abs() > maxDrift {
		return 0
	}
	return d.Round(time.Second)
}

func earliest(txs []*event.Transaction, spans []event.Span) time.Time {
	var first time.Time
	for _, t := range txs {
		if first.IsZero() || t.Start.Before(first) {
			first = t.Start
		}
	}
	for _, sp := range spans {
		if first.IsZero() || sp.Start.Before(first) {
			first = sp.Start
		}
	}
	return first
}

const maxOutcomesPerReport = 100

// Data categories and discard reasons of the Sentry protocol (Relay's
// DataCategory, the SDKs' client report reasons). A client report's names
// outside them are stored as "other": SDK text as keys would let one DSN key
// add thousands of rows to client_outcomes with every request
// (docs/security-review.md, ingest 5).
var (
	knownCategories = set("default", "error", "transaction", "security", "attachment", "attachment_item", "session",
		"profile", "profile_chunk", "profile_chunk_ui", "profile_duration", "replay", "replay_video", "monitor", "monitor_seat",
		"span", "log_item", "log_byte", "feedback", "user_report", "user_report_v2", "metric_bucket", "trace_metric", "uptime")
	knownReasons = set("queue_overflow", "cache_overflow", "buffer_overflow", "ratelimit_backoff", "network_error",
		"sample_rate", "before_send", "event_processor", "send_error", "internal_sdk_error", "insufficient_data",
		"backpressure", "ignored")
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// known is name when the list has it, "other" when it doesn't.
func known(list map[string]bool, name string) string {
	if list[name] {
		return name
	}
	return "other"
}

// clientReport adds a client_report's discarded counts to outcomes, bucketed
// by the minute the report arrived. Categories and reasons are the SDK's when
// the protocol knows them, "other" when it doesn't.
func clientReport(payload []byte, projectID int64, received time.Time, outcomes map[store.OutcomeKey]int64) error {
	var report struct {
		Discarded []struct {
			Reason, Category string
			Quantity         int64
		} `json:"discarded_events"`
	}
	if err := json.Unmarshal(payload, &report); err != nil {
		return errors.New("invalid client_report")
	}
	if len(report.Discarded) > maxOutcomesPerReport {
		return errors.New("client_report has too many entries")
	}
	bucket := received.Truncate(time.Minute)
	for _, d := range report.Discarded {
		if d.Quantity <= 0 || d.Quantity > 1e9 || d.Category == "" || d.Reason == "" {
			continue
		}
		category, reason := known(knownCategories, d.Category), known(knownReasons, d.Reason)
		outcomes[store.OutcomeKey{Bucket: bucket, ProjectID: projectID, Source: store.SourceSDK, Category: category, Reason: reason}] += d.Quantity
	}
	return nil
}

// sentryKey reads the key from X-Sentry-Auth or the sentry_key parameter.
func sentryKey(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("X-Sentry-Auth"))
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "Sentry ") {
		auth = auth[7:]
	}
	for part := range strings.SplitSeq(auth, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && strings.TrimSpace(k) == "sentry_key" {
			return strings.TrimSpace(v)
		}
	}
	return r.URL.Query().Get("sentry_key")
}

// clientIP is the peer address, or the last address in X-Forwarded-For that
// is not a trusted proxy when the peer is one.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !s.trusted(peer) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		if !s.trusted(addr) {
			return addr.String()
		}
	}
	return host
}

func (s *Server) trusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// LogStats logs the totals since the process started.
func (s *Server) LogStats() {
	slog.Info("ingest stats",
		"events_written", s.buf.Written.Load(), "events_dropped", s.buf.Dropped.Load(),
		"trace_rows_written", s.buf.TraceRowsWritten.Load(), "trace_rows_dropped", s.buf.TraceRowsDropped.Load(),
		"ip_buckets", s.ipLimit.Len(), "project_buckets", s.projectLimit.Len())
}

// Prune drops idle rate limit buckets.
func (s *Server) Prune() {
	s.ipLimit.Prune()
	s.projectLimit.Prune()
}

// sessionRows reads a `session` or `sessions` item into rows (docs/
// architecture.md, "Release health"), and how many it dropped as invalid.
// Their time is corrected like an event's: a row older than LateAfter, or
// in the future, is stored at the arrival, since a crash sent days later at
// the next launch of an app must still count. The did is hashed with the
// project and never kept; the key is a hash of the item and the group, so a
// resent item repeats it.
func (s *Server) sessionRows(it envelope.Item, projectID int64, received time.Time, drift time.Duration) ([]store.SessionRow, int) {
	var sessions []event.Session
	dropped := 0
	if it.Type == "session" {
		one, err := event.ParseSession(it.Payload, event.DefaultLimits)
		if err != nil {
			return nil, 1
		}
		sessions = []event.Session{*one}
	} else {
		var err error
		if sessions, dropped, err = event.ParseSessions(it.Payload, event.DefaultLimits); err != nil {
			return nil, 1
		}
	}
	rows := make([]store.SessionRow, len(sessions))
	for i := range sessions {
		ts := sessions[i].Timestamp
		if !ts.IsZero() {
			ts = ts.Add(drift)
		}
		key := sha256.Sum256(append(binary.BigEndian.AppendUint32(nil, uint32(i)), it.Payload...))
		rows[i] = store.SessionRow{TS: s.eventTime(ts, received), Session: &sessions[i]}
		copy(rows[i].Key[:], key[:16])
		if did := sessions[i].DID; did != "" {
			h := sha256.Sum256([]byte(strconv.FormatInt(projectID, 10) + "\x00" + did))
			rows[i].DIDHash = hex.EncodeToString(h[:])
			sessions[i].DID = "" // never past here
		}
	}
	return rows, dropped
}

// Command replay sends transactions to an ingest service at a steady rate,
// to measure how many it sustains (docs/deploy.md). Development only: it
// takes the transaction of a fixture envelope as a template and sends it
// again and again with a new event_id, trace_id, span ids and timestamps,
// and as many spans as asked (the fixture's, repeated; -1 keeps them as they
// are). Durations vary around 200 ms, so charts and percentiles have a shape.
// With -logs N it sends log items instead, N logs each: bodies of about 200
// bytes with 5 attributes, levels and trace ids varied.
//
//	go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 1 -key <public key> -rate 200 -spans 30 -duration 60s
//	go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 1 -key <public key> -rate 200 -logs 100 -duration 60s
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8090", "ingest base URL")
	project := flag.Int("project", 1, "project id")
	key := flag.String("key", "", "public DSN key")
	fixture := flag.String("fixture", "fixtures/envelopes/sentry.php.laravel/4.31.0/n-plus-one-transaction.envelope", "envelope with a transaction item")
	rate := flag.Int("rate", 100, "transactions per second")
	spans := flag.Int("spans", 30, "spans per transaction; -1 sends the fixture's own")
	duration := flag.Duration("duration", 30*time.Second, "how long to send")
	workers := flag.Int("workers", 32, "concurrent requests")
	logs := flag.Int("logs", 0, "send log items of this many logs instead of transactions")
	flag.Parse()
	if *key == "" || *rate <= 0 || *spans < -1 || *logs < 0 {
		flag.Usage()
		os.Exit(2)
	}

	build, rowsPerEnvelope := logEnvelope(*logs), *logs
	if *logs == 0 {
		tmpl, err := template(*fixture, *spans)
		if err != nil {
			log.Fatal(err)
		}
		build, rowsPerEnvelope = tmpl.envelope, len(tmpl.spans)+1
	}
	endpoint := fmt.Sprintf("%s/api/%d/envelope/", strings.TrimRight(*url, "/"), *project)
	auth := "Sentry sentry_version=7, sentry_key=" + *key + ", sentry_client=ronda-replay/1"

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *duration)
	defer cancel()

	var sent, ok, unavailable, other, late atomic.Int64
	var firstErr atomic.Value
	jobs := make(chan struct{}, *workers)
	// One kept-alive connection per worker, or the client runs out of ports.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *workers}}
	var wg sync.WaitGroup
	for range *workers {
		wg.Go(func() {
			for range jobs {
				body := build(time.Now())
				req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
				req.Header.Set("X-Sentry-Auth", auth)
				req.Header.Set("Content-Type", "application/x-sentry-envelope")
				resp, err := client.Do(req)
				sent.Add(1)
				if err != nil {
					other.Add(1)
					firstErr.CompareAndSwap(nil, err.Error())
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusOK:
					ok.Add(1)
				case http.StatusServiceUnavailable, http.StatusTooManyRequests:
					unavailable.Add(1)
				default:
					other.Add(1)
					firstErr.CompareAndSwap(nil, resp.Status)
				}
			}
		})
	}

	// Every 10 ms, as many as are due by now: a ticker at 1/rate loses ticks.
	tick := time.NewTicker(10 * time.Millisecond)
	report := time.NewTicker(time.Second)
	start := time.Now()
	var last, queued int64
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-tick.C:
			for due := int64(time.Since(start).Seconds() * float64(*rate)); queued < due; queued++ {
				select {
				case jobs <- struct{}{}:
				default:
					late.Add(1) // every worker busy: the rate is not reached
				}
			}
		case <-report.C:
			n := ok.Load()
			fmt.Printf("%4.0fs  ok %6d/s  503/429 %6d  other %4d  not sent %6d\n",
				time.Since(start).Seconds(), n-last, unavailable.Load(), other.Load(), late.Load())
			last = n
		}
	}
	close(jobs)
	wg.Wait()
	secs := time.Since(start).Seconds()
	fmt.Printf("total: sent %d, ok %d (%.0f envelopes/s, %.0f rows/s), 503/429 %d, other %d, not sent %d\n",
		sent.Load(), ok.Load(), float64(ok.Load())/secs, float64(ok.Load())*float64(rowsPerEnvelope)/secs,
		unavailable.Load(), other.Load(), late.Load())
	if e := firstErr.Load(); e != nil {
		fmt.Println("first other:", e)
	}
}

type tmpl struct {
	tx    map[string]any // the fixture's transaction, without spans
	spans []map[string]any
}

// template reads the first transaction of an envelope and repeats its spans
// up to n.
func template(path string, n int) (*tmpl, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(data, []byte("\n"))
	for i := 1; i+1 < len(lines); i += 2 {
		var h struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(lines[i], &h) != nil || h.Type != "transaction" {
			continue
		}
		var tx map[string]any
		if err := json.Unmarshal(lines[i+1], &tx); err != nil {
			return nil, err
		}
		raw, _ := tx["spans"].([]any)
		delete(tx, "spans")
		if len(raw) == 0 && n > 0 {
			return nil, fmt.Errorf("%s: the transaction has no spans to repeat", path)
		}
		if n < 0 {
			n = len(raw)
		}
		t := &tmpl{tx: tx}
		for j := range n {
			t.spans = append(t.spans, raw[j%len(raw)].(map[string]any))
		}
		return t, nil
	}
	return nil, fmt.Errorf("%s: no transaction item", path)
}

// envelope builds a new transaction ending at now, about 200 ms long (log-
// normal), its spans one after the other inside it, of random lengths.
func (t *tmpl) envelope(now time.Time) []byte {
	traceID, rootID := id(16), id(8)
	end := float64(now.UnixMicro()) / 1e6
	length := 0.2 * math.Exp(0.6*mrand.NormFloat64())
	start := end - length

	tx := make(map[string]any, len(t.tx)+1)
	for k, v := range t.tx {
		tx[k] = v
	}
	tx["event_id"] = id(16)
	tx["start_timestamp"], tx["timestamp"] = start, end
	trace := map[string]any{}
	if c, ok := t.tx["contexts"].(map[string]any); ok {
		if tc, ok := c["trace"].(map[string]any); ok {
			for k, v := range tc {
				trace[k] = v
			}
		}
	}
	trace["trace_id"], trace["span_id"] = traceID, rootID
	delete(trace, "parent_span_id")
	tx["contexts"] = map[string]any{"trace": trace}

	weights, total := make([]float64, len(t.spans)), 0.0
	for i := range weights {
		weights[i] = mrand.ExpFloat64()
		total += weights[i]
	}
	spans := make([]any, len(t.spans))
	at := start
	for i, s := range t.spans {
		c := make(map[string]any, len(s))
		for k, v := range s {
			c[k] = v
		}
		next := at + length*weights[i]/total
		c["span_id"], c["parent_span_id"], c["trace_id"] = id(8), rootID, traceID
		c["start_timestamp"], c["timestamp"] = at, next
		spans[i] = c
		at = next
	}
	tx["spans"] = spans

	payload, _ := json.Marshal(tx)
	header, _ := json.Marshal(map[string]any{
		"event_id": tx["event_id"],
		"sent_at":  now.UTC().Format(time.RFC3339Nano),
		"trace":    map[string]string{"trace_id": traceID, "sample_rate": "1"},
	})
	var b bytes.Buffer
	b.Write(header)
	fmt.Fprintf(&b, "\n{\"type\":\"transaction\",\"length\":%d}\n", len(payload))
	b.Write(payload)
	b.WriteByte('\n')
	return b.Bytes()
}

var (
	levels = []string{"debug", "info", "info", "info", "warn", "error"}
	words  = strings.Fields("order shipped payment declined user signed in cache warmed report generated invoice sent queue drained retry scheduled webhook delivered session expired export finished")
)

// logEnvelope builds envelopes of one log item with n logs, each with a body
// of about 200 bytes, the environment and 5 attributes.
func logEnvelope(n int) func(time.Time) []byte {
	return func(now time.Time) []byte {
		traceID := id(16)
		logs := make([]map[string]any, n)
		for i := range logs {
			var body strings.Builder
			for body.Len() < 190 {
				body.WriteString(words[mrand.IntN(len(words))])
				body.WriteByte(' ')
			}
			fmt.Fprintf(&body, "#%d", mrand.IntN(100000))
			logs[i] = map[string]any{
				"timestamp": float64(now.UnixMicro())/1e6 + float64(i)/1e6,
				"level":     levels[mrand.IntN(len(levels))],
				"body":      body.String(),
				"trace_id":  traceID,
				"attributes": map[string]any{
					"sentry.environment": map[string]any{"type": "string", "value": "production"},
					"user.id":            map[string]any{"type": "integer", "value": mrand.IntN(5000)},
					"http.route":         map[string]any{"type": "string", "value": "/orders/{id}"},
					"duration_ms":        map[string]any{"type": "double", "value": mrand.Float64() * 500},
					"cache.hit":          map[string]any{"type": "boolean", "value": mrand.IntN(2) == 0},
					"order.id":           map[string]any{"type": "string", "value": id(6)},
				},
			}
		}
		payload, _ := json.Marshal(map[string]any{"items": logs})
		var b bytes.Buffer
		fmt.Fprintf(&b, `{"sent_at":%q}`, now.UTC().Format(time.RFC3339Nano))
		fmt.Fprintf(&b, "\n{\"type\":\"log\",\"item_count\":%d,\"content_type\":\"application/vnd.sentry.items.log+json\",\"length\":%d}\n", n, len(payload))
		b.Write(payload)
		b.WriteByte('\n')
		return b.Bytes()
	}
}

func id(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Package config reads the ingest service settings from the environment.
package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"ronda/telemetry/event"
)

type Config struct {
	Addr        string // RONDA_INGEST_ADDR
	DatabaseURL string // RONDA_DATABASE_URL, as the ronda_ingest role

	MaxBodyBytes         int64 // RONDA_MAX_BODY_BYTES: compressed request body
	MaxDecompressedBytes int64 // RONDA_MAX_DECOMPRESSED_BYTES
	MaxItemBytes         int   // RONDA_MAX_ITEM_BYTES
	MaxItems             int   // RONDA_MAX_ITEMS per envelope

	KeyRefresh      time.Duration // RONDA_KEY_REFRESH: how long a revoked key keeps working
	MaxSpanGroups   int64         // RONDA_MAX_SPAN_GROUPS: span groups per project, checked at each key refresh
	EventsRetention time.Duration // RONDA_EVENTS_RETENTION: older event timestamps use the receive time

	FlushInterval  time.Duration // RONDA_FLUSH_INTERVAL
	FlushRows      int           // RONDA_FLUSH_ROWS: rows per write (a transaction with 30 spans is 31)
	BufferRows     int           // RONDA_BUFFER_ROWS: events, transactions and spans waiting to be written
	BufferBytes    int           // RONDA_BUFFER_BYTES: their payloads, in bytes
	WriteRetries   int           // RONDA_WRITE_RETRIES before a batch is dropped
	ShutdownWait   time.Duration // RONDA_SHUTDOWN_TIMEOUT: to drain requests and the buffer
	MaxConcurrent  int           // RONDA_MAX_CONCURRENT: requests decoded at once, which bounds memory
	IPPerMinute    int           // RONDA_IP_PER_MINUTE: requests per client IP
	RateLimitKeys  int           // RONDA_RATE_LIMIT_KEYS: buckets kept in memory per limiter
	TrustedProxies []netip.Prefix
}

// FromEnv reads the configuration; RONDA_DATABASE_URL is required.
func FromEnv() (Config, error) {
	r := reader{}
	c := Config{
		Addr:                 r.str("RONDA_INGEST_ADDR", "127.0.0.1:8090"),
		DatabaseURL:          r.str("RONDA_DATABASE_URL", ""),
		MaxBodyBytes:         int64(r.int("RONDA_MAX_BODY_BYTES", 1<<20)),
		MaxDecompressedBytes: int64(r.int("RONDA_MAX_DECOMPRESSED_BYTES", 10<<20)),
		MaxItemBytes:         r.int("RONDA_MAX_ITEM_BYTES", 1<<20),
		MaxItems:             r.int("RONDA_MAX_ITEMS", 100),
		KeyRefresh:           r.duration("RONDA_KEY_REFRESH", 30*time.Second),
		MaxSpanGroups:        int64(r.int("RONDA_MAX_SPAN_GROUPS", 20000)),
		EventsRetention:      r.duration("RONDA_EVENTS_RETENTION", 30*24*time.Hour),
		FlushInterval:        r.duration("RONDA_FLUSH_INTERVAL", 500*time.Millisecond),
		FlushRows:            r.int("RONDA_FLUSH_ROWS", 1000),
		BufferRows:           r.int("RONDA_BUFFER_ROWS", 10000),
		BufferBytes:          r.int("RONDA_BUFFER_BYTES", 64<<20),
		WriteRetries:         r.int("RONDA_WRITE_RETRIES", 3),
		ShutdownWait:         r.duration("RONDA_SHUTDOWN_TIMEOUT", 15*time.Second),
		MaxConcurrent:        r.int("RONDA_MAX_CONCURRENT", 32),
		IPPerMinute:          r.int("RONDA_IP_PER_MINUTE", 600),
		RateLimitKeys:        r.int("RONDA_RATE_LIMIT_KEYS", 100000),
	}
	// Client IPs come from X-Forwarded-For only behind these proxies (CIDRs, comma separated).
	for _, cidr := range strings.FieldsFunc(r.str("RONDA_TRUSTED_PROXIES", ""), func(c rune) bool { return c == ',' || c == ' ' }) {
		p, err := netip.ParsePrefix(cidr)
		if err != nil {
			r.err = fmt.Errorf("RONDA_TRUSTED_PROXIES: %w", err)
			break
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}
	if r.err == nil && c.DatabaseURL == "" {
		r.err = fmt.Errorf("RONDA_DATABASE_URL is required")
	}
	if r.err == nil && c.FlushRows > c.BufferRows {
		r.err = fmt.Errorf("RONDA_FLUSH_ROWS (%d) is larger than RONDA_BUFFER_ROWS (%d)", c.FlushRows, c.BufferRows)
	}
	// A transaction with the most spans must fit, or its envelope gets 503 forever.
	if maxTrace := event.DefaultLimits.MaxSpans + 1; r.err == nil && c.BufferRows < maxTrace {
		r.err = fmt.Errorf("RONDA_BUFFER_ROWS (%d) must hold a transaction with its spans (%d rows)", c.BufferRows, maxTrace)
	}
	if r.err == nil && c.MaxSpanGroups < 1 {
		r.err = fmt.Errorf("RONDA_MAX_SPAN_GROUPS (%d) must be at least 1", c.MaxSpanGroups)
	}
	return c, r.err
}

// reader keeps the first parse error, so FromEnv reads every variable in one pass.
type reader struct{ err error }

func (r *reader) str(name, def string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return def
}

func (r *reader) int(name string, def int) int {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		if r.err == nil {
			r.err = fmt.Errorf("%s: want a positive integer, got %q", name, v)
		}
		return def
	}
	return n
}

func (r *reader) duration(name string, def time.Duration) time.Duration {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		if r.err == nil {
			r.err = fmt.Errorf("%s: want a positive duration like 30s, got %q", name, v)
		}
		return def
	}
	return d
}

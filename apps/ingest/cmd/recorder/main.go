// Command recorder is a development-only tool that saves the envelopes sent
// by Sentry SDKs to disk, byte for byte, so they can become test fixtures.
// It is never built into the production image.
package main

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ronda/telemetry/envelope"
)

const maxItems = 1000

func main() {
	addr := flag.String("addr", "127.0.0.1:8099", "listen address")
	dir := flag.String("dir", "fixtures/_captured", "directory for captured envelopes")
	maxBody := flag.Int64("max-body", 20<<20, "maximum body size in bytes, after decompression")
	flag.Parse()

	if !isLoopback(*addr) {
		log.Printf("WARNING: listening on %s, not loopback: anyone on the network can send envelopes", *addr)
	}
	log.Printf("recording to %s, listening on http://%s (DSN: http://anykey@%s/1)", *dir, *addr, *addr)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newHandler(*dir, *maxBody),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

type recorder struct {
	dir     string
	maxBody int64
	seq     atomic.Uint64

	mu       sync.Mutex
	scenario string
	captures []capture
}

type capture struct {
	Scenario string   `json:"scenario"`
	SDK      string   `json:"sdk"`
	Version  string   `json:"version"`
	Types    []string `json:"types"`
	Bytes    int      `json:"bytes"`
	File     string   `json:"file"`
}

func newHandler(dir string, maxBody int64) http.Handler {
	rec := &recorder{dir: dir, maxBody: maxBody, scenario: "unsorted"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/{project_id}/envelope/", rec.handle)
	mux.HandleFunc("POST /api/{project_id}/store/", rec.handle)
	mux.HandleFunc("OPTIONS /api/{project_id}/{endpoint}/", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("POST /_ronda/scenario", rec.setScenario)
	mux.HandleFunc("GET /_ronda/captures", rec.listCaptures)
	return cors(mux)
}

var scenarioName = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func (rec *recorder) setScenario(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || !scenarioName.MatchString(req.Name) {
		http.Error(w, "name must match [a-z0-9-]{1,64}", http.StatusBadRequest)
		return
	}

	rec.mu.Lock()
	rec.scenario = req.Name
	rec.mu.Unlock()

	log.Printf("scenario: %s", req.Name)
	writeJSON(w, map[string]string{"name": req.Name})
}

func (rec *recorder) listCaptures(w http.ResponseWriter, r *http.Request) {
	rec.mu.Lock()
	scenario := r.URL.Query().Get("scenario")
	if scenario == "" {
		scenario = rec.scenario
	}
	found := []capture{}
	for _, c := range rec.captures {
		if c.Scenario == scenario {
			found = append(found, c)
		}
	}
	rec.mu.Unlock()

	writeJSON(w, map[string]any{"scenario": scenario, "captures": found})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// cors is permissive on purpose: the recorder only ever runs on a
// developer machine, and the browser SDK needs it.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "*")
		h.Set("Access-Control-Expose-Headers", "X-Sentry-Error, X-Sentry-Rate-Limits, Retry-After")
		next.ServeHTTP(w, r)
	})
}

func (rec *recorder) handle(w http.ResponseWriter, r *http.Request) {
	rec.mu.Lock()
	scenario := rec.scenario
	rec.mu.Unlock()

	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	body, err := rec.readBody(w, r, encoding)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		log.Printf("rejected %s: %v", r.URL.Path, err)
		http.Error(w, err.Error(), status)
		return
	}

	var header envelope.Header
	var types []string
	switch {
	case !decodable(encoding):
		log.Printf("unsupported Content-Encoding %q: saving body as received", encoding)
		types = []string{"undecoded"}
	case strings.HasSuffix(r.URL.Path, "/store/"):
		if err := json.Unmarshal(body, &header); err != nil {
			log.Printf("rejected %s: invalid event JSON: %v", r.URL.Path, err)
			http.Error(w, "invalid event JSON", http.StatusBadRequest)
			return
		}
		types = []string{"store"}
	default:
		env, err := envelope.Parse(body, envelope.Limits{MaxItems: maxItems, MaxItemSize: int(rec.maxBody)})
		if err != nil {
			status := http.StatusBadRequest
			var perr *envelope.Error
			if errors.As(err, &perr) && perr.Kind != envelope.Malformed {
				status = http.StatusRequestEntityTooLarge
			}
			log.Printf("rejected %s: %v", r.URL.Path, err)
			http.Error(w, err.Error(), status)
			return
		}
		header = env.Header
		for _, it := range env.Items {
			types = append(types, it.Type)
		}
	}

	sdkName, sdkVersion := header.SDK.Name, header.SDK.Version
	if sdkName == "" {
		sdkName, sdkVersion = sdkFromRequest(r)
	}

	path, err := rec.save(r, body, encoding, filepath.Join(safeName(sdkName), safeName(sdkVersion), scenario), types)
	if err != nil {
		log.Printf("save failed: %v", err)
		http.Error(w, "save failed", http.StatusInternalServerError)
		return
	}
	log.Printf("[%s] %s/%s items=%s bytes=%d -> %s", scenario, sdkName, sdkVersion, strings.Join(types, ","), len(body), path)

	rec.mu.Lock()
	rec.captures = append(rec.captures, capture{scenario, sdkName, sdkVersion, types, len(body), path})
	rec.mu.Unlock()

	id := header.EventID
	if id == "" {
		id = newEventID()
	}
	writeJSON(w, map[string]string{"id": id})
}

var errTooLarge = errors.New("body too large")

func decodable(encoding string) bool {
	switch encoding {
	case "", "identity", "gzip", "x-gzip", "deflate":
		return true
	}
	return false
}

// readBody returns the body after decompression, never reading more than
// maxBody bytes from either the wire or the decompressor.
func (rec *recorder) readBody(w http.ResponseWriter, r *http.Request, encoding string) ([]byte, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, rec.maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, errTooLarge
		}
		return nil, err
	}

	var dec io.Reader
	switch encoding {
	case "gzip", "x-gzip":
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		dec = gz
	case "deflate":
		// HTTP deflate is zlib-wrapped, but some clients send raw deflate.
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			dec = zr
		} else {
			dec = flate.NewReader(bytes.NewReader(raw))
		}
	default:
		return raw, nil
	}

	body, err := io.ReadAll(io.LimitReader(dec, rec.maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", encoding, err)
	}
	if int64(len(body)) > rec.maxBody {
		return nil, errTooLarge
	}
	return body, nil
}

// sdkFromRequest falls back to sentry_client ("name/version") from
// X-Sentry-Auth or the query string, then to the User-Agent.
func sdkFromRequest(r *http.Request) (string, string) {
	client := authParams(r.Header.Get("X-Sentry-Auth"))["sentry_client"]
	if client == "" {
		client = r.URL.Query().Get("sentry_client")
	}
	if client == "" {
		client, _, _ = strings.Cut(r.UserAgent(), " ")
	}
	name, version, _ := strings.Cut(client, "/")
	return name, version
}

func authParams(header string) map[string]string {
	params := map[string]string{}
	header = strings.TrimSpace(header)
	if len(header) >= 7 && strings.EqualFold(header[:7], "sentry ") {
		header = header[7:]
	}
	for part := range strings.SplitSeq(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		params[k] = v
	}
	return params
}

// save writes the body under rec.dir/sub, where sub is built only from
// sanitized names and a validated scenario.
func (rec *recorder) save(r *http.Request, body []byte, encoding, sub string, types []string) (string, error) {
	dir := filepath.Join(rec.dir, sub)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	now := time.Now().UTC()
	base := fmt.Sprintf("%s-%06d-%s", now.Format("20060102T150405.000Z"), rec.seq.Add(1), safeName(itemTypes(types)))
	path := filepath.Join(dir, base+".envelope")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return "", err
	}

	meta, err := json.MarshalIndent(map[string]any{
		"method":     r.Method,
		"path":       r.URL.Path,
		"query":      redactQuery(r.URL.Query()),
		"headers":    redactHeaders(r.Header),
		"encoding":   encoding,
		"decoded":    decodable(encoding),
		"bytes":      len(body),
		"receivedAt": now.Format(time.RFC3339Nano),
	}, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(filepath.Join(dir, base+".meta.json"), meta, 0o644)
}

func itemTypes(types []string) string {
	if len(types) == 0 {
		return "empty"
	}
	var uniq []string
	seen := map[string]bool{}
	for _, t := range types {
		if !seen[t] {
			seen[t] = true
			uniq = append(uniq, t)
		}
	}
	return strings.Join(uniq, "+")
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._+-]`)

// safeName turns SDK-controlled strings into a single, harmless path
// segment: no separators, no "..", bounded length.
func safeName(s string) string {
	s = unsafeChars.ReplaceAllString(s, "_")
	if len(s) > 64 {
		s = s[:64]
	}
	if strings.Trim(s, ".") == "" {
		return "unknown"
	}
	return s
}

var secretParam = regexp.MustCompile(`(?i)(sentry_key|sentry_secret)=[^,\s]*`)

func redactHeaders(h http.Header) http.Header {
	out := h.Clone()
	for _, name := range []string{"Authorization", "Cookie"} {
		if out.Get(name) != "" {
			out.Set(name, "REDACTED")
		}
	}
	for i, v := range out.Values("X-Sentry-Auth") {
		out["X-Sentry-Auth"][i] = secretParam.ReplaceAllString(v, "$1=REDACTED")
	}
	return out
}

func redactQuery(q map[string][]string) map[string][]string {
	for _, k := range []string{"sentry_key", "sentry_secret"} {
		if _, ok := q[k]; ok {
			q[k] = []string{"REDACTED"}
		}
	}
	return q
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

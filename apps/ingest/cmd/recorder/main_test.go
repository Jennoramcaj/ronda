package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const laravelEnvelope = `{"event_id":"9ec79c33ec9942ab8353589fcb2e04dc","sdk":{"name":"sentry.php.laravel","version":"4.10.0"}}
{"type":"event","length":13}
{"message":1}
{"type":"client_report"}
{"discarded_events":[]}
`

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func post(h http.Handler, path string, body []byte, encoding string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=sentry.php/4.0.0, sentry_key=topsecret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGzipEnvelopeIsSavedAsReceived(t *testing.T) {
	dir := t.TempDir()
	h := newHandler(dir, 1<<20)

	res := post(h, "/api/1/envelope/?sentry_key=topsecret", gzipped(t, []byte(laravelEnvelope)), "gzip")

	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	var got map[string]string
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got["id"] != "9ec79c33ec9942ab8353589fcb2e04dc" {
		t.Fatalf("unexpected response %s", res.Body)
	}

	files, _ := filepath.Glob(filepath.Join(dir, "sentry.php.laravel", "4.10.0", "unsorted", "*-event+client_report.envelope"))
	if len(files) != 1 {
		t.Fatalf("expected one envelope, found %v", files)
	}
	saved, _ := os.ReadFile(files[0])
	if string(saved) != laravelEnvelope {
		t.Errorf("saved bytes differ:\n%q", saved)
	}
	meta, err := os.ReadFile(strings.TrimSuffix(files[0], ".envelope") + ".meta.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(meta, []byte("topsecret")) || !bytes.Contains(meta, []byte("sentry_client=sentry.php/4.0.0")) {
		t.Errorf("meta does not redact keys correctly:\n%s", meta)
	}
}

func TestBodyOverLimitIsRejected(t *testing.T) {
	bomb := gzipped(t, append([]byte("{}\n{\"type\":\"event\"}\n"), make([]byte, 4096)...))

	res := post(newHandler(t.TempDir(), 1024), "/api/1/envelope/", bomb, "gzip")

	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", res.Code)
	}
}

func TestMalformedEnvelopeIsRejected(t *testing.T) {
	dir := t.TempDir()

	res := post(newHandler(dir, 1<<20), "/api/1/envelope/", []byte("not json\n"), "")

	if res.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", res.Code)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("malformed envelope was saved: %v", entries)
	}
}

func TestSDKNamesCannotEscapeTheCaptureDir(t *testing.T) {
	dir := t.TempDir()
	body := `{"sdk":{"name":"../../etc","version":".."}}` + "\n"

	res := post(newHandler(dir, 1<<20), "/api/1/envelope/", []byte(body), "")

	if res.Code != http.StatusOK {
		t.Fatalf("status %d", res.Code)
	}
	files, _ := filepath.Glob(filepath.Join(dir, ".._.._etc", "unknown", "unsorted", "*.envelope"))
	if len(files) != 1 {
		t.Fatalf("expected envelope under sanitized dir, found %v", files)
	}
}

func TestPreflightAllowsAnyOrigin(t *testing.T) {
	req := httptest.NewRequest(http.MethodOptions, "/api/1/envelope/", nil)
	res := httptest.NewRecorder()

	newHandler(t.TempDir(), 1024).ServeHTTP(res, req)

	if res.Code != http.StatusOK || res.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("status %d, headers %v", res.Code, res.Header())
	}
}

func setScenario(h http.Handler, body string) int {
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/_ronda/scenario", strings.NewReader(body)))
	return res.Code
}

func TestScenarioGroupsCaptures(t *testing.T) {
	dir := t.TempDir()
	h := newHandler(dir, 1<<20)

	if code := setScenario(h, `{"name":"n-plus-one"}`); code != http.StatusOK {
		t.Fatalf("set scenario: status %d", code)
	}
	post(h, "/api/1/envelope/", []byte(laravelEnvelope), "")

	files, _ := filepath.Glob(filepath.Join(dir, "sentry.php.laravel", "4.10.0", "n-plus-one", "*.envelope"))
	if len(files) != 1 {
		t.Fatalf("expected envelope in scenario dir, found %v", files)
	}

	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/_ronda/captures?scenario=n-plus-one", nil))
	var got struct {
		Captures []capture `json:"captures"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Captures) != 1 || got.Captures[0].SDK != "sentry.php.laravel" || got.Captures[0].Version != "4.10.0" ||
		strings.Join(got.Captures[0].Types, ",") != "event,client_report" {
		t.Fatalf("unexpected captures %+v", got.Captures)
	}

	res = httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/_ronda/captures?scenario=other", nil))
	if !strings.Contains(res.Body.String(), `"captures":[]`) {
		t.Errorf("other scenario should be empty: %s", res.Body)
	}
}

func TestInvalidScenarioNamesAreRejected(t *testing.T) {
	h := newHandler(t.TempDir(), 1024)

	for _, body := range []string{
		`{"name":"../x"}`,
		`{"name":"a/b"}`,
		`{"name":"Upper"}`,
		`{"name":""}`,
		`{"name":"` + strings.Repeat("a", 65) + `"}`,
		`not json`,
	} {
		if code := setScenario(h, body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, code)
		}
	}
}

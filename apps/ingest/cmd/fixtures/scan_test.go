package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanRules(t *testing.T) {
	tests := []struct {
		name string
		line string
		rule string // empty: no finding expected
	}{
		{"dsn with fake key", `{"dsn":"http:\/\/public@127.0.0.1:8099\/1"}`, ""},
		{"dsn with fake key and container host", `{"dsn":"http:\/\/public@host.docker.internal:8099\/1"}`, ""},
		{"dsn with real key", `{"dsn":"https://4f2a9c1b8e@o1.ingest.sentry.io/7"}`, "dsn-key"},
		{"public_key placeholder", `{"trace":{"public_key":"public"}}`, ""},
		{"public_key real", `{"trace":{"public_key":"4f2a9c1b8e"}}`, "dsn-key"},
		{"sentry_key redacted", `{"query":{"x":["sentry_key=REDACTED"]}}`, ""},
		{"sentry_key real", `Sentry sentry_version=7, sentry_key=4f2a9c1b8e`, "dsn-key"},

		{"example.com email", `{"email":"sandbox-user@example.com"}`, ""},
		{"real email", `{"email":"mario.rossi@gmail.com"}`, "email"},
		{"package version is not an email", `{"release":"ronda-sandbox-vue@1.0.0"}`, ""},

		{"empty cookie", `{"headers":{"Cookie":""}}`, ""},
		{"cookie with value", `{"headers":{"Cookie":"laravel_session=abc"}}`, "auth-header"},
		{"redacted authorization in meta", `"Authorization": ["REDACTED"]`, ""},
		{"authorization pair", `"headers":[["Authorization","Basic dXNlcjpwYXNz"]]`, "auth-header"},
		{"filtered set-cookie", `{"set-cookie":"[Filtered]"}`, ""},

		{"loopback ip", `{"url":"http://127.0.0.1:8001/scenarios/queries"}`, ""},
		{"documentation ip", `{"ip_address":"203.0.113.7"}`, ""},
		{"private ip of an emulator", `{"dsn":"http://public@10.0.2.2:8099/1"}`, "ip-address"},
		{"private ip", `{"ip_address":"192.168.1.20"}`, "ip-address"},
		{"public ipv6", `{"ip_address":"2a00:1450:4002:402::200e"}`, "ip-address"},
		{"browser version is not an ip", `{"ua":"Chrome/143.0.0.0 Safari/537.36"}`, ""},
		{"private ip in url", `{"url":"http:\/\/192.168.1.20:8080\/x"}`, "ip-address"},
		{"composer module version is not an ip", `{"modules":{"composer\/package-versions-deprecated":"1.11.99.5"}}`, ""},
		{"php static call is not an ipv6", `{"function":"Illuminate\\Pipeline\\Pipeline::carry"}`, ""},
		{"loopback ipv6", `{"ip":"::1"}`, ""},

		{"jwt", `{"x":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"}`, "token"},
		{"bearer", `{"msg":"sent Bearer abcdefghijklmnop123"}`, "token"},
		{"high entropy secret field", `{"api_token":"x7Kp2Qz9LmW4vB8nR3tY6uJ1"}`, "token"},
		{"low entropy secret field", `{"password_hint":"aaaaaaaaaaaaaaaaaaaa"}`, ""},
		{"filtered password", `{"password":"[Filtered]"}`, ""},

		{"macos user path", `{"abs_path":"\/Users\/jenno\/code\/app\/routes\/web.php"}`, "user-path"},
		{"linux user path", `{"abs_path":"/home/mario/app/routes/web.php"}`, "user-path"},
		{"file url user path", `{"filename":"file:///Users/jenno/app/src/main.js"}`, "user-path"},
		{"container path", `{"abs_path":"\/app\/routes\/web.php"}`, ""},
		{"relative path", `{"filename":"\/routes\/web.php"}`, ""},
		{"url path is not a user path", `{"url":"http:\/\/127.0.0.1:4173\/home\/about"}`, ""},

		{"mdns hostname in server_name", `{"server_name":"Marios-MacBook-Pro.local"}`, "hostname"},
		{"mdns hostname in kernel_version", `{"kernel_version":"Darwin Marios-Air.local 25.1.0"}`, "hostname"},
		{"localhost is not mdns", `{"url":"http://localhost:8001/"}`, ""},
		{"container hostname", `{"server_name":"sandbox"}`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := scanBytes("f", []byte(tt.line), rules)

			if tt.rule == "" {
				if len(findings) > 0 {
					t.Fatalf("unexpected findings %+v", findings)
				}
				return
			}
			if len(findings) == 0 || findings[0].Rule != tt.rule {
				t.Fatalf("got %+v, want rule %s", findings, tt.rule)
			}
		})
	}
}

func TestHostnameRule(t *testing.T) {
	r := []rule{hostnameRule("Jennos-MacBook.local")}

	for _, line := range []string{
		`{"server_name":"jennos-macbook.local"}`,
		`{"kernel_version":"Darwin Jennos-MacBook 25.1.0"}`,
	} {
		if f := scanBytes("f", []byte(line), r); len(f) != 1 || f[0].Severity != blocking {
			t.Errorf("hostname not blocked in %s: %+v", line, f)
		}
	}
	if f := scanBytes("f", []byte(`{"server_name":"sandbox"}`), r); len(f) != 0 {
		t.Errorf("unexpected findings %+v", f)
	}
	if f := scanBytes("f", []byte(`{"url":"http://localhost/"}`), []rule{hostnameRule("localhost")}); len(f) != 0 {
		t.Errorf("localhost as machine name: unexpected findings %+v", f)
	}
}

func TestPromoteCopiesBytesAndNumbersByArrival(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	dir := filepath.Join(from, "sentry.php.laravel", "4.31.0", "queue-job")
	write(t, filepath.Join(dir, "20261207T000002.000Z-000002-transaction.envelope"), "second\n")
	write(t, filepath.Join(dir, "20261207T000001.000Z-000001-transaction.envelope"), "first\r\n")
	write(t, filepath.Join(dir, "20261207T000001.000Z-000001-transaction.meta.json"), "{}")
	write(t, filepath.Join(from, "sentry.php.laravel", "4.31.0", "unsorted", "x.envelope"), "stray")
	stale := filepath.Join(to, "sentry.php.laravel", "4.31.0", "queue-job-3.envelope")
	write(t, stale, "old")

	var out strings.Builder
	if ok, err := promote(&out, from, to, true); !ok || err != nil {
		t.Fatalf("promote failed: %v\n%s", err, out.String())
	}

	dest := filepath.Join(to, "sentry.php.laravel", "4.31.0")
	for name, want := range map[string]string{"queue-job-1.envelope": "first\r\n", "queue-job-1.meta.json": "{}", "queue-job-2.envelope": "second\n"} {
		if got, _ := os.ReadFile(filepath.Join(dest, name)); string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, gone := range []string{stale, filepath.Join(dest, "unsorted.envelope")} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s should not exist", gone)
		}
	}
}

func TestPromoteKeepsLargestEnvelopePerItemSet(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	dir := filepath.Join(from, "sentry.javascript.vue", "11.23.0", "sample-rate")
	const (
		small   = "{}\n{\"type\":\"transaction\"}\n{}\n"
		large   = "{}\n{\"type\":\"transaction\"}\n{\"spans\":[1,2,3]}\n"
		tie     = "{}\n{\"type\":\"transaction\"}\n{\"spans\":[4,5,6]}\n"
		report  = "{}\n{\"type\":\"client_report\"}\n{}\n"
		mixed   = "{}\n{\"type\":\"session\"}\n{}\n{\"type\":\"transaction\"}\n{}\n{\"type\":\"session\"}\n{}\n"
		spanV2  = "{}\n{\"type\":\"span\",\"content_type\":\"application/vnd.sentry.items.span.v2+json\"}\n{}\n"
		spanOld = "{}\n{\"type\":\"span\"}\n{}\n"
	)
	for i, data := range []string{small, large, tie, report, mixed, spanV2, spanOld} {
		write(t, filepath.Join(dir, fmt.Sprintf("20261207T000000.000Z-%06d-x.envelope", i)), data)
	}
	write(t, filepath.Join(dir, "20261207T000000.000Z-000001-x.meta.json"), `{"large":true}`)
	stale := filepath.Join(to, "sentry.javascript.vue", "11.23.0", "sample-rate-1.envelope")
	write(t, stale, "old")

	var out strings.Builder
	if ok, err := promote(&out, from, to, false); !ok || err != nil {
		t.Fatalf("promote failed: %v\n%s", err, out.String())
	}

	dest := filepath.Join(to, "sentry.javascript.vue", "11.23.0")
	want := map[string]string{
		"sample-rate-transaction.envelope":         large,
		"sample-rate-transaction.meta.json":        `{"large":true}`,
		"sample-rate-client_report.envelope":       report,
		"sample-rate-session+transaction.envelope": mixed,
		"sample-rate-span.envelope":                spanOld, // "span;" sorts before "span;application/…"
		"sample-rate-span-2.envelope":              spanV2,
	}
	for name, data := range want {
		if got, _ := os.ReadFile(filepath.Join(dest, name)); string(got) != data {
			t.Errorf("%s = %q, want %q", name, got, data)
		}
	}
	if entries, _ := os.ReadDir(dest); len(entries) != len(want) {
		t.Errorf("got %d files, want %d: %v", len(entries), len(want), entries)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Errorf("%s should have been removed", stale)
	}
}

func TestPromoteRefusesBlockingFindings(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write(t, filepath.Join(from, "sdk", "1.0", "capture", "a.envelope"), `{"email":"mario@gmail.com"}`)

	var out strings.Builder
	if ok, _ := promote(&out, from, to, false); ok {
		t.Fatal("promote succeeded with a blocking finding")
	}
	if entries, _ := os.ReadDir(to); len(entries) != 0 {
		t.Errorf("files were promoted: %v", entries)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A request and the queue job it dispatches are both transactions: promote keeps
// one of each, named after their op, instead of only the larger.
func TestPromoteKeepsOneTransactionPerOp(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	dir := filepath.Join(from, "sentry.php.laravel", "4.31.0", "queue-job")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tx := func(op, pad string) string {
		return "{}\n{\"type\":\"transaction\"}\n{\"contexts\":{\"trace\":{\"op\":\"" + op + "\"}},\"pad\":\"" + pad + "\"}\n"
	}
	for i, body := range []string{tx("http.server", "large"), tx("queue.process", ""), tx("queue.process", "larger one")} {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("2026-%d-transaction.envelope", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := promote(io.Discard, from, to, false); err != nil || !ok {
		t.Fatalf("promote = %v, %v", ok, err)
	}
	got, _ := filepath.Glob(filepath.Join(to, "*", "*", "*.envelope"))
	var names []string
	for _, g := range got {
		names = append(names, filepath.Base(g))
	}
	if strings.Join(names, " ") != "queue-job-transaction-http.server.envelope queue-job-transaction-queue.process.envelope" {
		t.Fatalf("promoted %v", names)
	}
	data, _ := os.ReadFile(filepath.Join(to, "sentry.php.laravel", "4.31.0", "queue-job-transaction-queue.process.envelope"))
	if !strings.Contains(string(data), "larger one") {
		t.Errorf("kept the smaller queue.process envelope: %s", data)
	}
}

// A scheduled run sends two check-ins, in_progress and ok (or error), and a
// retried job one transaction per attempt: promote keeps each of them.
func TestPromoteKeepsOneCheckInPerStatusAndOneJobPerAttempt(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write := func(scenario string, bodies ...string) {
		dir := filepath.Join(from, "sentry.php.laravel", "4.31.0", scenario)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, body := range bodies {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("2026-%d.envelope", i)), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	checkIn := func(status, pad string) string {
		return "{}\n{\"type\":\"check_in\"}\n{\"status\":\"" + status + "\",\"pad\":\"" + pad + "\"}\n"
	}
	attempt := func(retry int, status string) string {
		return fmt.Sprintf("{}\n{\"type\":\"transaction\"}\n{\"contexts\":{\"trace\":{\"op\":\"queue.process\",\"status\":%q,"+
			"\"data\":{\"messaging.message.retry.count\":%d}}}}\n", status, retry)
	}
	write("scheduler", checkIn("in_progress", ""), checkIn("ok", ""), checkIn("in_progress", "larger"))
	write("scheduler-failed", checkIn("in_progress", ""), checkIn("error", ""))
	write("queue-job-released", attempt(0, "ok"), attempt(1, "ok"))
	write("queue-job", attempt(0, "ok"))
	if ok, err := promote(io.Discard, from, to, false); err != nil || !ok {
		t.Fatalf("promote = %v, %v", ok, err)
	}
	got, _ := filepath.Glob(filepath.Join(to, "*", "*", "*.envelope"))
	var names []string
	for _, g := range got {
		names = append(names, strings.TrimSuffix(filepath.Base(g), ".envelope"))
	}
	want := "queue-job-released-transaction-retry0 queue-job-released-transaction-retry1 queue-job-transaction " +
		"scheduler-check_in-in_progress scheduler-check_in-ok scheduler-failed-check_in-error scheduler-failed-check_in-in_progress"
	if strings.Join(names, " ") != want {
		t.Fatalf("promoted %v", names)
	}
	data, _ := os.ReadFile(filepath.Join(to, "sentry.php.laravel", "4.31.0", "scheduler-check_in-in_progress.envelope"))
	if !strings.Contains(string(data), "larger") {
		t.Errorf("kept the smaller in_progress envelope: %s", data)
	}
}

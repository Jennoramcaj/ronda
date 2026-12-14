package event

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFixtureLogs(t *testing.T) {
	for name, fi := range fixtureItems(t, "log") {
		t.Run(name, func(t *testing.T) {
			logs, dropped, err := ParseLogs(fi.payload, Limits{})
			if err != nil || dropped != 0 || len(logs) == 0 {
				t.Fatalf("logs %d, dropped %d, err %v", len(logs), dropped, err)
			}
			for _, l := range logs {
				if l.Timestamp.IsZero() || !logLevels[l.Level] || l.Environment == "" || l.ID[6]>>4 != 7 {
					t.Errorf("bad log: %+v", l)
				}
				for k := range mappedAttributes {
					if _, ok := l.Attributes[k]; ok {
						t.Errorf("%s stayed in the attributes", k)
					}
				}
			}
		})
	}
}

func TestFixtureStructuredLogs(t *testing.T) {
	logs, _, err := ParseLogs(fixtureItem1(t, "log", "log-structured-log.envelope").payload, Limits{})
	if err != nil || len(logs) != 3 {
		t.Fatalf("logs %d, err %v", len(logs), err)
	}
	order, payment, digest := logs[0], logs[1], logs[2]
	if order.Body != "Order 1042 shipped to Torino" || order.Template != "" || order.Level != "info" || order.SpanID == 0 {
		t.Errorf("order log = %+v", order)
	}
	if order.Attributes["password"] != filtered || order.Attributes["city"] != "Torino" ||
		order.Attributes["customer.plan"] != "pro" || order.Attributes["order"] != json.Number("1042") {
		t.Errorf("order attributes = %v", order.Attributes)
	}
	if payment.Level != "error" || payment.Attributes["retryable"] != false {
		t.Errorf("payment log = %+v", payment)
	}
	if digest.Template != "Digest sent to %d authors in %s" || digest.Attributes["sentry.message.parameter.0"] != json.Number("12") ||
		digest.Attributes["digest.ratio"] != json.Number("0.75") {
		t.Errorf("digest log = %+v", digest)
	}

	vue, _, err := ParseLogs(fixtureItem1(t, "log", "logs-log.envelope").payload, Limits{})
	if err != nil || len(vue) != 2 {
		t.Fatalf("vue logs %d, err %v", len(vue), err)
	}
	if vue[0].Template != "Cart %s checked out with %s items" || vue[0].Release != "ronda-sandbox-vue@1.0.0" || vue[0].TraceID == [16]byte{} {
		t.Errorf("vue log = %+v", vue[0])
	}
	if vue[1].Level != "warn" || vue[1].Attributes["password"] != filtered {
		t.Errorf("vue warn log = %+v", vue[1])
	}
}

func TestParseLogs(t *testing.T) {
	const ts = `"timestamp":1796816768.67243`
	tests := []struct {
		name, payload string
		err           bool
		logs, dropped int
		check         func(t *testing.T, logs []Log)
	}{
		{"not a container", `{"timestamp":1}`, true, 0, 0, nil},
		{"no timestamp", `{"items":[{"level":"info","body":"a"},{` + ts + `,"level":"info","body":"b"}]}`, false, 1, 1, nil},
		{"not an object", `{"items":["text",{` + ts + `,"body":"b"}]}`, false, 1, 1, nil},
		{"unknown level", `{"items":[{` + ts + `,"level":"LOUD","body":"b"}]}`, false, 1, 0, func(t *testing.T, logs []Log) {
			if logs[0].Level != "info" {
				t.Errorf("level %q", logs[0].Level)
			}
		}},
		{"level in capitals", `{"items":[{` + ts + `,"level":"WARN","body":"b"}]}`, false, 1, 0, func(t *testing.T, logs []Log) {
			if logs[0].Level != "warn" {
				t.Errorf("level %q", logs[0].Level)
			}
		}},
		{"long body", `{"items":[{` + ts + `,"level":"info","body":"` + strings.Repeat("é", MaxLogBody) + `"}]}`, false, 1, 0, func(t *testing.T, logs []Log) {
			if len(logs[0].Body) > MaxLogBody+len("…") || !utf8.ValidString(logs[0].Body) {
				t.Errorf("body of %d bytes", len(logs[0].Body))
			}
		}},
		{"attributes", `{"items":[{` + ts + `,"level":"info","body":"b","span_id":"b742618269424ef0","attributes":{` +
			`"api_key":{"type":"string","value":"k"},"n":{"type":"integer","value":7},"raw":"plain","list":{"type":"array","value":[1]},` +
			`"nested":{"type":"string","value":{"a":1}},"big":{"type":"integer","value":1` + strings.Repeat("0", 40) + `},` +
			`"long":{"type":"string","value":"` + strings.Repeat("x", 5000) + `"},"` + strings.Repeat("k", 300) + `":{"type":"string","value":"v"}}}]}`,
			false, 1, 0, func(t *testing.T, logs []Log) {
				a := logs[0].Attributes
				if a["api_key"] != filtered || a["n"] != json.Number("7") || a["raw"] != "plain" || logs[0].SpanID == 0 {
					t.Errorf("attributes = %v", a)
				}
				for _, k := range []string{"list", "nested", "big", strings.Repeat("k", 300)} {
					if _, ok := a[k]; ok {
						t.Errorf("%.20s kept", k)
					}
				}
				if s, _ := a["long"].(string); len(s) > maxAttributeText+len("…") {
					t.Errorf("long value of %d bytes", len(s))
				}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs, dropped, err := ParseLogs([]byte(tt.payload), Limits{})
			if tt.err {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil || len(logs) != tt.logs || dropped != tt.dropped {
				t.Fatalf("logs %d, dropped %d, err %v; want %d, %d", len(logs), dropped, err, tt.logs, tt.dropped)
			}
			if tt.check != nil {
				tt.check(t, logs)
			}
		})
	}
}

func TestLogLimits(t *testing.T) {
	var items, attrs []string
	for i := range MaxLogAttributes + 20 {
		attrs = append(attrs, fmt.Sprintf(`"a%03d":{"type":"integer","value":%d}`, i, i))
	}
	for range MaxLogsPerItem + 5 {
		items = append(items, `{"timestamp":1796816768,"level":"info","body":"b","attributes":{`+strings.Join(attrs, ",")+`}}`)
	}
	logs, dropped, err := ParseLogs([]byte(`{"items":[`+strings.Join(items, ",")+`]}`), Limits{})
	if err != nil || len(logs) != MaxLogsPerItem || dropped != 5 {
		t.Fatalf("logs %d, dropped %d, err %v", len(logs), dropped, err)
	}
	if len(logs[0].Attributes) != MaxLogAttributes || logs[0].Attributes["a000"] == nil || logs[0].Attributes["a119"] != nil {
		t.Errorf("kept %d attributes", len(logs[0].Attributes))
	}
}

// The same log gives the same id, so a resent envelope is a duplicate; any
// difference in content or time gives another.
func TestLogIDs(t *testing.T) {
	parse := func(item string) [16]byte {
		logs, _, err := ParseLogs([]byte(`{"items":[`+item+`]}`), Limits{})
		if err != nil || len(logs) != 1 {
			t.Fatalf("%s: %v", item, err)
		}
		return logs[0].ID
	}
	base := parse(`{"timestamp":1796816768.672431,"level":"info","body":"b","attributes":{"x":{"type":"integer","value":1}}}`)
	if again := parse(`{"timestamp":1796816768.672431,"level":"info","body":"b","attributes":{"x":{"type":"integer","value":1}}}`); again != base {
		t.Error("same log, different ids")
	}
	for _, other := range []string{
		`{"timestamp":1796816768.672432,"level":"info","body":"b","attributes":{"x":{"type":"integer","value":1}}}`,
		`{"timestamp":1796816768.672431,"level":"warn","body":"b","attributes":{"x":{"type":"integer","value":1}}}`,
		`{"timestamp":1796816768.672431,"level":"info","body":"c","attributes":{"x":{"type":"integer","value":1}}}`,
		`{"timestamp":1796816768.672431,"level":"info","body":"b","attributes":{"x":{"type":"integer","value":2}}}`,
	} {
		if parse(other) == base {
			t.Errorf("%s has the same id", other)
		}
	}
	// uuidv7: the time is the log's millisecond.
	if ms := int64(base[0])<<40 | int64(base[1])<<32 | int64(base[2])<<24 | int64(base[3])<<16 | int64(base[4])<<8 | int64(base[5]); ms != 1796816768672 {
		t.Errorf("time bits %d", ms)
	}
	if base[6]>>4 != 7 || base[8]>>6 != 2 {
		t.Errorf("version or variant wrong: %x", base)
	}
}

func FuzzParseLogs(f *testing.F) {
	for _, fi := range fixtureItems(f, "log") {
		f.Add(fi.payload)
	}
	f.Add([]byte(`{"items":[{"timestamp":"2026-12-09T10:00:00Z","level":"error","body":"\u0000x","attributes":{"password":"p","\u0000":{"value":true}}}]}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		logs, dropped, err := ParseLogs(payload, Limits{})
		if err != nil {
			return
		}
		if dropped < 0 || len(logs) > MaxLogsPerItem {
			t.Fatalf("logs %d, dropped %d", len(logs), dropped)
		}
		for _, l := range logs {
			if l.Timestamp.IsZero() || !logLevels[l.Level] || len(l.Body) > MaxLogBody+len("…") || !utf8.ValidString(l.Body) ||
				len(l.Attributes) > MaxLogAttributes || strings.ContainsRune(l.Body+l.Template+l.Environment+l.Release, 0) {
				t.Fatalf("bad log: %+v", l)
			}
			b, err := json.Marshal(l.Attributes)
			if err != nil || strings.Contains(string(b), `\u0000`) {
				t.Fatalf("attributes %s: %v", b, err)
			}
			for k, v := range l.Attributes {
				if k == "" || len(k) > maxAttributeKey || mappedAttributes[k] {
					t.Fatalf("bad key %q", k)
				}
				if sensitiveKey.MatchString(k) && v != filtered {
					t.Fatalf("%s not filtered", k)
				}
			}
		}
	})
}

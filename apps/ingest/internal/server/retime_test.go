package server

import (
	"math"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// stamp matches a timestamp of an envelope: the header's sent_at, and the
// timestamp, start_timestamp and end_timestamp of events, transactions,
// spans, breadcrumbs and logs, as seconds or RFC 3339 text.
var stamp = regexp.MustCompile(`"(sent_at|timestamp|start_timestamp|end_timestamp)":("[^"]*"|-?[0-9]+(?:\.[0-9]+)?)`)

// retime moves every timestamp of an envelope by the same amount, so that
// the most recent is at and the distances between them stay as recorded:
// fixtures recorded on a given day behave as if sent at any time.
func retime(t testing.TB, body []byte, at time.Time) []byte {
	t.Helper()
	parse := func(v []byte) (time.Time, bool, bool) { // time, text, ok
		if v[0] == '"' {
			ts, err := time.Parse(time.RFC3339Nano, string(v[1:len(v)-1]))
			return ts, true, err == nil
		}
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return time.Time{}, false, false
		}
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(math.Round(frac*1e6))*1e3), false, true
	}
	var newest time.Time
	for _, m := range stamp.FindAllSubmatch(body, -1) {
		if ts, _, ok := parse(m[2]); ok && ts.After(newest) {
			newest = ts
		}
	}
	if newest.IsZero() {
		t.Fatal("no timestamp in the envelope")
	}
	shift := at.Sub(newest)
	return stamp.ReplaceAllFunc(body, func(m []byte) []byte {
		sub := stamp.FindSubmatch(m)
		ts, text, ok := parse(sub[2])
		if !ok {
			return m
		}
		ts = ts.Add(shift)
		if text {
			return []byte(`"` + string(sub[1]) + `":"` + ts.UTC().Format(time.RFC3339Nano) + `"`)
		}
		return []byte(`"` + string(sub[1]) + `":` + strconv.FormatFloat(float64(ts.UnixMicro())/1e6, 'f', 6, 64))
	})
}

func TestRetime(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	body := []byte(`{"sent_at":"2026-12-07T16:38:45Z"}
{"type":"transaction"}
{"start_timestamp":1796661523.5,"timestamp":1796661524.25,"spans":[{"start_timestamp":1796661523.75,"timestamp":"2026-12-07T16:38:44Z"}],"note":"timestamp"}
`)
	want := `{"sent_at":"2030-01-02T03:04:05Z"}
{"type":"transaction"}
{"start_timestamp":1893553443.500000,"timestamp":1893553444.250000,"spans":[{"start_timestamp":1893553443.750000,"timestamp":"2030-01-02T03:04:04Z"}],"note":"timestamp"}
`
	if got := string(retime(t, body, at)); got != want {
		t.Errorf("retime:\n%s\nwant\n%s", got, want)
	}
}

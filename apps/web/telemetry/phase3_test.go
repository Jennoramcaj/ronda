package telemetry

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuildJobs(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	row := func(id string, retry int, status string) attemptRow {
		return attemptRow{MessageID: id, TS: at.Add(time.Duration(retry) * time.Minute), RetryCount: retry, Status: status, TraceID: id + "t"}
	}
	jobs := buildJobs([]attemptRow{
		row("failed", 0, "internal_error"), row("failed", 1, "internal_error"),
		row("released", 0, "ok"), row("released", 1, "ok"),
		row("gap", 0, "ok"), row("gap", 2, "ok"),
		row("single", 0, ""),
		row("late", 2, "ok"),
	})
	got := map[string]string{}
	for _, j := range jobs {
		var outcomes []string
		for _, a := range j.Attempts {
			outcomes = append(outcomes, a.Outcome)
		}
		got[j.MessageID] = j.Outcome + ": " + strings.Join(outcomes, " ")
	}
	for id, want := range map[string]string{
		"failed":   "failed: failed failed",
		"released": "ok: released ok",
		"gap":      "ok: released not_reported ok",
		"single":   "ok: ok",
		"late":     "ok: ok", // attempts 0 and 1 are in no row: counted apart, not "not reported"
	} {
		if got[id] != want {
			t.Errorf("%s: %q, want %q", id, got[id], want)
		}
	}
	if jobs[4].EarlierNotFound != 2 || jobs[0].EarlierNotFound != 0 {
		t.Errorf("earlier not found: %d and %d, want 2 and 0", jobs[4].EarlierNotFound, jobs[0].EarlierNotFound)
	}
	if len(jobs) != 5 || !jobs[2].Started.Equal(at) {
		t.Errorf("jobs: %d, started %v", len(jobs), jobs[2].Started)
	}
}

func TestBuildRuns(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ms := 1500.0
	runs := BuildRuns([]CheckIn{ // newest first, as MonitorCheckIns reads them
		{TS: now.Add(-time.Minute), CheckInID: "running", Status: "in_progress"},
		{TS: now.Add(-9 * time.Minute), CheckInID: "sdk", Status: "error", DurationMS: &ms},
		{TS: now.Add(-10 * time.Minute), CheckInID: "sdk", Status: "in_progress"},
		{TS: now.Add(-19*time.Minute - 30*time.Second), CheckInID: "pair", Status: "ok", TraceID: "abc"},
		{TS: now.Add(-20 * time.Minute), CheckInID: "pair", Status: "in_progress"},
		{TS: now.Add(-2 * time.Hour), CheckInID: "lost", Status: "in_progress"},
		{TS: now.Add(-3 * time.Hour), CheckInID: "alone", Status: "ok"},
	}, now, 30*time.Minute)
	var got []string
	for _, r := range runs {
		d := "-"
		if r.DurationMS != nil {
			d = time.Duration(*r.DurationMS * float64(time.Millisecond)).String()
		}
		got = append(got, r.CheckInID+" "+r.Status+" "+d)
	}
	want := "running running -|sdk error 1.5s|pair ok 30s|lost timeout -|alone ok -"
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("runs:\n %s\nwant\n %s", s, want)
	}
	if runs[2].TraceID != "abc" || !runs[2].Start.Equal(now.Add(-20*time.Minute)) {
		t.Errorf("pair: %+v", runs[2])
	}
}

func TestAttributeValues(t *testing.T) {
	for _, tt := range []struct{ key, value, want string }{
		{"user.id", "42", `{"user.id":"42"} {"user.id":42}`},
		{"cache.hit", "true", `{"cache.hit":"true"} {"cache.hit":true}`},
		{"name", `a "quoted" \ value`, `{"name":"a \"quoted\" \\ value"}`},
		{`k"ey`, "x", `{"k\"ey":"x"}`},
	} {
		var got []string
		for _, v := range attributeValues(tt.key, tt.value) {
			got = append(got, v.(string))
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("%s=%s: %s, want %s", tt.key, tt.value, s, tt.want)
		}
	}
}

func TestLogFilterNormalize(t *testing.T) {
	f := LogFilter{Period: "30d", Level: "error,bogus,warn,error", Trace: "551A2D27-7976-4932-9261-2BE7AAAEF7A2",
		BeforeTS: "2026-12-14T10:00:00Z", BeforeID: "not-a-uuid", Value: "x"}.Normalize()
	if f.Period != "1h" || f.Level != "error,warn" || f.Trace != "551a2d277976493292612be7aaaef7a2" || f.BeforeTS != "" || f.Value != "" {
		t.Errorf("normalized: %+v", f)
	}
}

// Concurrent searches never run past the caps: 4 in all, 2 per user.
func TestSearchSlots(t *testing.T) {
	s := NewSearchSlots(4, 2)
	var mu sync.Mutex
	running, byUser, peak, refused := 0, map[int64]int{}, 0, 0
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(user int64) {
			defer wg.Done()
			release, ok := s.Acquire(user)
			mu.Lock()
			if !ok {
				refused++
				mu.Unlock()
				return
			}
			running++
			byUser[user]++
			peak = max(peak, running)
			if byUser[user] > 2 {
				t.Errorf("user %d runs %d searches", user, byUser[user])
			}
			mu.Unlock()
			time.Sleep(time.Millisecond)
			mu.Lock()
			running--
			byUser[user]--
			mu.Unlock()
			release()
			release() // twice: the slot comes back once
		}(int64(i % 3))
	}
	wg.Wait()
	if peak > 4 || refused == 0 {
		t.Errorf("peak %d (cap 4), refused %d", peak, refused)
	}
	for range 4 {
		if _, ok := s.Acquire(int64(10 + len(byUser))); !ok {
			t.Fatal("slots not given back")
		}
		byUser[int64(10+len(byUser))] = 0
	}
}

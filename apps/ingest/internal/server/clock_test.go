package server

import (
	"fmt"
	"testing"
	"time"
)

func TestClockDrift(t *testing.T) {
	received := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name   string
		sentAt time.Time
		want   time.Duration
	}{
		{"no sent_at", time.Time{}, 0},
		{"within a minute", received.Add(-50 * time.Second), 0},
		{"five minutes behind", received.Add(-5 * time.Minute), 0},
		{"fifty-four minutes ahead", received.Add(54 * time.Minute), 0},
		{"two hours behind", received.Add(-2 * time.Hour), 2 * time.Hour},
		{"two days behind", received.Add(-48*time.Hour - 400*time.Millisecond), 48 * time.Hour},
		{"two hours ahead", received.Add(2 * time.Hour), -2 * time.Hour},
		{"thirty days behind", received.Add(-30 * 24 * time.Hour), 30 * 24 * time.Hour},
		{"beyond thirty days", received.Add(-31 * 24 * time.Hour), 0},
		{"years ahead", received.AddDate(5, 0, 0), 0},
	} {
		if got := clockDrift(tt.sentAt, received); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

// A host whose clock is off: sent_at tells by how much, and every timestamp
// of its envelopes moves by that before the rules on old and future rows.
func TestIntegrationClockDriftCorrection(t *testing.T) {
	const laravel = "../../../../fixtures/envelopes/sentry.php.laravel/4.31.0/"

	t.Run("a host two days behind keeps its job, logs and check-in", func(t *testing.T) {
		h, admin, _, _ := integrationHarness(t)
		behind := time.Now().Add(-48 * time.Hour)
		for _, f := range []string{"queue-job-failed-transaction-queue.process-retry0", "unhandled-exception-log", "scheduler-check_in-ok"} {
			send(t, h, 1, keyA, retime(t, readFile(t, laravel+f+".envelope"), behind))
		}
		got := query[string](t, admin, `select concat_ws(' ',
			(select count(*) from transactions where op = 'queue.process' and ts > now() - interval '2 minutes'),
			(select count(*) > 0 and bool_and(ts > now() - interval '2 minutes') from logs),
			(select count(*) from check_ins where ts > now() - interval '2 minutes'),
			(select count(*) from client_outcomes where reason = 'too_old'))`)
		if got != "1 t 1 0" {
			t.Errorf("job, logs, check-in at the corrected time, too_old outcomes: %s, want 1 t 1 0", got)
		}
	})

	// A log half an hour before sent_at, in envelopes whose sent_at says
	// otherwise: the stored time follows the correction.
	log := func(sentAt string, at time.Time) []byte {
		header := "{}"
		if sentAt != "" {
			header = fmt.Sprintf(`{"sent_at":%q}`, sentAt)
		}
		return []byte(header + "\n" + `{"type":"log","item_count":1,"content_type":"application/vnd.sentry.items.log+json"}` + "\n" +
			fmt.Sprintf(`{"items":[{"timestamp":%d,"level":"info","body":"clock","attributes":{}}]}`, at.Unix()) + "\n")
	}
	now := time.Now().Truncate(time.Second)
	for _, tt := range []struct {
		name   string
		sentAt string
		logAt  time.Time
		want   string // the log's distance from now, or "dropped"
	}{
		{"two hours ahead: corrected", now.Add(2 * time.Hour).Format(time.RFC3339), now.Add(90 * time.Minute), "-30m0s"},
		{"five minutes ahead: within the threshold, as sent", now.Add(5 * time.Minute).Format(time.RFC3339), now.Add(-25 * time.Minute), "-25m0s"},
		{"no sent_at: as sent", "", now.Add(-25 * time.Minute), "-25m0s"},
		{"no sent_at, two days old: dropped", "", now.Add(-48 * time.Hour), "dropped"},
		{"sent_at sixty days back: ignored", now.Add(-60 * 24 * time.Hour).Format(time.RFC3339), now.Add(-60 * 24 * time.Hour), "dropped"},
		{"sent_at not a time: ignored", "yesterday", now.Add(-25 * time.Minute), "-25m0s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, admin, _, _ := integrationHarness(t)
			h.srv.now = func() time.Time { return now }
			send(t, h, 1, keyA, log(tt.sentAt, tt.logAt))
			got := query[string](t, admin, `select coalesce(
				(select (round(extract(epoch from ts - '`+now.Format(time.RFC3339)+`'::timestamptz)) || ' s') from logs),
				(select 'dropped' from client_outcomes where reason = 'too_old'), 'none')`)
			want := tt.want
			if d, err := time.ParseDuration(tt.want); err == nil {
				want = fmt.Sprintf("%d s", int(d.Seconds()))
			}
			if got != want {
				t.Errorf("log: %s, want %s", got, want)
			}
		})
	}
}

// A mobile crash kept offline for two hours, sent when the network is back:
// the SDK writes sent_at at send time, so there is no drift to correct, and
// the event keeps its own time, two hours back. With the 4A threshold, a
// minute, an SDK that left sent_at at the crash would have had it moved to
// the arrival.
func TestIntegrationAMobileCrashKeptOffline(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	crashed := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	body := sentAt(retime(t, readFile(t, "../../../../fixtures/envelopes/sentry.php.laravel/4.31.0/unhandled-exception-event.envelope"), crashed), time.Now())
	send(t, h, 1, keyA, body)
	if got := query[int64](t, admin, `select round(extract(epoch from now() - ts) / 60) from events`); got != 120 {
		t.Errorf("the crash is stored %d minutes back, want 120", got)
	}
	// The same envelope with sent_at left at the crash, 2 hours off: corrected to the arrival.
	h2, admin2, _, _ := integrationHarness(t)
	send(t, h2, 1, keyA, retime(t, readFile(t, "../../../../fixtures/envelopes/sentry.php.laravel/4.31.0/unhandled-exception-event.envelope"), crashed))
	if got := query[int64](t, admin2, `select round(extract(epoch from now() - ts) / 60) from events`); got != 0 {
		t.Errorf("with sent_at at the crash: %d minutes back, want 0 (corrected)", got)
	}
}

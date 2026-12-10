package event

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFixtureCheckIns(t *testing.T) {
	want := map[string]struct {
		slug, status string
		cfg          MonitorConfig
	}{
		"scheduler-check_in-in_progress":        {"sandbox-heartbeat", "in_progress", MonitorConfig{"crontab", "* * * * *", "", "UTC", 1, 30}},
		"scheduler-check_in-ok":                 {"sandbox-heartbeat", "ok", MonitorConfig{"crontab", "* * * * *", "", "UTC", 1, 30}},
		"scheduler-failed-check_in-in_progress": {"sandbox-failing", "in_progress", MonitorConfig{"crontab", "* * * * *", "", "Europe/Rome", 2, 10}},
		"scheduler-failed-check_in-error":       {"sandbox-failing", "error", MonitorConfig{"crontab", "* * * * *", "", "Europe/Rome", 2, 10}},
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			c, err := ParseCheckIn(fixtureItem1(t, "check_in", name+".envelope").payload, Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if c.MonitorSlug != w.slug || c.Status != w.status || c.Environment != "sandbox" || c.CheckInID == [16]byte{} || c.TraceID == [16]byte{} {
				t.Errorf("check-in = %+v", c)
			}
			if c.DurationMS != nil {
				t.Errorf("sentry-laravel sends no duration, got %v", *c.DurationMS)
			}
			if c.Config == nil || *c.Config != w.cfg {
				t.Errorf("config = %+v, want %+v", c.Config, w.cfg)
			}
		})
	}
}

func TestParseCheckIn(t *testing.T) {
	const id = `"check_in_id":"197e05d7e26b41418e251abee80661b7"`
	tests := []struct {
		name, payload string
		err           bool
		slug          string
		durationMS    float64 // -1: none
		cfg           *MonitorConfig
	}{
		{"minimal", `{` + id + `,"monitor_slug":"nightly","status":"ok"}`, false, "nightly", -1, nil},
		{"duration in seconds", `{` + id + `,"monitor_slug":"nightly","status":"ok","duration":1.25}`, false, "nightly", 1250, nil},
		{"negative duration", `{` + id + `,"monitor_slug":"n","status":"ok","duration":-3}`, false, "n", -1, nil},
		{"unknown status", `{` + id + `,"monitor_slug":"n","status":"missed"}`, true, "", 0, nil},
		{"no id", `{"monitor_slug":"n","status":"ok"}`, true, "", 0, nil},
		{"no slug", `{` + id + `,"monitor_slug":"  ","status":"ok"}`, true, "", 0, nil},
		{"control characters in the slug", `{` + id + `,"monitor_slug":"a\u0000b\nc","status":"ok"}`, false, "abc", -1, nil},
		{"long slug", `{` + id + `,"monitor_slug":"` + strings.Repeat("s", 300) + `","status":"ok"}`, false, strings.Repeat("s", MaxSlug), -1, nil},
		{"interval", `{` + id + `,"monitor_slug":"n","status":"in_progress","monitor_config":{"schedule":{"type":"interval","value":"15","unit":"minute"},"checkin_margin":5,"max_runtime":60,"timezone":"America/New_York"}}`,
			false, "n", -1, &MonitorConfig{"interval", "15", "minute", "America/New_York", 5, 60}},
		{"descriptor", `{` + id + `,"monitor_slug":"n","status":"in_progress","monitor_config":{"schedule":{"type":"crontab","value":"@daily"}}}`,
			false, "n", -1, &MonitorConfig{"crontab", "@daily", "", "UTC", 1, 30}},
		{"spaces in the crontab", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":" 0  3 * * MON-FRI "}}}`,
			false, "n", -1, &MonitorConfig{"crontab", "0 3 * * MON-FRI", "", "UTC", 1, 30}},
		// An invalid config drops the config, not the check-in.
		{"unknown timezone", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"* * * * *"},"timezone":"Mars/Olympus"}}`, false, "n", -1, nil},
		{"Local timezone", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"* * * * *"},"timezone":"Local"}}`, false, "n", -1, nil},
		{"six fields", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"0 * * * * *"}}}`, false, "n", -1, nil},
		{"shell in the crontab", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"* * * * $(id)"}}}`, false, "n", -1, nil},
		{"unknown descriptor", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"@reboot"}}}`, false, "n", -1, nil},
		{"zero interval", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"interval","value":0,"unit":"hour"}}}`, false, "n", -1, nil},
		{"unknown unit", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"interval","value":2,"unit":"fortnight"}}}`, false, "n", -1, nil},
		{"margin too large", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"* * * * *"},"checkin_margin":100000}}`, false, "n", -1, nil},
		{"runtime not a number", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"schedule":{"type":"crontab","value":"* * * * *"},"max_runtime":"soon"}}`, false, "n", -1, nil},
		{"no schedule", `{` + id + `,"monitor_slug":"n","status":"ok","monitor_config":{"timezone":"UTC"}}`, false, "n", -1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := ParseCheckIn([]byte(tt.payload), Limits{})
			if tt.err {
				if err == nil {
					t.Fatalf("expected an error, got %+v", c)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.MonitorSlug != tt.slug {
				t.Errorf("slug = %q, want %q", c.MonitorSlug, tt.slug)
			}
			switch {
			case tt.durationMS < 0 && c.DurationMS != nil:
				t.Errorf("duration = %v, want none", *c.DurationMS)
			case tt.durationMS >= 0 && (c.DurationMS == nil || *c.DurationMS != tt.durationMS):
				t.Errorf("duration = %v, want %v", c.DurationMS, tt.durationMS)
			}
			if (c.Config == nil) != (tt.cfg == nil) || c.Config != nil && *c.Config != *tt.cfg {
				t.Errorf("config = %+v, want %+v", c.Config, tt.cfg)
			}
		})
	}
}

func FuzzParseCheckIn(f *testing.F) {
	for _, fi := range fixtureItems(f, "check_in") {
		f.Add(fi.payload)
	}
	f.Add([]byte(`{"check_in_id":"197e05d7e26b41418e251abee80661b7","monitor_slug":"n","status":"ok","duration":1e308,"monitor_config":{"schedule":{"type":"interval","value":"1e3","unit":"day"},"timezone":"../../etc/passwd"}}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		c, err := ParseCheckIn(payload, Limits{})
		if err != nil {
			return
		}
		if c.MonitorSlug == "" || len(c.MonitorSlug) > MaxSlug || !utf8.ValidString(c.MonitorSlug) || !checkInStatuses[c.Status] {
			t.Fatalf("bad check-in: %+v", c)
		}
		if strings.ContainsRune(c.MonitorSlug+c.Environment+c.Release, 0) {
			t.Fatal("NUL survived")
		}
		if c.DurationMS != nil && (*c.DurationMS < 0 || *c.DurationMS >= 1e10) {
			t.Fatalf("duration %v", *c.DurationMS)
		}
		if cfg := c.Config; cfg != nil {
			if cfg.CheckinMargin < 1 || cfg.CheckinMargin > maxCheckinMargin || cfg.MaxRuntime < 1 || cfg.MaxRuntime > maxRuntime ||
				len(cfg.ScheduleValue) > maxCrontab || cfg.ScheduleType != "crontab" && cfg.ScheduleType != "interval" {
				t.Fatalf("bad config: %+v", cfg)
			}
		}
	})
}

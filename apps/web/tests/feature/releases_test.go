package feature_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/models"
	"app/telemetry"
	"app/tests"
	"ronda/telemetry/event"
)

// storeSession writes a session update as ingest does: its counts from
// ronda/telemetry/event, the did hashed with the project.
func storeSession(t *testing.T, client *laraveltest.Client, projectID int64, release, sid, did, fields string, at time.Time) {
	t.Helper()
	payload := fmt.Sprintf(`{"sid":%q,"did":%q,"started":%q,"timestamp":%q,"attrs":{"release":%q,"environment":"production"},%s}`,
		sid, did, at.Format(time.RFC3339), at.Format(time.RFC3339), release, fields)
	s, err := event.ParseSession([]byte(payload), event.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(payload))
	h := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", projectID, did)))
	var sidValue any
	if s.SID != [16]byte{} {
		sidValue = hex.EncodeToString(s.SID[:])
	}
	if _, err := db.Exec(client.Context(), `
		insert into session_updates (ts, project_id, key, environment, release, sid, did_hash, started, exited, crashed, abnormal, unhandled, errored)
		values (?, ?, ?::uuid, ?, ?, ?::uuid, ?, ?, ?, ?, ?, ?, ?)`,
		at, projectID, hex.EncodeToString(key[:16]), s.Environment, s.Release, sidValue, hex.EncodeToString(h[:]),
		s.Started, s.Exited, s.Crashed, s.Abnormal, s.Unhandled, s.Errored); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseHealth(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "App")
	other := project(t, client, &org, "Other")
	now := client.Now()
	sid := func(n int) string { return fmt.Sprintf("%032x", n) }

	// 2.0.0: four sessions of two users; one crashes, one has a handled error.
	storeSession(t, client, p.ID, "app@2.0.0", sid(1), "u1", `"init":true,"status":"ok"`, now.Add(-3*time.Hour))
	storeSession(t, client, p.ID, "app@2.0.0", sid(1), "u1", `"status":"exited"`, now.Add(-3*time.Hour+time.Minute))
	storeSession(t, client, p.ID, "app@2.0.0", sid(2), "u1", `"init":true,"status":"ok"`, now.Add(-2*time.Hour))
	storeSession(t, client, p.ID, "app@2.0.0", sid(2), "u1", `"status":"ok","errors":1`, now.Add(-2*time.Hour+time.Minute))
	storeSession(t, client, p.ID, "app@2.0.0", sid(2), "u1", `"status":"crashed","errors":2`, now.Add(-2*time.Hour+2*time.Minute))
	storeSession(t, client, p.ID, "app@2.0.0", sid(3), "u2", `"init":true,"status":"ok"`, now.Add(-time.Hour))
	storeSession(t, client, p.ID, "app@2.0.0", sid(3), "u2", `"status":"ok","errors":1`, now.Add(-time.Hour+time.Minute))
	storeSession(t, client, p.ID, "app@2.0.0", sid(4), "u2", `"init":true,"status":"ok"`, now.Add(-30*time.Minute))
	// 1.9.0: one healthy session.
	storeSession(t, client, p.ID, "app@1.9.0", sid(5), "u3", `"init":true,"status":"exited"`, now.Add(-5*time.Hour))
	// Another project's sessions of a release of the same name.
	storeSession(t, client, other.ID, "app@2.0.0", sid(6), "u9", `"init":true,"status":"crashed","errors":1`, now.Add(-time.Hour))
	// An issue born in 1.9.0.
	e := storeEvent(t, client, p.ID, "php/unhandled", now.Add(-4*time.Hour), "production")
	if _, err := db.Exec(client.Context(), `update issues set first_release = 'app@1.9.0', last_release = 'app@2.0.0', regressed_at = ? where id = ?`, now, e.IssueID); err != nil {
		t.Fatal(err)
	}

	page := client.ActingAs(&user).Get("/orgs/acme/projects/app/releases").AssertOK()
	rows := page.Prop[[]telemetry.ReleaseRow]("releases")
	byName := map[string]telemetry.ReleaseRow{}
	for _, r := range rows {
		byName[r.Release] = r
	}
	v2, v1 := byName["app@2.0.0"], byName["app@1.9.0"]
	if v2.Started != 4 || v2.Crashed != 1 || v2.Errored != 1 || v2.Users != 2 || v2.CrashedUsers != 1 || v2.Exited != 1 {
		t.Errorf("2.0.0: %+v", v2.SessionStats)
	}
	if v2.CrashFreeSessions == nil || *v2.CrashFreeSessions != 0.75 || v2.CrashFreeUsers == nil || *v2.CrashFreeUsers != 0.5 {
		t.Errorf("2.0.0 crash-free: %v sessions, %v users; want 0.75 and 0.5", v2.CrashFreeSessions, v2.CrashFreeUsers)
	}
	if v2.Adoption == nil || *v2.Adoption != 0.8 || v1.Adoption == nil || *v1.Adoption != 0.2 || v1.NewIssues != 1 {
		t.Errorf("adoption %v and %v, want 0.8 and 0.2; new issues of 1.9.0: %d", v2.Adoption, v1.Adoption, v1.NewIssues)
	}
	if len(rows) != 2 || v2.FirstSeen == nil || v1.LastSeen == nil {
		t.Errorf("releases: %+v", rows)
	}

	show := client.ActingAs(&user).Get("/orgs/acme/projects/app/releases/release?name=app@2.0.0").AssertOK()
	if got := show.Prop[telemetry.SessionStats]("stats"); got.Started != 4 || got.Crashed != 1 {
		t.Errorf("release page: %+v", got)
	}
	var started int64
	for _, p := range show.Prop[[]telemetry.SessionPoint]("series") {
		started += p.Started
	}
	if started != 4 {
		t.Errorf("chart: %d started, want 4", started)
	}
	if got := show.Prop[[]telemetry.ReleaseIssue]("regressed"); len(got) != 1 || got[0].IssueID != e.IssueID {
		t.Errorf("regressed in 2.0.0: %+v", got)
	}
	if got := client.ActingAs(&user).Get("/orgs/acme/projects/app/releases/release?name=app@1.9.0").AssertOK().Prop[[]telemetry.ReleaseIssue]("born"); len(got) != 1 {
		t.Errorf("born in 1.9.0: %+v", got)
	}
}

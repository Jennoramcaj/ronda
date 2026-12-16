package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/actions"
	"app/models"
	"app/tests"
)

// manyIssues adds n unresolved issues to a project, as ingest would.
func manyIssues(t *testing.T, client *laraveltest.Client, projectID int64, n int) []int64 {
	t.Helper()
	ids, err := db.Select[int64](client.Context(), `
		insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
			first_seen, last_seen, times_seen, created_at, updated_at)
		select ?, md5(random()::text || g::text), '[]', 'Issue ' || g, 'app/Http/Controller.php', 'error', 'php',
			?, ?, 1, ?, ?
		from generate_series(1, ?) g
		returning id`, projectID, client.Now(), client.Now(), client.Now(), client.Now(), n)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

type activityRow struct {
	IssueID int64                        `db:"issue_id"`
	Kind    string                       `db:"kind"`
	ActorID *int64                       `db:"actor_id"`
	Data    db.JSON[models.ActivityData] `db:"data"`
}

func outbox(t *testing.T, client *laraveltest.Client) []activityRow {
	t.Helper()
	rows, err := db.Select[activityRow](client.Context(), `select issue_id, kind, actor_id, coalesce(data, '{}') as data from issue_activity order by id`)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestUserActionsPutTheirActivityInTheOutbox(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	ids := manyIssues(t, client, p.ID, 2)
	foreign := manyIssues(t, client, other.ID, 1)[0]
	a, b := ids[0], ids[1]
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop")
	status := func(s string, ids ...int64) {
		as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": ids, "status": s})
	}
	assign := func(to any, ids ...int64) {
		as.PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": ids, "assignee_id": to})
	}

	status("resolved", a, b)
	status("resolved", a)          // no change: nothing
	status("resolved", a, foreign) // refused: nothing
	assign(owner.ID, a, foreign)   // refused: nothing
	status("ignored", a)
	status("unresolved", a)
	assign(owner.ID, a)
	assign(owner.ID, a) // no change: nothing
	assign(nil, a)

	// An action whose transaction fails leaves no activity.
	err := db.Transaction(client.Context(), func(ctx context.Context) error {
		if err := actions.SetIssueStatus(ctx, &p, []int64{b}, models.Ignored, actions.Actor{UserID: user.ID}); err != nil {
			return err
		}
		return errors.New("rolled back")
	})
	if err == nil {
		t.Fatal("the transaction didn't fail")
	}

	got := outbox(t, client)
	want := []struct {
		issue          int64
		kind, previous string
		before, after  *int64
	}{
		{a, "resolved", "unresolved", nil, nil},
		{b, "resolved", "unresolved", nil, nil},
		{a, "ignored", "resolved", nil, nil},
		{a, "reopened", "ignored", nil, nil},
		{a, "assigned", "", nil, &owner.ID},
		{a, "assigned", "", &owner.ID, nil},
	}
	if len(got) != len(want) {
		t.Fatalf("outbox = %+v, want %d lines", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.IssueID != w.issue || g.Kind != w.kind || g.ActorID == nil || *g.ActorID != user.ID ||
			g.Data.V.PreviousStatus != w.previous || !same(g.Data.V.PreviousAssigneeID, w.before) || !same(g.Data.V.AssigneeID, w.after) {
			t.Errorf("line %d = %+v %+v, want %+v", i, g, g.Data.V, w)
		}
	}
}

func same(a, b *int64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func TestABulkChangeIsOneMessagePerChannel(t *testing.T) {
	client := tests.New(t)
	server := newWebhookServer(t, client)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	hostile := "Eve @everyone <!here> *bold*\n• Forged line"
	if _, err := db.Exec(client.Context(), `update users set name = ? where id = ?`, hostile, user.ID); err != nil {
		t.Fatal(err)
	}
	p := project(t, client, &org, "Shop")
	generic := channel(t, client, &org, "Generic", models.ChannelConfig{URL: server.URL + "/generic", Format: models.GenericFormat, Secret: "s"})
	slack := channel(t, client, &org, "Slack", models.ChannelConfig{URL: server.URL + "/slack", Format: models.SlackFormat})
	discord := channel(t, client, &org, "Discord", models.ChannelConfig{URL: server.URL + "/discord", Format: models.DiscordFormat})
	newOnly := channel(t, client, &org, "New only", models.ChannelConfig{URL: server.URL + "/new", Format: models.GenericFormat, Secret: "s"})
	rule(t, client, &p, []string{models.TriggerStatusChanged}, nil, generic, slack, discord)
	rule(t, client, &p, []string{models.TriggerNew, models.TriggerAssigned}, nil, newOnly)
	ids := manyIssues(t, client, p.ID, 30)

	client.ActingAs(&user).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop").
		PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": ids, "status": "resolved"}).
		AssertRedirect("/orgs/acme/projects/shop")
	if n := len(outbox(t, client)); n != 30 {
		t.Fatalf("%d lines in the outbox, want one per issue", n)
	}
	processOutbox(t, client)
	got := deliveries(t, client)
	if len(got) != 3 {
		t.Fatalf("%d deliveries, want one per channel that wants status changes", len(got))
	}
	for _, d := range got {
		pl := d.Payload.V
		if pl.Changed != 30 || len(pl.Changes) != actions.AlertIssueLimit || pl.New != 0 || len(pl.Issues) != 0 ||
			pl.Changes[0].Actor != hostile || pl.Changes[0].Kind != "resolved" || pl.Changes[0].PreviousStatus != "unresolved" {
			t.Errorf("channel %d: payload %+v", *d.ChannelID, pl)
		}
	}
	if n, err := actions.DeliverDue(client.Context(), 25); err != nil || n != 3 {
		t.Fatalf("DeliverDue = %d, %v", n, err)
	}
	bodies := map[string]string{}
	for i, r := range server.requests {
		bodies[r.URL.Path] = server.bodies[i]
	}
	var g struct {
		Event   string `json:"event"`
		Changed int    `json:"changed"`
		Changes []struct {
			Kind  string `json:"kind"`
			Actor string `json:"actor"`
			URL   string `json:"url"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(bodies["/generic"]), &g); err != nil || g.Event != "issue_activity" || g.Changed != 30 ||
		len(g.Changes) != 10 || g.Changes[0].Actor != hostile || !strings.Contains(g.Changes[0].URL, "/orgs/acme/projects/shop/issues/") {
		t.Errorf("generic body = %s", bodies["/generic"])
	}
	var s struct {
		Text string `json:"text"`
	}
	json.Unmarshal([]byte(bodies["/slack"]), &s)
	if !strings.Contains(s.Text, "resolved Issue") || !strings.Contains(s.Text, "And 20 more") {
		t.Errorf("Slack text = %s", s.Text)
	}
	d := discordMessage(t, bodies["/discord"]).Embeds[0]
	if !strings.Contains(d.Description, "resolved Issue") || !strings.Contains(d.Description, "And 20 more · [View all](http") {
		t.Errorf("Discord description = %s", d.Description)
	}
	for name, text := range map[string]string{"Slack": s.Text, "Discord": d.Description} {
		for _, live := range []string{"@everyone", "<!here>", "*bold*"} {
			if name == "Slack" && live == "*bold*" {
				continue // markdown is off in Slack's message
			}
			if strings.Contains(text, live) {
				t.Errorf("%s keeps %q: %s", name, live, text)
			}
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "Forged") && !strings.Contains(line, "Eve") {
				t.Errorf("%s: a name forged a line: %q", name, line)
			}
		}
	}
}

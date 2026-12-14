package feature_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/models"
	"app/tests"
)

type webhookRule struct {
	ChannelID int64            `db:"channel_id"`
	ProjectID int64            `db:"project_id"`
	Triggers  models.TextArray `db:"triggers"`
}

func TestProjectWebhooksAlwaysSendNewIssues(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	const base = "/orgs/acme/projects/shop/settings/notifications"
	as := client.ActingAs(&admin)

	client.ActingAs(&user).Get(base).AssertOK().AssertInertia("projects/Notifications")
	client.ActingAs(&user).PostJSON(base, map[string]any{"format": "discord", "url": "https://discord.example.com/x"}).AssertForbidden()
	as.PostJSON(base, map[string]any{"format": "discord", "url": "http://discord.example.com/x"}).AssertInvalid("url")
	as.PostJSON(base, map[string]any{"format": "discord", "url": "https://d.example.com/x", "events": []string{"monitor_missed"}}).
		AssertInvalid("events.0")

	// No events chosen, or "new" left out by hand: new issues stay on.
	as.PostJSON(base, map[string]any{"format": "discord", "url": "https://d.example.com/x", "events": []string{}}).AssertRedirect(base)
	created := as.PostJSON(base, map[string]any{"format": "generic", "url": "https://g.example.com/x", "events": []string{"regressed", "status_changed"}}).
		AssertRedirect(base)
	if secret := created.Flash[string]("webhookSecret"); !strings.HasPrefix(secret, "whsec_") {
		t.Errorf("secret = %q", secret)
	}
	client.ActingAs(&admin).Get(base).AssertFlashMissing("webhookSecret")
	rules, err := db.Select[webhookRule](client.Context(), `select channel_id, project_id, triggers from alert_rules where channel_id is not null order by id`)
	if err != nil || len(rules) != 2 {
		t.Fatalf("rules = %v, %v", rules, err)
	}
	if !slices.Equal(rules[0].Triggers, models.TextArray{"new"}) || !slices.Equal(rules[1].Triggers, models.TextArray{"new", "regressed", "status_changed"}) {
		t.Errorf("triggers = %v, %v", rules[0].Triggers, rules[1].Triggers)
	}
	client.AssertDatabaseHas("alert_channels", db.Values{"id": rules[0].ChannelID, "project_id": p.ID, "organization_id": org.ID})

	// Changed with no events: new issues stay on, the URL stays.
	hook := fmt.Sprintf("%s/%d", base, rules[1].ChannelID)
	as.PutJSON(hook, map[string]any{"format": "generic", "events": []string{}}).AssertRedirect(base)
	triggers, _ := db.SelectOne[models.TextArray](client.Context(), `select triggers from alert_rules where channel_id = ?`, rules[1].ChannelID)
	channel, _ := model.Find[models.AlertChannel](client.Context(), rules[1].ChannelID)
	if !slices.Equal(triggers, models.TextArray{"new"}) || channel.Settings().URL != "https://g.example.com/x" {
		t.Errorf("after the change: triggers %v, URL %q", triggers, channel.Settings().URL)
	}
	// The rule under a webhook isn't a rule users can reach.
	var ruleID int64
	db.SelectOneInto(client.Context(), &ruleID, `select id from alert_rules where channel_id = ?`, rules[1].ChannelID)
	as.PutJSON(fmt.Sprintf("/orgs/acme/projects/shop/alerts/%d", ruleID),
		map[string]any{"name": "x", "triggers": []string{"regressed"}, "channel_ids": []int64{rules[1].ChannelID}}).AssertNotFound()
	propCount(t, as.Get("/orgs/acme/projects/shop/alerts").AssertOK(), "rules", 0)

	as.Delete(hook).AssertRedirect(base)
	client.AssertDatabaseMissing("alert_channels", db.Values{"id": rules[1].ChannelID})
	client.AssertDatabaseMissing("alert_rules", db.Values{"id": ruleID})
}

func TestProjectWebhooksStayInTheirProject(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	shop := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	client.ActingAs(&admin).PostJSON("/orgs/acme/projects/shop/settings/notifications",
		map[string]any{"format": "slack", "url": "https://hooks.example.com/x"})
	var hookID int64
	if err := db.SelectOneInto(client.Context(), &hookID, `select id from alert_channels where project_id = ?`, shop.ID); err != nil {
		t.Fatal(err)
	}
	as := client.ActingAs(&admin)

	// Not among the organization's channels, nor usable by another project's rules.
	propCount(t, as.Get("/orgs/acme/alerts").AssertOK(), "channels", 0)
	propCount(t, as.Get("/orgs/acme/projects/other/alerts").AssertOK(), "channels", 0)
	as.PostJSON("/orgs/acme/projects/other/alerts",
		map[string]any{"name": "Steal", "triggers": []string{"new"}, "channel_ids": []int64{hookID}}).AssertInvalid("channel_ids")
	as.PostJSON("/orgs/acme/projects/shop/alerts",
		map[string]any{"name": "Reuse", "triggers": []string{"new"}, "channel_ids": []int64{hookID}}).AssertInvalid("channel_ids")
	as.PutJSON(fmt.Sprintf("/orgs/acme/alerts/channels/%d", hookID), map[string]any{"name": "x", "format": "generic"}).AssertNotFound()
	as.Get(fmt.Sprintf("/orgs/acme/projects/other/settings/notifications/%d", hookID)).AssertStatus(405)
	as.Delete(fmt.Sprintf("/orgs/acme/projects/other/settings/notifications/%d", hookID)).AssertNotFound()

	// A rule of another project bound to it by hand still sends nothing there.
	rule(t, client, &other, []string{models.TriggerNew}, nil, models.AlertChannel{ID: hookID})
	issue := manyIssues(t, client, other.ID, 1)[0]
	activity(t, client, issue, "new")
	processOutbox(t, client)
	client.AssertDatabaseMissing("alert_deliveries", db.Values{"channel_id": hookID})
}

func TestProjectWebhooksGetOnlyTheirEvents(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	p := project(t, client, &org, "Shop")
	if _, err := db.Exec(client.Context(), `delete from alert_rules where project_id = ?`, p.ID); err != nil {
		t.Fatal(err) // the default rule has no channel here, but leave only the webhook's
	}
	client.ActingAs(&admin).PostJSON("/orgs/acme/projects/shop/settings/notifications",
		map[string]any{"format": "discord", "url": "https://hooks.example.com/x", "events": []string{"assigned"}})
	ids := manyIssues(t, client, p.ID, 2)
	as := client.ActingAs(&admin).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop")

	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": ids, "status": "resolved"})
	activity(t, client, ids[0], "regressed")
	processOutbox(t, client)
	client.AssertDatabaseCount("alert_deliveries", 0)

	activity(t, client, ids[0], "new")
	as.PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": ids, "assignee_id": admin.ID})
	processOutbox(t, client)
	got := deliveries(t, client)
	if len(got) != 2 || got[0].Payload.V.New != 1 || got[1].Payload.V.Changed != 2 {
		t.Fatalf("deliveries = %+v", got)
	}
}

func propCount(t *testing.T, page *webtest.Response, prop string, want int) {
	t.Helper()
	if got := len(page.Prop[[]any](prop)); got != want {
		t.Errorf("%s has %d items, want %d", prop, got, want)
	}
}

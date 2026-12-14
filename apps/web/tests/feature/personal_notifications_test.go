package feature_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/actions"
	"app/mails"
	"app/models"
	"app/tests"
)

// mailbox delivers what the outbox has and returns the personal emails
// sent since the last call, as "recipient: subject".
type mailbox struct {
	t      *testing.T
	client *laraveltest.Client
	sent   *mailtest.Fake
	seen   int
}

func (m *mailbox) flush() []string {
	m.t.Helper()
	processOutbox(m.t, m.client)
	if _, err := actions.DeliverDue(m.client.Context(), 100); err != nil {
		m.t.Fatal(err)
	}
	all := m.sent.Sent[mails.IssueActivity]()
	var got []string
	for _, e := range all[m.seen:] {
		got = append(got, e.To[0].Email+": "+e.Subject)
	}
	m.seen = len(all)
	slices.Sort(got)
	return got
}

func TestPersonalEmailsGoToTheAssigneeAndWhoAssigned(t *testing.T) {
	client := tests.New(t)
	box := &mailbox{t: t, client: client, sent: mailtest.New(client)}
	org := organization(t, client, "Acme")
	x := member(t, client, &org, models.Owner)
	y := member(t, client, &org, models.Member)
	z := member(t, client, &org, models.Member)
	project(t, client, &org, "Shop")
	p, _ := db.SelectOne[models.Project](client.Context(), `select * from projects where slug = 'shop'`)
	issue := manyIssues(t, client, p.ID, 1)[0]
	as := func(u *models.User) *laraveltest.Client {
		return client.ActingAs(u).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop")
	}
	assign := func(by, to *models.User) {
		as(by).PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": []int64{issue}, "assignee_id": to.ID})
	}
	status := func(by *models.User, s string) {
		as(by).PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{issue}, "status": s})
	}
	expect := func(step string, want ...string) {
		t.Helper()
		if got := box.flush(); !slices.Equal(got, want) {
			t.Errorf("%s: emails %q, want %q", step, got, want)
		}
	}

	assign(&x, &x)
	expect("self-assignment")
	assign(&x, &y)
	expect("X assigns to Y", y.Email+": [Ronda] Issue assigned to you in Shop")
	status(&y, "resolved")
	expect("Y resolves", x.Email+": [Ronda] Issue resolved in Shop")
	status(&z, "unresolved")
	expect("Z reopens", x.Email+": [Ronda] Issue reopened in Shop", y.Email+": [Ronda] Issue reopened in Shop")

	as(&y).Put("/settings/notification-settings", form("assigned", "1", "status_changed", "0")).AssertRedirect("/settings")
	status(&z, "resolved")
	expect("Y turned status emails off", x.Email+": [Ronda] Issue resolved in Shop")
	as(&y).Put("/settings/notification-settings", form("assigned", "1", "status_changed", "1"))
	db.Exec(client.Context(), `update organization_user set alerts_muted = true where user_id = ?`, x.ID)
	status(&z, "ignored")
	expect("X muted the organization", y.Email+": [Ronda] Issue ignored in Shop")
	db.Exec(client.Context(), `update organization_user set alerts_muted = false where user_id = ?`, x.ID)

	// Y leaves between the outbox and the send: their email fails, X's goes.
	status(&z, "unresolved")
	processOutbox(t, client)
	confirmed(client.NewBrowser(), &x).Delete(fmt.Sprintf("/orgs/acme/members/%d", y.ID))
	expect("Y left", x.Email+": [Ronda] Issue reopened in Shop")
	var failed []string
	db.SelectInto(client.Context(), &failed, `select last_error from alert_deliveries where user_id = ? and status = 'failed'`, y.ID)
	if len(failed) != 1 || !strings.Contains(failed[0], "left the organization") {
		t.Errorf("Y's delivery errors = %q", failed)
	}
	// Y is out and gave the issue back: it has no assignee, and so nobody who
	// assigned it either.
	status(&z, "resolved")
	expect("after Y left")
}

func TestABulkResolutionIsOneEmailPerRecipientAndOneMessagePerChannel(t *testing.T) {
	client := tests.New(t)
	server := newWebhookServer(t, client)
	box := &mailbox{t: t, client: client, sent: mailtest.New(client)}
	org := organization(t, client, "Acme")
	x := member(t, client, &org, models.Admin)
	y := member(t, client, &org, models.Member)
	z := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	var hook models.AlertChannel
	if err := actions.SaveProjectWebhook(client.Context(), &p, &hook,
		models.ChannelConfig{URL: server.URL + "/hook", Format: models.DiscordFormat}, []string{models.TriggerStatusChanged}); err != nil {
		t.Fatal(err)
	}
	ids := manyIssues(t, client, p.ID, 30)
	if err := actions.AssignIssues(client.Context(), &org, &p, ids, &y.ID, actions.Actor{UserID: x.ID}); err != nil {
		t.Fatal(err)
	}
	box.flush() // Y's email about the 30 assignments
	server.requests = nil

	client.ActingAs(&z).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop").
		PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": ids, "status": "resolved"})
	got := box.flush()
	want := []string{x.Email + ": [Ronda] 30 issues changed in Shop", y.Email + ": [Ronda] 30 issues changed in Shop"}
	if !slices.Equal(got, want) {
		t.Errorf("emails %q, want %q", got, want)
	}
	if len(server.requests) != 1 {
		t.Errorf("%d webhook messages, want one", len(server.requests))
	}
	e := box.sent.Sent[mails.IssueActivity]()[box.seen-1]
	if !strings.Contains(e.HTML, "resolved: Issue") || !strings.Contains(e.HTML, "And 20 more") || !strings.Contains(e.HTML, z.Name) {
		t.Errorf("email:\n%s", e.Text)
	}
}

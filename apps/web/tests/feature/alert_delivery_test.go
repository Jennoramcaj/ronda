package feature_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"

	"app/actions"
	"app/mails"
	"app/models"
	"app/services"
	"app/support/webhook"
	"app/tests"
)

// activity puts an issue in the outbox, as ingest does.
func activity(t *testing.T, client *laraveltest.Client, issueID int64, kind string, envs ...string) {
	t.Helper()
	if _, err := db.Exec(client.Context(), `insert into issue_activity (issue_id, kind, environments) values (?, ?, ?)`,
		issueID, kind, models.TextArray(append([]string{}, envs...))); err != nil {
		t.Fatal(err)
	}
}

func channel(t *testing.T, client *laraveltest.Client, org *models.Organization, name string, cfg models.ChannelConfig) models.AlertChannel {
	t.Helper()
	typ := models.EmailChannel
	if cfg.URL != "" {
		typ = models.WebhookChannel
	}
	c := models.AlertChannel{OrganizationID: org.ID, Name: name, Type: typ, Config: &crypt.Encrypted[models.ChannelConfig]{Value: cfg}}
	if err := model.Create(client.Context(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func rule(t *testing.T, client *laraveltest.Client, p *models.Project, triggers, envs []string, channels ...models.AlertChannel) {
	t.Helper()
	r := models.AlertRule{ProjectID: p.ID, Name: "Rule", Triggers: triggers, Environments: envs, Enabled: true}
	if err := model.Create(client.Context(), &r); err != nil {
		t.Fatal(err)
	}
	for _, c := range channels {
		if _, err := db.Exec(client.Context(), `insert into alert_rule_channel (alert_rule_id, alert_channel_id) values (?, ?)`, r.ID, c.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func processOutbox(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if _, err := actions.ProcessOutbox(client.Context(), actions.OutboxBatch); err != nil {
		t.Fatal(err)
	}
}

func deliveries(t *testing.T, client *laraveltest.Client) []models.AlertDelivery {
	t.Helper()
	rows, err := model.Query[models.AlertDelivery]().OrderBy("id").Get(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// webhookServer is a local HTTPS receiver; the test's webhook client trusts
// it and may reach private addresses, as RONDA_WEBHOOK_ALLOW_PRIVATE allows.
type webhookServer struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	requests []*http.Request
	bodies   []string
}

func newWebhookServer(t *testing.T, client *laraveltest.Client) *webhookServer {
	t.Helper()
	s := &webhookServer{status: http.StatusOK}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests, s.bodies = append(s.requests, r), append(s.bodies, string(body))
		w.WriteHeader(s.status)
	}))
	t.Cleanup(s.Close)
	tlsConfig := s.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	services.From(client.Context()).Webhooks = webhook.New(true, false, tlsConfig)
	return s
}

func TestOutboxGroupsATickIntoOneDeliveryPerChannel(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	mailChannel := channel(t, client, &org, "Team", models.ChannelConfig{Roles: []models.Role{models.Owner}})
	hook := channel(t, client, &org, "Hook", models.ChannelConfig{URL: "https://example.com/hook", Format: models.GenericFormat, Secret: "s"})
	rule(t, client, &p, models.Triggers, nil, mailChannel, hook)
	now := client.Now()
	for range 50 {
		storeEvent(t, client, p.ID, "php/unhandled", now, "production")
		// 50 distinct issues: each needs its own fingerprint.
		if _, err := db.Exec(client.Context(), `update issues set fingerprint = md5(id::text) where project_id = ? and id = (select max(id) from issues)`, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	ids, _ := db.Select[int64](client.Context(), `select id from issues where project_id = ? order by id`, p.ID)
	for _, id := range ids {
		activity(t, client, id, "new", "production")
	}

	processOutbox(t, client)
	got := deliveries(t, client)
	if len(got) != 2 {
		t.Fatalf("%d deliveries, want one per channel", len(got))
	}
	payload := got[0].Payload.V
	if payload.New != 50 || len(payload.Issues) != actions.AlertIssueLimit || payload.Project.Name != "Shop" || payload.Organization.Slug != "acme" {
		t.Errorf("payload: %d new, %d issues kept, %+v", payload.New, len(payload.Issues), payload.Project)
	}
	client.AssertDatabaseCount("issue_activity", 0)
}

func TestOutboxRulesFilterTriggersAndEnvironments(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	c := channel(t, client, &org, "Team", models.ChannelConfig{Roles: []models.Role{models.Owner}})
	rule(t, client, &p, []string{"regressed"}, []string{"production"}, c)
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "staging")
	b := storeEvent(t, client, p.ID, "php/captured", client.Now(), "production")

	activity(t, client, a.IssueID, "regressed", "staging") // environment filtered out
	activity(t, client, b.IssueID, "new", "production")    // trigger filtered out
	processOutbox(t, client)
	if got := deliveries(t, client); len(got) != 0 {
		t.Fatalf("%d deliveries, want none", len(got))
	}
	client.AssertDatabaseCount("issue_activity", 0)

	activity(t, client, a.IssueID, "regressed", "staging", "production")
	processOutbox(t, client)
	if got := deliveries(t, client); len(got) != 1 || got[0].Payload.V.Regressed != 1 {
		t.Fatalf("deliveries = %+v", got)
	}

	// A disabled rule, or a project being deleted, sends nothing.
	db.Exec(client.Context(), `update alert_rules set enabled = false`)
	activity(t, client, a.IssueID, "regressed", "production")
	processOutbox(t, client)
	if got := deliveries(t, client); len(got) != 1 {
		t.Errorf("%d deliveries after disabling the rule", len(got))
	}
}

func TestEmailAlertsGoToTheChannelRolesExceptMuted(t *testing.T) {
	client := tests.New(t)
	sent := mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	admin := member(t, client, &org, models.Admin)
	muted := member(t, client, &org, models.Admin)
	member(t, client, &org, models.Member)
	db.Exec(client.Context(), `update organization_user set alerts_muted = true where user_id = ?`, muted.ID)
	if _, err := actions.CreateDefaultChannel(client.Context(), &org); err != nil {
		t.Fatal(err)
	}
	p := project(t, client, &org, "Shop") // gets the default rule to "Owners and admins"
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "production")
	activity(t, client, a.IssueID, "new", "production")

	processOutbox(t, client)
	if n, err := actions.DeliverDue(client.Context(), 25); err != nil || n != 1 {
		t.Fatalf("DeliverDue = %d, %v", n, err)
	}
	emails := sent.Sent[mails.Alert]()
	var to []string
	for _, e := range emails {
		to = append(to, e.To[0].Email)
	}
	if strings.Join(to, ",") != owner.Email+","+admin.Email {
		t.Errorf("recipients = %v, want the owner and the admin who didn't mute", to)
	}
	e := emails[0]
	if e.Subject != "[Ronda] New issue in Shop" || !strings.Contains(e.HTML, "Sandbox unhandled exception") ||
		!strings.Contains(e.HTML, fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", a.IssueID)) || !strings.Contains(e.Text, "production") {
		t.Errorf("email: %q\n%s", e.Subject, e.Text)
	}
	if d := deliveries(t, client)[0]; d.Status != models.DeliverySent || d.Attempts != 1 || d.SentAt == nil {
		t.Errorf("delivery = %+v", d)
	}

	// Everyone muted: nothing to send, the delivery fails at once.
	db.Exec(client.Context(), `update organization_user set alerts_muted = true`)
	activity(t, client, a.IssueID, "regressed", "production")
	processOutbox(t, client)
	actions.DeliverDue(client.Context(), 25)
	if d := deliveries(t, client)[1]; d.Status != models.DeliveryFailed || !strings.Contains(*d.LastError, "no recipients") {
		t.Errorf("delivery = %+v", d)
	}
	if n := len(sent.Sent[mails.Alert]()); n != 2 {
		t.Errorf("%d alert emails, want still 2", n)
	}
}

func TestWebhookFormatsSignAndNeutralize(t *testing.T) {
	client := tests.New(t)
	server := newWebhookServer(t, client)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	generic := channel(t, client, &org, "Generic", models.ChannelConfig{URL: server.URL + "/generic", Format: models.GenericFormat, Secret: "whsec_test"})
	slack := channel(t, client, &org, "Slack", models.ChannelConfig{URL: server.URL + "/slack", Format: models.SlackFormat})
	discord := channel(t, client, &org, "Discord", models.ChannelConfig{URL: server.URL + "/discord", Format: models.DiscordFormat})
	rule(t, client, &p, models.Triggers, nil, generic, slack, discord)
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "production")
	hostile := "Boom @everyone @channel <!here> <@U123> *bold* _it_ ~s~ `code` [x](https://evil.example)" +
		"\n• New: Forged line\u2028• New: Another\r• New: Third"
	db.Exec(client.Context(), `update issues set title = ? where id = ?`, hostile, a.IssueID)
	activity(t, client, a.IssueID, "new", "production")

	processOutbox(t, client)
	if n, err := actions.DeliverDue(client.Context(), 25); err != nil || n != 3 {
		t.Fatalf("DeliverDue = %d, %v", n, err)
	}
	bodies := map[string]string{}
	for i, r := range server.requests {
		bodies[r.URL.Path] = server.bodies[i]
		if r.URL.Path == "/generic" {
			sig := r.Header.Get("X-Ronda-Signature")
			var ts int64
			fmt.Sscanf(sig, "t=%d,", &ts)
			if sig != webhook.Sign("whsec_test", ts, []byte(server.bodies[i])) {
				t.Errorf("signature %q doesn't match the body", sig)
			}
		}
	}

	var g struct {
		Event  string `json:"event"`
		New    int    `json:"new"`
		Issues []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(bodies["/generic"]), &g); err != nil || g.Event != "alert" || g.New != 1 || g.Issues[0].Title != hostile {
		t.Errorf("generic body = %s", bodies["/generic"])
	}

	var s struct {
		Text        string `json:"text"`
		Mrkdwn      bool   `json:"mrkdwn"`
		UnfurlLinks *bool  `json:"unfurl_links"`
		UnfurlMedia *bool  `json:"unfurl_media"`
	}
	json.Unmarshal([]byte(bodies["/slack"]), &s)
	if s.UnfurlLinks == nil || *s.UnfurlLinks || s.UnfurlMedia == nil || *s.UnfurlMedia {
		t.Errorf("Slack unfurls links or media: %s", bodies["/slack"])
	}
	for _, live := range []string{"<!here>", "<@U123>", "@everyone", "@channel"} {
		if strings.Contains(s.Text, live) {
			t.Errorf("Slack text keeps %q: %s", live, s.Text)
		}
	}
	if s.Mrkdwn || !strings.Contains(s.Text, "&lt;!here&gt;") {
		t.Errorf("Slack body = %s", bodies["/slack"])
	}

	d := discordMessage(t, bodies["/discord"])
	if parse, ok := d.AllowedMentions["parse"]; !ok || len(parse) != 0 {
		t.Errorf("Discord allowed_mentions = %v", d.AllowedMentions)
	}
	e := d.Embeds[0]
	if d.Content != "" || e.Author.Name != "Acme / Shop" || e.Title != "New issue" || !strings.HasSuffix(e.URL, "/orgs/acme/projects/shop") ||
		!strings.Contains(e.Description, "[View](http") || !strings.Contains(e.Description, "/orgs/acme/projects/shop/issues/") {
		t.Errorf("Discord body = %s", bodies["/discord"])
	}
	for _, live := range []string{"@everyone", "*bold*", "`code`", "[x](https"} {
		if strings.Contains(e.Description, live) {
			t.Errorf("Discord description keeps %q: %s", live, e.Description)
		}
	}
	// SDK text can't start a line of its own (docs/security-review.md, outbound 5).
	for name, text := range map[string]string{"Slack": s.Text, "Discord": e.Description} {
		for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' }) {
			if strings.Contains(line, "Forged") && !strings.Contains(line, "Boom") {
				t.Errorf("%s: SDK text forged a line: %q", name, line)
			}
		}
	}
}

func TestDeliveriesRetryWithBackoffThenFail(t *testing.T) {
	client := tests.New(t)
	server := newWebhookServer(t, client)
	server.status = http.StatusServiceUnavailable
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	secretURL := server.URL + "/services/SECRET-TOKEN"
	hook := channel(t, client, &org, "Hook", models.ChannelConfig{URL: secretURL, Format: models.SlackFormat})
	rule(t, client, &p, models.Triggers, nil, hook)
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	activity(t, client, a.IssueID, "new")
	processOutbox(t, client)

	for i, wait := range append([]time.Duration{0}, actions.DeliveryBackoff...) {
		client.Travel(wait)
		if n, _ := actions.DeliverDue(client.Context(), 25); n != 1 {
			t.Fatalf("attempt %d: %d deliveries due", i+1, n)
		}
		// Not due again before the backoff.
		if n, _ := actions.DeliverDue(client.Context(), 25); n != 0 {
			t.Fatalf("attempt %d: retried before the backoff", i+1)
		}
	}
	d := deliveries(t, client)[0]
	if d.Status != models.DeliveryFailed || d.Attempts != 6 || !strings.Contains(*d.LastError, "503") {
		t.Errorf("delivery = %+v", d)
	}
	if len(server.requests) != 6 {
		t.Errorf("%d requests, want 6", len(server.requests))
	}

	// A 404 fails at once; errors never carry the URL.
	server.status = http.StatusNotFound
	activity(t, client, a.IssueID, "regressed")
	processOutbox(t, client)
	actions.DeliverDue(client.Context(), 25)
	if d := deliveries(t, client)[1]; d.Status != models.DeliveryFailed || d.Attempts != 1 {
		t.Errorf("after a 404: %+v", d)
	}
	server.Close()
	activity(t, client, a.IssueID, "regressed")
	processOutbox(t, client)
	actions.DeliverDue(client.Context(), 25)
	d = deliveries(t, client)[2]
	if d.Status != models.DeliveryPending || d.LastError == nil || strings.Contains(*d.LastError, "SECRET-TOKEN") {
		t.Errorf("after a connection error: status %s, error %v", d.Status, d.LastError)
	}
}

func TestADeletedChannelFailsItsDeliveries(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	member(t, client, &org, models.Owner)
	if _, err := actions.CreateDefaultChannel(client.Context(), &org); err != nil {
		t.Fatal(err)
	}
	p := project(t, client, &org, "Shop")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	activity(t, client, a.IssueID, "new")
	processOutbox(t, client)
	db.Exec(client.Context(), `delete from alert_channels`)

	actions.DeliverDue(client.Context(), 25)
	if d := deliveries(t, client)[0]; d.Status != models.DeliveryFailed || *d.LastError != "the channel was deleted" {
		t.Errorf("delivery = %+v", d)
	}
}

type discordBody struct {
	Content         string              `json:"content"`
	AllowedMentions map[string][]string `json:"allowed_mentions"`
	Embeds          []struct {
		Author      struct{ Name string } `json:"author"`
		Title       string                `json:"title"`
		URL         string                `json:"url"`
		Description string                `json:"description"`
		Color       int                   `json:"color"`
	} `json:"embeds"`
}

func discordMessage(t *testing.T, body string) discordBody {
	t.Helper()
	var d discordBody
	if err := json.Unmarshal([]byte(body), &d); err != nil || len(d.Embeds) != 1 {
		t.Fatalf("Discord body = %s", body)
	}
	return d
}

package feature_test

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/actions"
	"app/models"
	"app/telemetry"
	"app/tests"
)

// world is what every row of the access matrix runs against: an
// organization "acme" with a member to act on, a project with a key and a
// pending invitation, and an outsider who owns "beta".
type world struct {
	actors       map[string]*models.User
	victim       models.User
	key          models.ProjectKey
	invitationID int64
	betaProject  models.Project
	issue        storedEvent
	mailChannel  models.AlertChannel
	hookChannel  models.AlertChannel
	projectHook  models.AlertChannel
	rule         models.AlertRule
	trace        storedTrace
	queryGroup   string
	monitor      int64 // shop's
	betaMonitor  int64
	apiKey       models.APIKey // the owner's
}

func newWorld(t *testing.T, client *laraveltest.Client) world {
	t.Helper()
	queuetest.New(client)
	acme := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	owner := member(t, client, &acme, models.Owner)
	admin := member(t, client, &acme, models.Admin)
	user := member(t, client, &acme, models.Member)
	outsider := member(t, client, &beta, models.Owner)
	w := world{
		actors: map[string]*models.User{"owner": &owner, "admin": &admin, "member": &user, "outsider": &outsider},
		victim: member(t, client, &acme, models.Member),
	}
	shop := project(t, client, &acme, "Shop")
	w.betaProject = project(t, client, &beta, "Api")
	w.issue = storeEvent(t, client, shop.ID, "php/unhandled", client.Now(), "production")
	storeEvent(t, client, w.betaProject.ID, "php/unhandled", client.Now(), "production")
	w.trace = storeTrace(t, client, shop.ID, "n-plus-one", client.Now(), "production", "1")
	storeTrace(t, client, w.betaProject.ID, "queries", client.Now(), "production", "1")
	storeAttempt(t, client, shop.ID, "queue-job-failed-transaction-queue.process-retry0", client.Now(), "", nil)
	storeFixtureLogs(t, client, shop.ID, "unhandled-exception-log", client.Now())
	w.monitor = newMonitor(t, client, shop.ID, monitorSpec{slug: "sandbox:heartbeat", scheduleType: "crontab", value: "* * * * *", created: client.Now()})
	w.betaMonitor = newMonitor(t, client, w.betaProject.ID, monitorSpec{slug: "beta:task", created: client.Now()})
	for _, r := range w.trace.Tx.Repeats {
		if r.Count == 12 {
			w.queryGroup = fmt.Sprint(r.GroupHash)
		}
	}
	var err error
	if w.key, err = actions.CreateKey(client.Context(), &shop, "Default"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := actions.Invite(client.Context(), &acme, &owner, "invited@example.com", models.Member, actions.DefaultInvitationDays); err != nil {
		t.Fatal(err)
	}
	invitations, err := actions.PendingInvitations(client.Context(), acme.ID)
	if err != nil || len(invitations) != 1 {
		t.Fatalf("invitations = %v, %v", invitations, err)
	}
	w.invitationID = invitations[0].ID

	mailtest.New(client)
	if w.mailChannel, err = actions.CreateDefaultChannel(client.Context(), &acme); err != nil {
		t.Fatal(err)
	}
	w.hookChannel = channel(t, client, &acme, "Hook", models.ChannelConfig{URL: "https://hooks.example.com/x", Format: models.GenericFormat, Secret: "s"})
	// An address the webhook client refuses at once: its test fails without a request.
	if err := actions.SaveProjectWebhook(client.Context(), &shop, &w.projectHook, models.ChannelConfig{URL: "https://127.0.0.1:9/x", Format: models.DiscordFormat}, nil); err != nil {
		t.Fatal(err)
	}
	if err := actions.CreateDefaultRule(client.Context(), &shop); err != nil {
		t.Fatal(err)
	}
	if w.rule, err = model.Query[models.AlertRule]().WhereEq("project_id", shop.ID).WhereNull("channel_id").First(client.Context()); err != nil {
		t.Fatal(err)
	}
	if _, w.apiKey, err = actions.CreateAPIKey(client.Context(), &owner, actions.NewAPIKey{Name: "Laptop", Permission: models.APIRead, Days: 30}); err != nil {
		t.Fatal(err)
	}
	return w
}

// Outcomes: ok is any response that isn't an error or a trip to the login page.
const (
	ok        = "ok"
	toLogin   = "login"
	forbidden = "403"
	notFound  = "404"
)

type route struct {
	method, path string
	form         url.Values
	// want per actor: anonymous, outsider, member, admin, owner.
	anonymous, outsider, member, admin, owner string
}

func (r route) want(actor string) string {
	return map[string]string{
		"anonymous": r.anonymous, "outsider": r.outsider, "member": r.member, "admin": r.admin, "owner": r.owner,
	}[actor]
}

func routes(w world) []route {
	victim := fmt.Sprintf("/orgs/acme/members/%d", w.victim.ID)
	key := fmt.Sprintf("/orgs/acme/projects/shop/keys/%d", w.key.ID)
	invitation := fmt.Sprintf("/orgs/acme/invitations/%d", w.invitationID)
	issue := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", w.issue.IssueID)
	mailChannel := fmt.Sprintf("/orgs/acme/alerts/channels/%d", w.mailChannel.ID)
	hookChannel := fmt.Sprintf("/orgs/acme/alerts/channels/%d", w.hookChannel.ID)
	rule := fmt.Sprintf("/orgs/acme/projects/shop/alerts/%d", w.rule.ID)
	projectHook := fmt.Sprintf("/orgs/acme/projects/shop/settings/notifications/%d", w.projectHook.ID)
	monitor := fmt.Sprintf("/orgs/acme/projects/shop/scheduler/%d", w.monitor)
	ruleForm := form("name", "R", "triggers[]", "new", "channel_ids[]", fmt.Sprint(w.mailChannel.ID))
	everyone := func(method, path string, f url.Values) route {
		return route{method, path, f, toLogin, notFound, ok, ok, ok}
	}
	admins := func(method, path string, f url.Values) route {
		return route{method, path, f, toLogin, notFound, forbidden, ok, ok}
	}
	owners := func(method, path string, f url.Values) route {
		return route{method, path, f, toLogin, notFound, forbidden, forbidden, ok}
	}
	settings := form("name", "Shop", "errors_per_minute", "100", "transactions_per_minute", "1000", "logs_per_minute", "1000", "n_plus_one_threshold", "5")
	retention := form("spans", "1", "events", "7", "transactions", "7", "logs", "7", "check_ins", "7", "minute", "7", "hour", "30", "day", "90")
	return []route{
		{"GET", "/", nil, toLogin, ok, ok, ok, ok},
		{"GET", "/settings", nil, toLogin, ok, ok, ok, ok},
		{"GET", "/settings/two-factor", nil, toLogin, ok, ok, ok, ok},
		{"GET", "/confirm-password", nil, toLogin, ok, ok, ok, ok},
		{"GET", "/organizations/create", nil, toLogin, forbidden, forbidden, forbidden, forbidden},
		{"POST", "/organizations", form("name", "New"), toLogin, forbidden, forbidden, forbidden, forbidden},

		// The admin area is the instance admin's only (TestAdminArea): 404 for everyone else.
		{"GET", "/admin", nil, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/retention", nil, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/retention?spans=1", nil, toLogin, notFound, notFound, notFound, notFound},
		{"PUT", "/admin/retention", retention, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/storage", nil, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/users", nil, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/api-keys", nil, toLogin, notFound, notFound, notFound, notFound},
		{"DELETE", fmt.Sprintf("/admin/api-keys/%d", w.apiKey.ID), nil, toLogin, notFound, notFound, notFound, notFound},
		{"GET", "/admin/mail", nil, toLogin, notFound, notFound, notFound, notFound},
		{"PUT", "/admin/mail", form("provider", "none"), toLogin, notFound, notFound, notFound, notFound},
		{"POST", "/admin/mail/test", nil, toLogin, notFound, notFound, notFound, notFound},

		everyone("GET", "/orgs/acme", nil),
		everyone("GET", "/orgs/acme/settings", nil),
		owners("PUT", "/orgs/acme", form("name", "Renamed")),
		everyone("DELETE", "/orgs/acme/membership", nil),
		everyone("GET", "/orgs/acme/members", nil),
		owners("PUT", victim, form("role", "admin")),
		admins("DELETE", victim, nil),
		admins("POST", "/orgs/acme/invitations", form("email", "new@example.com", "role", "member")),
		owners("POST", "/orgs/acme/invitations", form("email", "new@example.com", "role", "admin")),
		admins("POST", invitation+"/token", form("delivery", "link")),
		admins("DELETE", invitation, nil),

		everyone("GET", "/orgs/acme/projects", nil),
		admins("GET", "/orgs/acme/projects/create", nil),
		admins("POST", "/orgs/acme/projects", form("name", "Web", "platform", "javascript")),
		everyone("GET", "/orgs/acme/projects/shop", nil),
		everyone("GET", "/orgs/acme/projects/shop/settings", nil),
		everyone("GET", "/orgs/acme/projects/shop/settings/usage?period=7d", nil),
		admins("PUT", "/orgs/acme/projects/shop", settings),
		admins("DELETE", "/orgs/acme/projects/shop", nil),
		admins("POST", "/orgs/acme/projects/shop/keys", form("label", "New")),
		admins("DELETE", key, nil),

		everyone("PUT", "/orgs/acme/projects/shop/issues", form("ids[]", fmt.Sprint(w.issue.IssueID), "status", "resolved")),
		admins("POST", "/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(w.issue.IssueID), "ids[]", fmt.Sprint(w.issue.IssueID))),
		everyone("GET", issue, nil),
		everyone("GET", issue+"/events/"+w.issue.EventID, nil),
		everyone("PUT", issue+"/assignee", form("assignee_id", fmt.Sprint(w.victim.ID))),
		everyone("PUT", "/orgs/acme/projects/shop/issues/assignee", form("ids[]", fmt.Sprint(w.issue.IssueID), "assignee_id", fmt.Sprint(w.victim.ID))),

		everyone("GET", "/orgs/acme/projects/shop/dashboard", nil),
		everyone("GET", "/orgs/acme/projects/shop/users", nil),
		everyone("GET", "/orgs/acme/projects/shop/requests?user=42&query=GET", nil),
		everyone("GET", "/orgs/acme/projects/shop/requests/route?method=GET&name=/scenarios/n-plus-one", nil),
		everyone("GET", "/orgs/acme/projects/shop/queries", nil),
		everyone("GET", "/orgs/acme/projects/shop/queries/"+w.queryGroup, nil),
		everyone("GET", "/orgs/acme/projects/shop/n-plus-one", nil),
		everyone("GET", "/orgs/acme/projects/shop/outgoing-http", nil),
		everyone("GET", "/orgs/acme/projects/shop/cache", nil),
		everyone("GET", "/orgs/acme/traces/"+w.trace.TraceID, nil),
		everyone("GET", "/orgs/acme/projects/shop/traces/"+w.trace.TraceID, nil),
		everyone("GET", "/orgs/acme/projects/shop/releases?query=1.0", nil),
		everyone("GET", "/orgs/acme/projects/shop/releases/release?name=app@1.0.0%2B12", nil),
		everyone("GET", "/orgs/acme/projects/shop/jobs?query=Flaky", nil),
		everyone("GET", `/orgs/acme/projects/shop/jobs/job?name=App\Jobs\FlakyDigest&queue=default`, nil),
		everyone("GET", "/orgs/acme/projects/shop/commands", nil),
		everyone("GET", "/orgs/acme/projects/shop/commands/command?name=sandbox:digest", nil),
		everyone("GET", "/orgs/acme/projects/shop/scheduler", nil),
		everyone("GET", monitor, nil),
		admins("PUT", monitor, form("muted", "1")),
		admins("DELETE", monitor, nil),
		everyone("GET", "/orgs/acme/projects/shop/logs?level=error,warn&query=50%25_off&attribute=a&value=b&period=24h", nil),

		everyone("GET", "/orgs/acme/alerts", nil),
		admins("POST", "/orgs/acme/alerts/channels", form("name", "Team", "type", "email", "roles[]", "owner")),
		admins("PUT", mailChannel, form("name", "Renamed", "roles[]", "admin")),
		admins("POST", mailChannel+"/tests", nil),
		admins("POST", hookChannel+"/secret", nil),
		admins("DELETE", hookChannel, nil),
		everyone("GET", "/orgs/acme/projects/shop/settings/notifications", nil),
		admins("POST", "/orgs/acme/projects/shop/settings/notifications", form("format", "discord", "url", "https://hooks.example.com/y")),
		admins("PUT", projectHook, form("format", "slack", "events[]", "assigned")),
		admins("POST", projectHook+"/tests", nil),
		admins("DELETE", projectHook, nil),
		everyone("GET", "/orgs/acme/projects/shop/alerts", nil),
		admins("POST", "/orgs/acme/projects/shop/alerts", ruleForm),
		admins("PUT", rule, ruleForm),
		admins("DELETE", rule, nil),
		everyone("PUT", "/settings/notifications", form("organization_id", fmt.Sprint(w.mailChannel.OrganizationID), "muted", "1")),
		{"PUT", "/settings/email", form("email", "moved@example.com"), toLogin, ok, ok, ok, ok},
		{"GET", "/email-changes/some-token", nil, toLogin, ok, ok, ok, ok},

		// The account's own routes: they act on the logged-in user only.
		{"POST", "/confirm-password", form("password", "password"), toLogin, ok, ok, ok, ok},
		{"PUT", "/settings/profile", form("name", "Renamed"), toLogin, ok, ok, ok, ok},
		{"PUT", "/settings/notification-settings", form("assigned", "0", "status_changed", "1"), toLogin, ok, ok, ok, ok},
		{"PUT", "/settings/password", form("current_password", "password", "password", strongPassword, "password_confirmation", strongPassword), toLogin, ok, ok, ok, ok},
		{"DELETE", "/settings/sessions", nil, toLogin, ok, ok, ok, ok},
		{"POST", "/settings/two-factor", nil, toLogin, ok, ok, ok, ok},
		{"PUT", "/settings/two-factor", form("code", "000000"), toLogin, ok, ok, ok, ok},
		{"DELETE", "/settings/two-factor", nil, toLogin, ok, ok, ok, ok},
		{"POST", "/settings/two-factor/recovery-codes", nil, toLogin, ok, ok, ok, ok},
		{"GET", "/settings/api-keys", nil, toLogin, ok, ok, ok, ok},
		{"POST", "/settings/api-keys", form("name", "K", "permission", "read", "expires_in_days", "30"), toLogin, ok, ok, ok, ok},
		// A key is its owner's only: anyone else's is a 404.
		{"DELETE", fmt.Sprintf("/settings/api-keys/%d", w.apiKey.ID), nil, toLogin, notFound, notFound, notFound, ok},
		{"POST", "/logout", nil, toLogin, toLogin, toLogin, toLogin, toLogin}, // back to the login page
		// An invitation link is the token itself: an unknown one is a 404 for anyone.
		{"GET", "/invitations/unknown-token", nil, notFound, notFound, notFound, notFound, notFound},
		{"POST", "/invitations/unknown-token", form("name", "X", "password", strongPassword, "password_confirmation", strongPassword), notFound, notFound, notFound, notFound, notFound},
	}
}

// TestAccessMatrix sends every dashboard route as each kind of user, each in
// a fresh database: someone outside the organization gets a 404 everywhere
// inside it, so its existence never leaks.
func TestAccessMatrix(t *testing.T) {
	labels := routes(world{})
	for i, label := range labels {
		for _, actor := range []string{"anonymous", "outsider", "member", "admin", "owner"} {
			t.Run(fmt.Sprintf("%s %s as %s", label.method, label.path, actor), func(t *testing.T) {
				client := tests.New(t)
				w := newWorld(t, client)
				r := routes(w)[i]
				as := client
				if user := w.actors[actor]; user != nil {
					as = confirmed(client, user)
				}
				res := send(as.WithoutRedirects(), r)
				if got := outcome(res); got != r.want(actor) {
					t.Errorf("got %s (status %d, location %q), want %s", got, res.Status, res.Header.Get("Location"), r.want(actor))
				}
			})
		}
	}
}

// TestChildrenAreFoundThroughTheirParent tries acme's project, key, member
// and invitation through beta, where the outsider is owner: all 404.
func TestChildrenAreFoundThroughTheirParent(t *testing.T) {
	client := tests.New(t)
	w := newWorld(t, client)
	as := confirmed(client, w.actors["outsider"]).WithoutRedirects()

	for _, r := range []route{
		{method: "GET", path: "/orgs/beta/projects/shop"},
		{method: "PUT", path: "/orgs/beta/projects/shop", form: form("name", "Mine", "errors_per_minute", "1", "transactions_per_minute", "1", "logs_per_minute", "1", "n_plus_one_threshold", "5")},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/projects/api/keys/%d", w.key.ID)},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/members/%d", w.victim.ID)},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/members/%d", w.victim.ID), form: form("role", "owner")},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/invitations/%d", w.invitationID)},
		{method: "POST", path: fmt.Sprintf("/orgs/beta/invitations/%d/token", w.invitationID), form: form("delivery", "link")},
		{method: "GET", path: fmt.Sprintf("/orgs/beta/projects/api/issues/%d", w.issue.IssueID)},
		{method: "GET", path: fmt.Sprintf("/orgs/beta/projects/api/issues/%d/events/%s", w.issue.IssueID, w.issue.EventID)},
		{method: "PUT", path: "/orgs/beta/projects/api/issues", form: form("ids[]", fmt.Sprint(w.issue.IssueID), "status", "ignored")},
		{method: "POST", path: "/orgs/beta/projects/api/issues/merge", form: form("ids[]", fmt.Sprint(w.issue.IssueID), "ids[]", fmt.Sprint(w.issue.IssueID))},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/projects/api/issues/%d/assignee", w.issue.IssueID), form: form("assignee_id", fmt.Sprint(w.actors["outsider"].ID))},
		{method: "PUT", path: "/orgs/beta/projects/api/issues/assignee", form: form("ids[]", fmt.Sprint(w.issue.IssueID), "assignee_id", fmt.Sprint(w.actors["outsider"].ID))},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/alerts/channels/%d", w.mailChannel.ID), form: form("name", "Mine", "roles[]", "owner")},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/alerts/channels/%d", w.hookChannel.ID)},
		{method: "POST", path: fmt.Sprintf("/orgs/beta/alerts/channels/%d/tests", w.mailChannel.ID)},
		{method: "POST", path: fmt.Sprintf("/orgs/beta/alerts/channels/%d/secret", w.hookChannel.ID)},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/projects/api/alerts/%d", w.rule.ID), form: form("name", "Mine", "triggers[]", "new", "channel_ids[]", fmt.Sprint(w.mailChannel.ID))},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/projects/api/alerts/%d", w.rule.ID)},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/projects/api/settings/notifications/%d", w.projectHook.ID), form: form("format", "slack")},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/projects/api/settings/notifications/%d", w.projectHook.ID)},
		{method: "POST", path: fmt.Sprintf("/orgs/beta/projects/api/settings/notifications/%d/tests", w.projectHook.ID)},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/alerts/channels/%d", w.projectHook.ID), form: form("name", "Mine", "format", "slack")},
		{method: "GET", path: "/orgs/beta/projects/shop/requests"},
		{method: "GET", path: "/orgs/beta/projects/shop/dashboard"},
		{method: "GET", path: "/orgs/beta/projects/shop/users"},
		{method: "GET", path: "/orgs/beta/projects/api/queries/" + w.queryGroup},
		{method: "GET", path: "/orgs/beta/traces/" + w.trace.TraceID},
		{method: "GET", path: "/orgs/beta/projects/api/traces/" + w.trace.TraceID},
		{method: "GET", path: "/orgs/beta/projects/shop/traces/" + w.trace.TraceID},
		{method: "GET", path: fmt.Sprintf("/orgs/beta/projects/api/scheduler/%d", w.monitor)},
		{method: "PUT", path: fmt.Sprintf("/orgs/beta/projects/api/scheduler/%d", w.monitor), form: form("muted", "1")},
		{method: "DELETE", path: fmt.Sprintf("/orgs/beta/projects/api/scheduler/%d", w.monitor)},
		{method: "GET", path: "/orgs/beta/projects/shop/jobs"},
		{method: "GET", path: "/orgs/beta/projects/shop/logs"},
		{method: "GET", path: "/orgs/beta/projects/shop/scheduler"},
		{method: "GET", path: "/orgs/beta/projects/shop/settings/usage"},
		{method: "GET", path: "/orgs/beta/projects/shop/releases"},
	} {
		if got := outcome(send(as, r)); got != notFound {
			t.Errorf("%s %s: got %s, want 404", r.method, r.path, got)
		}
	}
	client.AssertDatabaseHas("project_keys", map[string]any{"id": w.key.ID, "revoked_at": nil})
	client.AssertDatabaseHas("issues", map[string]any{"id": w.issue.IssueID, "status": "unresolved", "assignee_id": nil})
	client.AssertDatabaseHas("alert_channels", map[string]any{"id": w.hookChannel.ID, "name": "Hook"})
	client.AssertDatabaseHas("alert_rules", map[string]any{"id": w.rule.ID})
	client.AssertDatabaseCount("alert_deliveries", 0)
	client.AssertDatabaseHas("monitors", map[string]any{"id": w.monitor, "muted": false})
}

// TestAnotherProjectsMonitorsJobsAndLogs: within its own organization, a
// project's pages don't reach another project's monitor (404), jobs or logs
// (no data), whatever ids the query string names.
func TestAnotherProjectsMonitorsJobsAndLogs(t *testing.T) {
	client := tests.New(t)
	w := newWorld(t, client)
	beta := models.Organization{ID: w.betaProject.OrganizationID}
	owner := member(t, client, &beta, models.Owner)
	// The outsider's beta gets a second project, so both projects share an organization.
	other := project(t, client, &beta, "Other")
	storeAttempt(t, client, other.ID, "queue-job-failed-transaction-queue.process-retry0", client.Now(), "", nil)
	logs := storeFixtureLogs(t, client, other.ID, "unhandled-exception-log", client.Now())
	as := confirmed(client, &owner).WithoutRedirects()

	if got := outcome(as.Get(fmt.Sprintf("/orgs/beta/projects/api/scheduler/%d", w.betaMonitor))); got != ok {
		t.Fatalf("beta's own monitor: %s", got)
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		r := route{method: method, path: fmt.Sprintf("/orgs/beta/projects/other/scheduler/%d", w.betaMonitor), form: form("muted", "1")}
		if got := outcome(send(as, r)); got != notFound {
			t.Errorf("%s another project's monitor: %s, want 404", method, got)
		}
	}
	client.AssertDatabaseHas("monitors", map[string]any{"id": w.betaMonitor, "muted": false})

	job := as.Get("/orgs/beta/projects/api/jobs/job?name=App%5CJobs%5CFlakyDigest&queue=default").AssertOK()
	if got := job.Prop[telemetry.JobRow]("stats"); got.Attempts != 0 {
		t.Errorf("another project's job: %+v", got)
	}
	if got := job.Prop[[]telemetry.RecentJob]("recent"); len(got) != 0 {
		t.Errorf("another project's attempts: %+v", got)
	}
	trace := hex.EncodeToString(logs[0].TraceID[:])
	page := as.Get("/orgs/beta/projects/api/logs?trace=" + trace).AssertOK()
	if got := page.Prop[[]telemetry.LogRow]("logs"); len(got) != 0 {
		t.Errorf("another project's logs by trace: %+v", got)
	}
	if got := as.Get("/orgs/beta/projects/other/logs?trace=" + trace).AssertOK().Prop[[]telemetry.LogRow]("logs"); len(got) != len(logs) {
		t.Errorf("the project's own logs by trace: %d, want %d", len(got), len(logs))
	}
}

func send(c *laraveltest.Client, r route) *webtest.Response {
	switch r.method {
	case "GET":
		return c.Get(r.path)
	case "POST":
		return c.Post(r.path, r.form)
	case "PUT":
		return c.Put(r.path, r.form)
	default:
		return c.Delete(r.path)
	}
}

func outcome(res *webtest.Response) string {
	switch {
	case res.Status == 403:
		return forbidden
	case res.Status == 404:
		return notFound
	case res.Status >= 300 && res.Status < 400 && strings.HasSuffix(res.Header.Get("Location"), "/login"):
		return toLogin
	case res.Status < 400:
		return ok
	}
	return fmt.Sprint(res.Status)
}

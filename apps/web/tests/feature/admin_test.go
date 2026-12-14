package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/actions"
	"app/database/factories"
	"app/models"
	"app/tests"
)

func instanceAdmin(t *testing.T, client *laraveltest.Client) models.User {
	t.Helper()
	user := client.Create(factories.User)
	if _, err := db.Exec(client.Context(), `update users set is_admin = true where id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	return reload(t, client, user.ID)
}

func retentionForm(overrides ...string) map[string][]string {
	values := map[string]string{"spans": "7", "events": "30", "transactions": "30", "logs": "30", "check_ins": "30",
		"minute": "30", "hour": "395", "day": "395"}
	for i := 0; i+1 < len(overrides); i += 2 {
		values[overrides[i]] = overrides[i+1]
	}
	var pairs []string
	for k, v := range values {
		pairs = append(pairs, k, v)
	}
	return form(pairs...)
}

// dropAfter is a hypertable's or aggregate's retention policy.
func dropAfter(t *testing.T, client *laraveltest.Client, schema, name string) string {
	t.Helper()
	v, err := db.SelectOne[string](client.Context(), `select config->>'drop_after' from timescaledb_information.jobs
		where proc_name = 'policy_retention' and hypertable_schema = ? and hypertable_name = ?`, schema, name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAdminArea(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	org := organization(t, client, "Acme")
	addMember(t, client, &org, &admin, models.Owner)
	p := project(t, client, &org, "Shop")
	storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "production")
	as := client.ActingAs(&admin)

	as.Get("/admin").AssertRedirect("/admin/retention")
	as.Get("/admin/retention").AssertOK().AssertProp("retention.events", 30).AssertProp("retention.day", 395).AssertPropMissing("estimate")

	start := time.Now()
	storage := as.Get("/admin/storage").AssertOK()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("storage page in %s, want under 500ms", elapsed)
	}
	tables := storage.Prop[[]actions.StorageRow]("tables")
	seen := map[string]actions.StorageRow{}
	for _, r := range tables {
		seen[r.Name] = r
	}
	if seen["public.events"].Chunks < 1 || seen["public.events"].TotalBytes <= 0 || !seen["aggregates.issue_counts_1h"].Aggregate {
		t.Errorf("storage rows: %+v", tables)
	}
	if storage.Prop[int64]("databaseBytes") <= 0 {
		t.Error("no database size")
	}

	users := as.Get("/admin/users").AssertOK().Prop[[]actions.InstanceUser]("users")
	if len(users) != 1 || len(users[0].Organizations) != 1 || users[0].Organizations[0] != "Acme" || users[0].TwoFactor {
		t.Errorf("users: %+v", users)
	}
}

func TestRetentionBounds(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	as := confirmed(client, &admin)

	for _, c := range []struct{ field, value string }{
		{"spans", "0"}, {"spans", "31"}, {"events", "6"}, {"events", "91"}, {"transactions", "100"},
		{"logs", "1"}, {"check_ins", "365"}, {"minute", "6"}, {"hour", "29"}, {"hour", "401"},
		{"day", "89"}, {"day", "801"}, {"events", ""},
	} {
		as.Put("/admin/retention", retentionForm(c.field, c.value)).AssertInvalid(c.field)
	}
	// Each aggregate level keeps at least as long as the one below.
	as.Put("/admin/retention", retentionForm("minute", "60", "hour", "45")).AssertInvalid("hour")
	as.Put("/admin/retention", retentionForm("hour", "200", "day", "150")).AssertInvalid("day")
	client.AssertDatabaseHas("instance_settings", map[string]any{"events_days": 30, "hour_days": 395, "updated_by": nil})
	if got := dropAfter(t, client, "public", "events"); got != "30 days" {
		t.Errorf("events policy %s after refused changes", got)
	}
}

func TestRetentionChangesThePolicies(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	as := client.ActingAs(&admin)

	// Longer retention deletes nothing: no password needed.
	as.Put("/admin/retention", retentionForm("events", "60", "spans", "14", "hour", "400", "day", "800")).AssertRedirect("/admin/retention")
	client.AssertDatabaseHas("instance_settings", map[string]any{"events_days": 60, "spans_days": 14, "updated_by": admin.ID})
	for _, c := range []struct{ schema, name, want string }{
		{"public", "events", "60 days"}, {"public", "session_updates", "60 days"}, {"public", "spans", "14 days"},
		{"public", "transactions", "30 days"}, {"public", "client_outcomes", "30 days"},
		{"aggregates", "issue_counts_1h", "400 days"}, {"aggregates", "session_stats_1d", "800 days"},
		{"aggregates", "log_counts_1m", "30 days"},
	} {
		if got := dropAfter(t, client, c.schema, c.name); got != c.want {
			t.Errorf("%s.%s: %s, want %s", c.schema, c.name, got, c.want)
		}
	}
}

func TestShorterRetentionNeedsThePassword(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	storeEvent(t, client, p.ID, "php/unhandled", client.Now().Add(-20*24*time.Hour), "production")
	shorter := retentionForm("events", "7")

	// The page estimates what the decrease deletes: the event's chunk, 20 days old.
	page := client.ActingAs(&admin).Get("/admin/retention?spans=7&events=7&transactions=30&logs=30&check_ins=30&minute=30&hour=395&day=395").AssertOK()
	estimate := page.ReloadOnly("estimate").Prop[map[string]int64]("estimate")
	if len(estimate) != 1 || estimate["events"] <= 0 {
		t.Errorf("estimate: %v, want the events chunks", estimate)
	}

	client.ActingAs(&admin).Put("/admin/retention", shorter).AssertFlash("confirmPassword", true)
	client.AssertDatabaseHas("instance_settings", map[string]any{"events_days": 30})
	if got := dropAfter(t, client, "public", "events"); got != "30 days" {
		t.Errorf("events policy %s without the password", got)
	}

	confirmed(client, &admin).Put("/admin/retention", shorter).AssertRedirect("/admin/retention")
	client.AssertDatabaseHas("instance_settings", map[string]any{"events_days": 7, "updated_by": admin.ID})
	if got := dropAfter(t, client, "public", "events"); got != "7 days" {
		t.Errorf("events policy %s, want 7 days", got)
	}
}

func TestLoginRecordsLastLogin(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	client.Post("/login", form("email", admin.Email, "password", "password")).AssertRedirect("/")
	users := client.ActingAs(&admin).Get("/admin/users").AssertOK().Prop[[]actions.InstanceUser]("users")
	if len(users) != 1 || users[0].LastLoginAt == nil {
		t.Errorf("users after a login: %+v", users)
	}
}

// The estimate takes only values the form would accept: past the bounds it
// estimates nothing (docs/security-review.md, data 5).
func TestTheRetentionEstimateTakesOnlyValidValues(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	storeEvent(t, client, p.ID, "php/unhandled", client.Now().Add(-20*24*time.Hour), "production")
	page := client.ActingAs(&admin).Get("/admin/retention?spans=7&events=-5&transactions=30&logs=30&check_ins=30&minute=30&hour=395&day=395").AssertOK()
	if estimate := page.ReloadOnly("estimate").Prop[map[string]int64]("estimate"); len(estimate) != 0 {
		t.Errorf("estimate of out-of-bounds values: %v, want none", estimate)
	}
}

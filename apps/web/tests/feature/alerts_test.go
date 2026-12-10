package feature_test

import (
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestNewOrganizationsAndProjectsGetDefaultAlerts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	owner := client.Create(factories.User)
	org, err := actions.CreateOrganization(ctx, &owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	p, err := actions.CreateProject(ctx, &org, "Shop", models.Laravel)
	if err != nil {
		t.Fatal(err)
	}

	channel, err := model.Query[models.AlertChannel]().WhereEq("organization_id", org.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Name != "Owners and admins" || channel.Type != models.EmailChannel {
		t.Errorf("channel = %+v", channel)
	}
	if roles := channel.Settings().Roles; len(roles) != 2 || roles[0] != models.Owner || roles[1] != models.Admin {
		t.Errorf("roles = %v", roles)
	}
	// The configuration is encrypted in the database.
	if raw, _ := db.SelectOne[string](ctx, `select config from alert_channels where id = ?`, channel.ID); raw == "" || raw[0] == '{' {
		t.Errorf("config stored as %q", raw)
	}

	rule, err := model.Query[models.AlertRule]().WhereEq("project_id", p.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rule.Name != "New issues and regressions" || !rule.Enabled || !slices.Equal(rule.Triggers, models.TextArray{"new", "regressed", "monitor_missed", "monitor_failed"}) || len(rule.Environments) != 0 {
		t.Errorf("rule = %+v", rule)
	}
	client.AssertDatabaseHas("alert_rule_channel", db.Values{"alert_rule_id": rule.ID, "alert_channel_id": channel.ID})
}

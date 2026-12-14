package actions

import (
	"context"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// DefaultChannelName is the channel every new organization starts with.
const DefaultChannelName = "Owners and admins"

// CreateDefaultChannel gives an organization the email channel to its owners and admins.
func CreateDefaultChannel(ctx context.Context, org *models.Organization) (models.AlertChannel, error) {
	channel := models.AlertChannel{
		OrganizationID: org.ID,
		Name:           DefaultChannelName,
		Type:           models.EmailChannel,
		Config:         &crypt.Encrypted[models.ChannelConfig]{Value: models.ChannelConfig{Roles: []models.Role{models.Owner, models.Admin}}},
	}
	return channel, model.Create(ctx, &channel)
}

// CreateDefaultRule sends a project's new issues, regressions, missed and
// failed monitors to the first email channel of its organization, when there
// is one.
func CreateDefaultRule(ctx context.Context, project *models.Project) error {
	channels, err := db.Select[int64](ctx, `
		select id from alert_channels where organization_id = ? and project_id is null and type = 'email' order by id limit 1`, project.OrganizationID)
	if err != nil || len(channels) == 0 {
		return err
	}
	rule := models.AlertRule{
		ProjectID: project.ID,
		Name:      "New issues and regressions",
		Triggers:  models.TextArray{models.TriggerNew, models.TriggerRegressed, models.TriggerMonitorMissed, models.TriggerMonitorFailed},
		Enabled:   true,
	}
	if err := model.Create(ctx, &rule); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into alert_rule_channel (alert_rule_id, alert_channel_id) values (?, ?)`, rule.ID, channels[0])
	return err
}

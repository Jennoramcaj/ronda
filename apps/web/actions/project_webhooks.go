package actions

import (
	"context"
	"slices"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// WebhookTriggers are the triggers of a project webhook's rule: new issues,
// always, and the events chosen among models.WebhookEvents. Anything else in
// events is dropped, so no request can turn new issues off.
func WebhookTriggers(events []string) models.TextArray {
	triggers := []string{models.TriggerNew}
	for _, e := range events {
		if slices.Contains(models.WebhookEvents, e) {
			triggers = append(triggers, e)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(triggers)))
}

var webhookNames = map[models.WebhookFormat]string{
	models.DiscordFormat: "Discord webhook", models.SlackFormat: "Slack webhook", models.GenericFormat: "Webhook",
}

// SaveProjectWebhook creates a project's webhook, when channel is new, or
// changes it, with the rule under it (docs/architecture.md, "Alerts"): the
// channel belongs to the project, and the rule, bound to the channel, sends
// it the project's activity of its triggers.
func SaveProjectWebhook(ctx context.Context, project *models.Project, channel *models.AlertChannel, cfg models.ChannelConfig, events []string) error {
	triggers := WebhookTriggers(events)
	return db.Transaction(ctx, func(ctx context.Context) error {
		if channel.ID != 0 {
			if err := model.Update(ctx, channel, db.Values{"name": webhookNames[cfg.Format], "config": cfg}); err != nil {
				return err
			}
			_, err := db.Exec(ctx, `update alert_rules set triggers = ?, updated_at = now() where channel_id = ? and project_id = ?`,
				triggers, channel.ID, project.ID)
			return err
		}
		*channel = models.AlertChannel{
			OrganizationID: project.OrganizationID,
			ProjectID:      &project.ID,
			Name:           webhookNames[cfg.Format],
			Type:           models.WebhookChannel,
			Config:         &crypt.Encrypted[models.ChannelConfig]{Value: cfg},
		}
		if err := model.Create(ctx, channel); err != nil {
			return err
		}
		rule := models.AlertRule{ProjectID: project.ID, ChannelID: &channel.ID, Name: "Project webhook", Triggers: triggers, Enabled: true}
		if err := model.Create(ctx, &rule); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `insert into alert_rule_channel (alert_rule_id, alert_channel_id) values (?, ?)`, rule.ID, channel.ID)
		return err
	})
}

package actions

import (
	"cmp"
	"context"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// OutboxBatch is how many outbox lines one tick takes.
const OutboxBatch = 1000

// AlertIssueLimit is how many issues a delivery keeps: a summary lists the
// first ones and counts the rest.
const AlertIssueLimit = 10

// ClaimOutboxSQL takes outbox lines that no other worker holds. The lock
// lasts until the transaction ends, after the lines are deleted.
const ClaimOutboxSQL = `
	select a.id, a.kind, a.environments, i.id as issue_id, i.project_id, i.title, i.culprit, i.level, i.times_seen
	from issue_activity a join issues i on i.id = a.issue_id
	order by a.id
	limit ?
	for update of a skip locked`

type outboxLine struct {
	ID           int64            `db:"id"`
	Kind         string           `db:"kind"`
	Environments models.TextArray `db:"environments"`
	IssueID      int64            `db:"issue_id"`
	ProjectID    int64            `db:"project_id"`
	Title        string           `db:"title"`
	Culprit      string           `db:"culprit"`
	Level        string           `db:"level"`
	TimesSeen    int64            `db:"times_seen"`
}

type ruleTarget struct {
	ProjectID    int64            `db:"project_id"`
	Triggers     models.TextArray `db:"triggers"`
	Environments models.TextArray `db:"environments"`
	ChannelID    int64            `db:"channel_id"`
}

type alertProject struct {
	ID      int64  `db:"id"`
	Name    string `db:"name"`
	Slug    string `db:"slug"`
	OrgName string `db:"org_name"`
	OrgSlug string `db:"org_slug"`
}

// ProcessOutbox turns outbox lines into alert deliveries, in one
// transaction: the lines it takes are matched against the enabled rules of
// their project, become one pending delivery per channel and project, and
// are deleted. It returns how many lines it took.
func ProcessOutbox(ctx context.Context, limit int) (int, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (int, error) {
		lines, err := db.Select[outboxLine](ctx, ClaimOutboxSQL, limit)
		if err != nil || len(lines) == 0 {
			return 0, err
		}

		projectIDs := make([]int64, 0, len(lines))
		for _, l := range lines {
			projectIDs = append(projectIDs, l.ProjectID)
		}
		projectIDs = slices.Compact(slices.Sorted(slices.Values(projectIDs)))
		targets, err := db.Select[ruleTarget](ctx, `
			select r.project_id, r.triggers, r.environments, c.id as channel_id
			from alert_rules r
			join projects p on p.id = r.project_id and p.deletion_requested_at is null
			join alert_rule_channel rc on rc.alert_rule_id = r.id
			join alert_channels c on c.id = rc.alert_channel_id and c.organization_id = p.organization_id
			where r.enabled and r.project_id in (?)`, db.In(projectIDs))
		if err != nil {
			return 0, err
		}
		projects, err := db.Select[alertProject](ctx, `
			select p.id, p.name, p.slug, o.name as org_name, o.slug as org_slug
			from projects p join organizations o on o.id = p.organization_id where p.id in (?)`, db.In(projectIDs))
		if err != nil {
			return 0, err
		}

		type key struct{ channel, project int64 }
		payloads := map[key]*models.AlertPayload{}
		var order []key
		for _, l := range lines {
			for _, channel := range matchingChannels(targets, l) {
				k := key{channel, l.ProjectID}
				p, ok := payloads[k]
				if !ok {
					p = newPayload(projects, l.ProjectID)
					payloads[k] = p
					order = append(order, k)
				}
				addIssue(p, l)
			}
		}

		now := date.Now(ctx)
		for _, k := range order {
			projectID := k.project
			delivery := models.AlertDelivery{
				ChannelID:     &k.channel,
				ProjectID:     &projectID,
				Payload:       db.JSON[models.AlertPayload]{V: *payloads[k]},
				Status:        models.DeliveryPending,
				NextAttemptAt: now,
			}
			if err := model.Create(ctx, &delivery); err != nil {
				return 0, err
			}
		}

		ids := make([]int64, len(lines))
		for i, l := range lines {
			ids[i] = l.ID
		}
		_, err = db.Exec(ctx, `delete from issue_activity where id in (?)`, db.In(ids))
		return len(lines), err
	})
}

// matchingChannels are the channels of the rules a line passes: its kind is
// a trigger, and the rule has no environments or shares one with the line.
func matchingChannels(targets []ruleTarget, l outboxLine) []int64 {
	var channels []int64
	for _, t := range targets {
		if t.ProjectID != l.ProjectID || !slices.Contains(t.Triggers, l.Kind) {
			continue
		}
		if len(t.Environments) > 0 && !slices.ContainsFunc(l.Environments, func(e string) bool { return slices.Contains(t.Environments, e) }) {
			continue
		}
		if !slices.Contains(channels, t.ChannelID) {
			channels = append(channels, t.ChannelID)
		}
	}
	return channels
}

func newPayload(projects []alertProject, projectID int64) *models.AlertPayload {
	p := &models.AlertPayload{Issues: []models.AlertIssue{}}
	if i := slices.IndexFunc(projects, func(p alertProject) bool { return p.ID == projectID }); i >= 0 {
		pr := projects[i]
		p.Organization = models.AlertOrganization{Name: pr.OrgName, Slug: pr.OrgSlug}
		p.Project = &models.AlertProject{Name: pr.Name, Slug: pr.Slug}
	}
	return p
}

// addIssue counts a line in its delivery and keeps the first issues; new
// issues sort before regressions.
func addIssue(p *models.AlertPayload, l outboxLine) {
	if l.Kind == models.TriggerRegressed {
		p.Regressed++
	} else {
		p.New++
	}
	p.Issues = append(p.Issues, models.AlertIssue{
		ID: l.IssueID, Kind: l.Kind, Title: l.Title, Culprit: l.Culprit, Level: l.Level,
		TimesSeen: l.TimesSeen, Environments: l.Environments,
	})
	slices.SortStableFunc(p.Issues, func(a, b models.AlertIssue) int { return cmp.Compare(kindOrder(a.Kind), kindOrder(b.Kind)) })
	if len(p.Issues) > AlertIssueLimit {
		p.Issues = p.Issues[:AlertIssueLimit]
	}
}

func kindOrder(kind string) int {
	if kind == models.TriggerRegressed {
		return 1
	}
	return 0
}

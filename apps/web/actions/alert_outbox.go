package actions

import (
	"cmp"
	"context"
	"slices"
	"time"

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
	select a.id, a.kind, a.environments, a.actor_id, coalesce(actor.name, '') as actor_name,
		coalesce(a.data, '{}') as data, assignee.name as assignee_name,
		i.id as issue_id, i.project_id, i.title, i.culprit, i.level, i.times_seen, i.assignee_id, i.assigned_by
	from issue_activity a join issues i on i.id = a.issue_id
	left join users actor on actor.id = a.actor_id
	left join users assignee on assignee.id = (a.data->>'assignee_id')::bigint
	order by a.id
	limit ?
	for update of a skip locked`

type outboxLine struct {
	ID           int64                        `db:"id"`
	Kind         string                       `db:"kind"`
	Environments models.TextArray             `db:"environments"`
	ActorID      *int64                       `db:"actor_id"`
	ActorName    string                       `db:"actor_name"`
	Data         db.JSON[models.ActivityData] `db:"data"`
	AssigneeName *string                      `db:"assignee_name"`
	IssueID      int64                        `db:"issue_id"`
	ProjectID    int64                        `db:"project_id"`
	Title        string                       `db:"title"`
	Culprit      string                       `db:"culprit"`
	Level        string                       `db:"level"`
	TimesSeen    int64                        `db:"times_seen"`
	AssigneeID   *int64                       `db:"assignee_id"`
	AssignedBy   *int64                       `db:"assigned_by"`
}

// recipients are who an activity emails, before their preferences: the new
// assignee of an assignment; the assignee and who assigned the issue, for a
// status change. Never who did it.
func (l outboxLine) recipients() []int64 {
	var ids []int64
	switch models.ActivityTrigger(l.Kind) {
	case models.TriggerAssigned:
		ids = append(ids, deref(l.Data.V.AssigneeID)...)
	case models.TriggerStatusChanged:
		ids = append(ids, deref(l.AssigneeID)...)
		ids = append(ids, deref(l.AssignedBy)...)
	}
	ids = slices.DeleteFunc(ids, func(id int64) bool { return l.ActorID != nil && id == *l.ActorID })
	return slices.Compact(slices.Sorted(slices.Values(ids)))
}

func deref(id *int64) []int64 {
	if id == nil {
		return nil
	}
	return []int64{*id}
}

// byUser is whether a user wrote the line: an assignment or a status
// change, rather than ingest's new issues and regressions.
func (l outboxLine) byUser() bool {
	return l.Kind != models.TriggerNew && l.Kind != models.TriggerRegressed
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
// their project, become one pending delivery per channel and project (new
// issues and regressions apart from what users did), and are deleted. It
// returns how many lines it took.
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
		targets, projects, err := rulesOf(ctx, projectIDs)
		if err != nil {
			return 0, err
		}

		deliveries := newDeliveries(projects)
		for _, l := range lines {
			for _, channel := range matchingChannels(targets, l.ProjectID, models.ActivityTrigger(l.Kind), l.Environments) {
				if l.byUser() {
					addChange(deliveries.payload(channel, l.ProjectID, changesFamily), l)
				} else {
					addIssue(deliveries.payload(channel, l.ProjectID, issuesFamily), l)
				}
			}
		}
		if err := deliveries.addPersonal(ctx, lines); err != nil {
			return 0, err
		}
		if err := deliveries.create(ctx); err != nil {
			return 0, err
		}

		ids := make([]int64, len(lines))
		for i, l := range lines {
			ids[i] = l.ID
		}
		_, err = db.Exec(ctx, `delete from issue_activity where id in (?)`, db.In(ids))
		return len(lines), err
	})
}

// NotificationPrefs are the personal emails a user takes from a project.
type NotificationPrefs struct {
	UserID        int64 `db:"user_id"`
	Assigned      bool  `db:"assigned"`
	StatusChanged bool  `db:"status_changed"`
}

// Wants is whether the preferences take the emails of an activity's kind.
func (p NotificationPrefs) Wants(kind string) bool {
	switch models.ActivityTrigger(kind) {
	case models.TriggerAssigned:
		return p.Assigned
	case models.TriggerStatusChanged:
		return p.StatusChanged
	}
	return false
}

// PersonalRecipients are the users among userIDs who may get personal emails
// about projectID, with their preferences: members of its organization who
// haven't muted it, while the project isn't being deleted.
func PersonalRecipients(ctx context.Context, projectID int64, userIDs []int64) ([]NotificationPrefs, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	return db.Select[NotificationPrefs](ctx, `
		select ou.user_id, coalesce(ns.assigned, true) as assigned, coalesce(ns.status_changed, true) as status_changed
		from projects p
		join organization_user ou on ou.organization_id = p.organization_id and not ou.alerts_muted
		left join notification_settings ns on ns.user_id = ou.user_id
		where p.id = ? and p.deletion_requested_at is null and ou.user_id in (?)
		order by ou.user_id`, projectID, db.In(userIDs))
}

// addPersonal puts the users' activity of the tick in personal emails: one
// per recipient and project, to the recipients that PersonalRecipients
// keeps and whose preferences want the activity.
func (d *deliveries) addPersonal(ctx context.Context, lines []outboxLine) error {
	wanted := map[int64][]int64{} // project → candidate recipients
	for _, l := range lines {
		if l.byUser() {
			wanted[l.ProjectID] = append(wanted[l.ProjectID], l.recipients()...)
		}
	}
	prefs := map[[2]int64]NotificationPrefs{}
	for project, users := range wanted {
		rows, err := PersonalRecipients(ctx, project, slices.Compact(slices.Sorted(slices.Values(users))))
		if err != nil {
			return err
		}
		for _, p := range rows {
			prefs[[2]int64{project, p.UserID}] = p
		}
	}
	for _, l := range lines {
		if !l.byUser() {
			continue
		}
		for _, user := range l.recipients() {
			if p, ok := prefs[[2]int64{l.ProjectID, user}]; ok && p.Wants(l.Kind) {
				addChange(d.personalPayload(user, l.ProjectID), l)
			}
		}
	}
	return nil
}

// ClaimMonitorOutboxSQL takes monitor_activity lines that no other worker
// holds, with their monitor.
const ClaimMonitorOutboxSQL = `
	select a.id, a.kind, a.state, a.last_checkin_at, a.last_status, a.next_expected_at,
		m.id as monitor_id, m.project_id, m.environment, m.slug
	from monitor_activity a join monitors m on m.id = a.monitor_id
	order by a.id
	limit ?
	for update of a skip locked`

type monitorLine struct {
	ID             int64      `db:"id"`
	Kind           string     `db:"kind"`
	State          string     `db:"state"`
	LastCheckinAt  *time.Time `db:"last_checkin_at"`
	LastStatus     *string    `db:"last_status"`
	NextExpectedAt *time.Time `db:"next_expected_at"`
	MonitorID      int64      `db:"monitor_id"`
	ProjectID      int64      `db:"project_id"`
	Environment    string     `db:"environment"`
	Slug           string     `db:"slug"`
}

// ProcessMonitorOutbox turns monitor_activity into alert deliveries like
// ProcessOutbox does with issues: the monitors of one tick, channel and
// project are one delivery, apart from the issues'.
func ProcessMonitorOutbox(ctx context.Context, limit int) (int, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (int, error) {
		lines, err := db.Select[monitorLine](ctx, ClaimMonitorOutboxSQL, limit)
		if err != nil || len(lines) == 0 {
			return 0, err
		}
		projectIDs := make([]int64, 0, len(lines))
		for _, l := range lines {
			projectIDs = append(projectIDs, l.ProjectID)
		}
		targets, projects, err := rulesOf(ctx, projectIDs)
		if err != nil {
			return 0, err
		}

		deliveries := newDeliveries(projects)
		for _, l := range lines {
			for _, channel := range matchingChannels(targets, l.ProjectID, l.Kind, []string{l.Environment}) {
				addMonitor(deliveries.payload(channel, l.ProjectID, issuesFamily), l)
			}
		}
		if err := deliveries.create(ctx); err != nil {
			return 0, err
		}

		ids := make([]int64, len(lines))
		for i, l := range lines {
			ids[i] = l.ID
		}
		_, err = db.Exec(ctx, `delete from monitor_activity where id in (?)`, db.In(ids))
		return len(lines), err
	})
}

// rulesOf reads the enabled rules of projects with their channels, and the
// projects with their organizations.
func rulesOf(ctx context.Context, projectIDs []int64) ([]ruleTarget, []alertProject, error) {
	projectIDs = slices.Compact(slices.Sorted(slices.Values(projectIDs)))
	targets, err := db.Select[ruleTarget](ctx, `
		select r.project_id, r.triggers, r.environments, c.id as channel_id
		from alert_rules r
		join projects p on p.id = r.project_id and p.deletion_requested_at is null
		join alert_rule_channel rc on rc.alert_rule_id = r.id
		join alert_channels c on c.id = rc.alert_channel_id and c.organization_id = p.organization_id
			and (c.project_id is null or c.project_id = r.project_id)
		where r.enabled and r.project_id in (?)`, db.In(projectIDs))
	if err != nil {
		return nil, nil, err
	}
	projects, err := db.Select[alertProject](ctx, `
		select p.id, p.name, p.slug, o.name as org_name, o.slug as org_slug
		from projects p join organizations o on o.id = p.organization_id where p.id in (?)`, db.In(projectIDs))
	return targets, projects, err
}

// Families of a tick's deliveries: what users did goes apart from new
// issues and regressions.
const (
	issuesFamily int64 = iota
	changesFamily
)

// deliveries gathers the payloads of one tick, one per channel, project and
// family, and one per recipient and project of the personal emails, in the
// order they were first needed.
type deliveries struct {
	projects      []alertProject
	payloads      map[[3]int64]*models.AlertPayload
	order         [][3]int64
	personal      map[[2]int64]*models.AlertPayload
	personalOrder [][2]int64
}

func newDeliveries(projects []alertProject) *deliveries {
	return &deliveries{projects: projects, payloads: map[[3]int64]*models.AlertPayload{}, personal: map[[2]int64]*models.AlertPayload{}}
}

func (d *deliveries) personalPayload(user, project int64) *models.AlertPayload {
	k := [2]int64{user, project}
	p, ok := d.personal[k]
	if !ok {
		p = newPayload(d.projects, project)
		d.personal[k] = p
		d.personalOrder = append(d.personalOrder, k)
	}
	return p
}

func (d *deliveries) payload(channel, project, family int64) *models.AlertPayload {
	k := [3]int64{channel, project, family}
	p, ok := d.payloads[k]
	if !ok {
		p = newPayload(d.projects, project)
		d.payloads[k] = p
		d.order = append(d.order, k)
	}
	return p
}

func (d *deliveries) create(ctx context.Context) error {
	now := date.Now(ctx)
	for _, k := range d.order {
		channel, project := k[0], k[1]
		delivery := models.AlertDelivery{
			ChannelID:     &channel,
			ProjectID:     &project,
			Payload:       db.JSON[models.AlertPayload]{V: *d.payloads[k]},
			Status:        models.DeliveryPending,
			NextAttemptAt: now,
		}
		if err := model.Create(ctx, &delivery); err != nil {
			return err
		}
	}
	for _, k := range d.personalOrder {
		user, project := k[0], k[1]
		delivery := models.AlertDelivery{
			UserID:        &user,
			ProjectID:     &project,
			Payload:       db.JSON[models.AlertPayload]{V: *d.personal[k]},
			Status:        models.DeliveryPending,
			NextAttemptAt: now,
		}
		if err := model.Create(ctx, &delivery); err != nil {
			return err
		}
	}
	return nil
}

// matchingChannels are the channels of the rules an activity passes: its
// kind is a trigger, and the rule has no environments or shares one with it.
func matchingChannels(targets []ruleTarget, projectID int64, kind string, environments []string) []int64 {
	var channels []int64
	for _, t := range targets {
		if t.ProjectID != projectID || !slices.Contains(t.Triggers, kind) {
			continue
		}
		if len(t.Environments) > 0 && !slices.ContainsFunc(environments, func(e string) bool { return slices.Contains(t.Environments, e) }) {
			continue
		}
		if !slices.Contains(channels, t.ChannelID) {
			channels = append(channels, t.ChannelID)
		}
	}
	return channels
}

// addChange counts what a user did in its delivery and keeps the first
// changes, in the order they happened.
func addChange(p *models.AlertPayload, l outboxLine) {
	p.Changed++
	if len(p.Changes) == AlertIssueLimit {
		return
	}
	p.Changes = append(p.Changes, models.AlertChange{
		IssueID: l.IssueID, Kind: l.Kind, Title: l.Title, Culprit: l.Culprit, Level: l.Level,
		Actor: l.ActorName, ActorID: l.ActorID, Assignee: l.AssigneeName, PreviousStatus: l.Data.V.PreviousStatus,
	})
}

// addMonitor counts a monitor's change in its delivery and keeps the first
// ones, in the order they happened.
func addMonitor(p *models.AlertPayload, l monitorLine) {
	switch l.Kind {
	case models.TriggerMonitorMissed:
		p.Missed++
	case models.TriggerMonitorFailed:
		p.Failed++
	default:
		p.Recovered++
	}
	if len(p.Monitors) == AlertIssueLimit {
		return
	}
	status := ""
	if l.LastStatus != nil {
		status = *l.LastStatus
	}
	p.Monitors = append(p.Monitors, models.AlertMonitor{
		ID: l.MonitorID, Kind: l.Kind, Slug: l.Slug, Environment: l.Environment, State: l.State,
		LastCheckinAt: l.LastCheckinAt, LastStatus: status, NextExpectedAt: l.NextExpectedAt,
	})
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

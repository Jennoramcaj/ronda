package actions

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/urls"

	"app/mails"
	"app/models"
	"app/services"
	"app/support/webhook"
)

// DeliveryBackoff is the wait before each retry of a delivery: after the
// last one, it fails.
var DeliveryBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}

// ClaimDeliverySQL takes one due delivery that no other worker holds. The
// lock lasts while it is sent, so no two workers send it.
const ClaimDeliverySQL = `
	select * from alert_deliveries
	where status = 'pending' and next_attempt_at <= ?
	order by next_attempt_at, id
	limit 1
	for update skip locked`

const maxLastError = 500

// permanent is a failure that a retry would repeat.
type permanent struct{ msg string }

func (p permanent) Error() string { return p.msg }

// DeliverDue sends up to max due deliveries, one transaction each, and
// stops early when none is left or ctx ends. It returns how many it handled.
func DeliverDue(ctx context.Context, max int) (int, error) {
	for n := 0; n < max; n++ {
		if ctx.Err() != nil {
			return n, nil
		}
		done, err := db.TransactionValue(ctx, func(ctx context.Context) (bool, error) {
			rows, err := db.Select[models.AlertDelivery](ctx, ClaimDeliverySQL, date.Now(ctx))
			if err != nil || len(rows) == 0 {
				return false, err
			}
			return true, attempt(ctx, &rows[0])
		})
		if err != nil || !done {
			return n, err
		}
	}
	return max, nil
}

// DeliverNow sends one pending delivery at once, such as a test notification,
// and returns it as it ended.
func DeliverNow(ctx context.Context, id int64) (models.AlertDelivery, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.AlertDelivery, error) {
		rows, err := db.Select[models.AlertDelivery](ctx,
			`select * from alert_deliveries where id = ? and status = 'pending' for update skip locked`, id)
		if err != nil || len(rows) == 0 {
			return models.AlertDelivery{}, err
		}
		d := rows[0]
		return d, attempt(ctx, &d)
	})
}

// attempt sends a delivery and records the outcome: sent, retried after the
// backoff, or failed.
func attempt(ctx context.Context, d *models.AlertDelivery) error {
	sendErr := send(ctx, d)
	now := date.Now(ctx)
	d.Attempts++
	d.LastError = nil
	switch {
	case sendErr == nil:
		d.Status, d.SentAt = models.DeliverySent, &now
	case errors.As(sendErr, new(permanent)) || d.Attempts > len(DeliveryBackoff) || d.Test:
		d.Status = models.DeliveryFailed
	default:
		d.NextAttemptAt = now.Add(DeliveryBackoff[d.Attempts-1])
	}
	if sendErr != nil {
		msg := lastError(sendErr)
		d.LastError = &msg
	}
	_, err := db.Exec(ctx, `
		update alert_deliveries
		set status = ?, attempts = ?, next_attempt_at = ?, last_error = ?, sent_at = ?, updated_at = ?
		where id = ?`, d.Status, d.Attempts, d.NextAttemptAt, d.LastError, d.SentAt, now, d.ID)
	return err
}

func lastError(err error) string {
	msg := err.Error()
	if len(msg) > maxLastError {
		cut := maxLastError
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "…"
	}
	return msg
}

func send(ctx context.Context, d *models.AlertDelivery) error {
	if d.UserID != nil {
		return sendPersonal(ctx, d)
	}
	if d.ChannelID == nil {
		return permanent{"the channel was deleted"}
	}
	channel, err := model.Find[models.AlertChannel](ctx, *d.ChannelID)
	if db.IsNotFound(err) {
		return permanent{"the channel was deleted"}
	}
	if err != nil {
		return err
	}
	message, err := buildMessage(ctx, &channel, d)
	if err != nil {
		return err
	}
	if channel.Type == models.EmailChannel {
		return sendEmail(ctx, &channel, message)
	}
	return sendWebhook(ctx, channel.Settings(), message)
}

// alertMessage is a delivery's content with its links, before any format.
type alertMessage struct {
	Test         bool
	Channel      string
	Organization string
	Project      string
	ProjectURL   string
	Headline     string
	New          int
	Regressed    int
	Issues       []alertLine
	Monitors     []models.AlertMonitor
	Missed       int
	Failed       int
	Recovered    int
	Changes      int // monitors that changed, the listed and the others
	Activity     []changeLine
	Changed      int // issues users changed, the listed and the others
}

type alertLine struct {
	models.AlertIssue
	URL string
}

type changeLine struct {
	models.AlertChange
	URL string
}

// SummaryOver is the number of issues above which a message is a summary.
const SummaryOver = 3

func buildMessage(ctx context.Context, channel *models.AlertChannel, d *models.AlertDelivery) (alertMessage, error) {
	p := d.Payload.V
	m := alertMessage{
		Test: d.Test, Channel: channel.Name, Organization: p.Organization.Name,
		Headline: mails.AlertHeadline(p.New, p.Regressed), New: p.New, Regressed: p.Regressed,
		Monitors: p.Monitors, Missed: p.Missed, Failed: p.Failed, Recovered: p.Recovered, Changes: p.Missed + p.Failed + p.Recovered,
	}
	if m.Changes > 0 {
		m.Headline = mails.MonitorHeadline(p.Missed, p.Failed, p.Recovered)
	}
	if p.Changed > 0 {
		m.Headline, m.Changed = mails.ChangeHeadline(p.Changed), p.Changed
	}
	if d.Test || p.Project == nil {
		org, err := model.Find[models.Organization](ctx, channel.OrganizationID)
		if err != nil {
			return m, err
		}
		m.Organization, m.Headline = org.Name, "Test notification"
		return m, nil
	}
	m.Project = p.Project.Name
	var err error
	m.ProjectURL, err = urls.Route(ctx, "projects.show", "organization", p.Organization.Slug, "project", p.Project.Slug)
	if err != nil {
		return m, err
	}
	for _, issue := range p.Issues {
		link, err := urls.Route(ctx, "issues.show", "organization", p.Organization.Slug, "project", p.Project.Slug, "issue", issue.ID)
		if err != nil {
			return m, err
		}
		m.Issues = append(m.Issues, alertLine{AlertIssue: issue, URL: link})
	}
	for _, change := range p.Changes {
		link, err := urls.Route(ctx, "issues.show", "organization", p.Organization.Slug, "project", p.Project.Slug, "issue", change.IssueID)
		if err != nil {
			return m, err
		}
		m.Activity = append(m.Activity, changeLine{AlertChange: change, URL: link})
	}
	return m, nil
}

func (m alertMessage) summary() bool { return m.New+m.Regressed > SummaryOver }

func (m alertMessage) more() int {
	return max(m.New+m.Regressed-len(m.Issues), 0) + max(m.Changes-len(m.Monitors), 0) + max(m.Changed-len(m.Activity), 0)
}

// subject names only the project and counts: titles come from SDKs and
// never enter a header.
func (m alertMessage) subject() string {
	if m.Test {
		return "[Ronda] Test notification"
	}
	return fmt.Sprintf("[Ronda] %s in %s", m.Headline, oneLine(m.Project))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sendEmail mails each member with the channel's roles who hasn't muted the
// organization, resolved now rather than when the alert was queued.
func sendEmail(ctx context.Context, channel *models.AlertChannel, m alertMessage) error {
	roles := channel.Settings().Roles
	if len(roles) == 0 {
		return permanent{"the channel has no roles"}
	}
	recipients, err := db.Select[models.User](ctx, `
		select u.* from users u join organization_user ou on ou.user_id = u.id
		where ou.organization_id = ? and ou.role in (?) and not ou.alerts_muted
		order by u.id`, channel.OrganizationID, db.In(roles))
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return permanent{"no recipients: nobody with these roles, or everyone muted the organization"}
	}
	mailable := mails.Alert{
		Test: m.Test, Channel: m.Channel, Organization: m.Organization, Project: m.Project,
		ProjectURL: m.ProjectURL, Headline: m.Headline, Summary: m.summary(), More: m.more(), Subject: m.subject(),
	}
	for _, l := range m.Issues {
		mailable.Issues = append(mailable.Issues, mails.AlertLine{
			Kind: l.Kind, Title: l.Title, Culprit: l.Culprit, Level: l.Level, TimesSeen: l.TimesSeen,
			Environments: environmentsText(l.Environments), URL: l.URL,
		})
	}
	for _, mon := range m.Monitors {
		mailable.Monitors = append(mailable.Monitors, mails.AlertMonitorLine{
			Change: monitorChange(mon), Slug: mon.Slug, Environment: environmentsText([]string{mon.Environment}),
			LastCheckin: checkinText(mon), NextExpected: timeText(mon.NextExpectedAt),
		})
	}
	for _, user := range recipients {
		if err := mail.To(user).Send(ctx, mailable); err != nil {
			return err
		}
	}
	return nil
}

// sendPersonal mails a user what others did to issues they are assigned to
// or assigned, checking again that they may and want to get it: they may
// have left, muted the organization or turned the emails off since.
func sendPersonal(ctx context.Context, d *models.AlertDelivery) error {
	if d.ProjectID == nil {
		return permanent{"the project was deleted"}
	}
	prefs, err := PersonalRecipients(ctx, *d.ProjectID, []int64{*d.UserID})
	if err != nil {
		return err
	}
	if len(prefs) == 0 {
		return permanent{"the recipient left the organization or muted it, or the project is being deleted"}
	}
	user, err := model.Find[models.User](ctx, *d.UserID)
	if db.IsNotFound(err) {
		return permanent{"the recipient's account was deleted"}
	}
	if err != nil {
		return err
	}
	p := d.Payload.V
	if p.Project == nil {
		return permanent{"the project was deleted"}
	}
	projectURL, err := urls.Route(ctx, "projects.show", "organization", p.Organization.Slug, "project", p.Project.Slug)
	if err != nil {
		return err
	}
	m := mails.IssueActivity{Organization: p.Organization.Name, Project: p.Project.Name, ProjectURL: projectURL,
		More: max(p.Changed-len(p.Changes), 0)}
	var firstKind string
	for _, c := range p.Changes {
		if !prefs[0].Wants(c.Kind) {
			continue
		}
		if firstKind == "" {
			firstKind = c.Kind
		}
		link, err := urls.Route(ctx, "issues.show", "organization", p.Organization.Slug, "project", p.Project.Slug, "issue", c.IssueID)
		if err != nil {
			return err
		}
		change := c.Kind
		if c.Kind == models.ActivityAssigned {
			change = "assigned you"
		}
		m.Changes = append(m.Changes, mails.ActivityLine{Actor: actorName(c.Actor), Change: change, Title: c.Title, Culprit: c.Culprit, URL: link})
	}
	if len(m.Changes) == 0 {
		return permanent{"the recipient turned these emails off"}
	}
	m.Headline = personalHeadline(firstKind, len(m.Changes)+m.More)
	m.Subject = fmt.Sprintf("[Ronda] %s in %s", m.Headline, oneLine(p.Project.Name))
	return mail.To(user).Send(ctx, m)
}

// personalHeadline says what changed without any title or name, so it can
// be the subject: "Issue assigned to you", "Issue resolved", "3 issues changed".
func personalHeadline(kind string, n int) string {
	switch {
	case n != 1:
		return mails.ChangeHeadline(n)
	case kind == models.ActivityAssigned:
		return "Issue assigned to you"
	}
	return "Issue " + kind
}

func environmentsText(envs []string) string {
	out := make([]string, len(envs))
	for i, e := range envs {
		out[i] = e
		if e == "" {
			out[i] = "(none)"
		}
	}
	return strings.Join(out, ", ")
}

// sendWebhook posts the message in the channel's format. 2xx is sent; 408,
// 429 and 5xx are retried; any other status, a URL that is no longer valid
// or a forbidden address fail at once.
func sendWebhook(ctx context.Context, cfg models.ChannelConfig, m alertMessage) error {
	body, err := webhookBody(cfg.Format, m, date.Now(ctx))
	if err != nil {
		return err
	}
	header := http.Header{"Content-Type": {"application/json"}, "User-Agent": {"Ronda-Webhook/1"}}
	if cfg.Format == models.GenericFormat {
		header.Set("X-Ronda-Signature", webhook.Sign(cfg.Secret, date.Now(ctx).Unix(), body))
	}
	status, err := services.From(ctx).Webhooks.Post(ctx, cfg.URL, body, header)
	switch {
	case errors.Is(err, webhook.ErrBadURL), errors.Is(err, webhook.ErrForbiddenAddress):
		return permanent{webhookError(err)}
	case err != nil:
		return errors.New(webhookError(err))
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("the webhook answered %d", status)
	case status >= 300 && status < 400:
		return permanent{fmt.Sprintf("the webhook answered %d: redirects are not followed", status)}
	}
	return permanent{fmt.Sprintf("the webhook answered %d", status)}
}

// webhookError is what a delivery keeps of a failed request: a class, never
// the error itself, which carries the resolved addresses or whether a host
// name exists, and every member of the organization reads it
// (docs/security-review.md, outbound 2).
func webhookError(err error) string {
	var dns *net.DNSError
	var tlsErr *tls.CertificateVerificationError
	switch {
	case errors.Is(err, webhook.ErrBadURL):
		return "the URL is not a public https URL"
	case errors.Is(err, webhook.ErrForbiddenAddress):
		return "the URL leads to an address that is not public"
	case errors.As(err, &dns):
		return "the host name does not resolve"
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "the webhook did not answer in time"
	case errors.As(err, &tlsErr):
		return "the webhook's TLS certificate is not valid"
	}
	return "the webhook could not be reached"
}

// MaskURL is how a webhook URL shows outside its channel's form: scheme and
// host, the path hidden.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(invalid URL)"
	}
	return u.Scheme + "://" + u.Host + "/…"
}

func webhookBody(format models.WebhookFormat, m alertMessage, now time.Time) ([]byte, error) {
	switch format {
	case models.SlackFormat:
		// No previews: a link in an issue title would make Slack fetch it.
		return json.Marshal(map[string]any{"text": plainText(m, slackEscape), "mrkdwn": false,
			"unfurl_links": false, "unfurl_media": false})
	case models.DiscordFormat:
		return discordBody(m, now)
	}
	issues := make([]map[string]any, 0, len(m.Issues))
	for _, l := range m.Issues {
		issues = append(issues, map[string]any{
			"id": l.ID, "kind": l.Kind, "title": l.Title, "culprit": l.Culprit, "level": l.Level,
			"times_seen": l.TimesSeen, "environments": l.Environments, "url": l.URL,
		})
	}
	event := "alert"
	if m.Test {
		event = "test"
	}
	if m.Changed > 0 {
		changes := make([]map[string]any, 0, len(m.Activity))
		for _, c := range m.Activity {
			changes = append(changes, map[string]any{
				"issue_id": c.IssueID, "kind": c.Kind, "title": c.Title, "culprit": c.Culprit, "level": c.Level,
				"actor": c.Actor, "assignee": c.Assignee, "previous_status": c.PreviousStatus, "url": c.URL,
			})
		}
		return json.Marshal(map[string]any{
			"event": "issue_activity", "organization": m.Organization, "project": m.Project, "url": m.ProjectURL,
			"changed": m.Changed, "changes": changes,
		})
	}
	body := map[string]any{
		"event": event, "organization": m.Organization, "project": m.Project, "url": m.ProjectURL,
		"new": m.New, "regressed": m.Regressed, "issues": issues,
	}
	if len(m.Monitors) > 0 {
		monitors := make([]map[string]any, 0, len(m.Monitors))
		for _, mon := range m.Monitors {
			monitors = append(monitors, map[string]any{
				"kind": mon.Kind, "slug": mon.Slug, "environment": mon.Environment, "state": mon.State,
				"last_checkin_at": utc(mon.LastCheckinAt), "last_status": mon.LastStatus, "next_expected_at": utc(mon.NextExpectedAt),
			})
		}
		body["event"], body["monitors"], body["issues"] = "monitor_alert", monitors, nil
		body["missed"], body["failed"], body["recovered"] = m.Missed, m.Failed, m.Recovered
	}
	return json.Marshal(body)
}

// plainText is the message as lines of text, every value from an SDK passed
// through escape.
func plainText(m alertMessage, escape func(string) string) string {
	if m.Test {
		return escape(fmt.Sprintf("Test notification from Ronda for the %q channel of %s.", m.Channel, m.Organization))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s in %s / %s\n", escape(m.Headline), escape(m.Organization), escape(m.Project))
	for _, mon := range m.Monitors {
		fmt.Fprintf(&b, "• %s: %s in %s. Last check-in: %s. Next run expected: %s. %s\n", monitorChange(mon),
			escape(truncate(mon.Slug, 200)), escape(environmentsText([]string{mon.Environment})), checkinText(mon),
			timeText(mon.NextExpectedAt), m.ProjectURL)
	}
	for _, c := range m.Activity {
		actor, title := escape(truncate(actorName(c.Actor), 100)), escape(truncate(c.Title, 200))
		switch {
		case c.Kind == models.ActivityAssigned && c.Assignee != nil:
			fmt.Fprintf(&b, "• %s assigned %s to %s", actor, title, escape(truncate(*c.Assignee, 100)))
		case c.Kind == models.ActivityAssigned:
			fmt.Fprintf(&b, "• %s unassigned %s", actor, title)
		default:
			fmt.Fprintf(&b, "• %s %s %s", actor, c.Kind, title)
		}
		fmt.Fprintf(&b, ". %s\n", c.URL)
	}
	for _, l := range m.Issues {
		kind := "New"
		if l.Kind == models.TriggerRegressed {
			kind = "Regression"
		}
		fmt.Fprintf(&b, "• %s: %s", kind, escape(truncate(l.Title, 200)))
		if l.Culprit != "" {
			fmt.Fprintf(&b, " (%s)", escape(truncate(l.Culprit, 200)))
		}
		fmt.Fprintf(&b, ". %d events", l.TimesSeen)
		if len(l.Environments) > 0 {
			fmt.Fprintf(&b, " in %s", escape(environmentsText(l.Environments)))
		}
		fmt.Fprintf(&b, ". %s\n", l.URL)
	}
	if more := m.more(); more > 0 {
		fmt.Fprintf(&b, "And %d more: %s\n", more, m.ProjectURL)
	}
	return b.String()
}

// Colors of a Discord embed's side bar.
const (
	discordRed    = 0xe5484d
	discordOrange = 0xf76b15
	discordGreen  = 0x30a46c
	discordBlue   = 0x3e63dd
	discordGray   = 0x8b8d98
)

// discordDescription keeps the embed under Discord's 4096 characters for a
// description and 6000 for a message: blocks that don't fit become "And N more".
const discordDescription = 3800

// discordBody is the message as one embed: the organization and project
// above, the headline as a title that opens the project, and a block per
// issue, monitor or change with a View link. Text from SDKs and names go
// only in the description, escaped; the content is empty, so no link in it
// gets a preview, and mentions are off.
func discordBody(m alertMessage, now time.Time) ([]byte, error) {
	embed := map[string]any{
		"color": discordColor(m), "footer": map[string]any{"text": "Ronda"}, "timestamp": now.UTC().Format(time.RFC3339),
	}
	if m.Test {
		embed["title"] = "Test notification"
		embed["description"] = fmt.Sprintf("The **%s** channel of %s is ready.",
			discordEscape(truncate(m.Channel, 100)), discordEscape(truncate(m.Organization, 100)))
	} else {
		embed["author"] = map[string]any{"name": truncate(flat(m.Organization+" / "+m.Project), 250)}
		embed["title"], embed["url"], embed["description"] = m.Headline, m.ProjectURL, discordBlocks(m)
	}
	return json.Marshal(map[string]any{"allowed_mentions": map[string]any{"parse": []string{}}, "embeds": []any{embed}})
}

func discordColor(m alertMessage) int {
	switch {
	case m.Test:
		return discordGray
	case m.Changes > 0 && m.Missed+m.Failed == 0:
		return discordGreen
	case m.Changes > 0:
		return discordRed
	case m.Changed > 0:
		return discordBlue
	case m.New == 0 && m.Regressed > 0:
		return discordOrange
	}
	return discordRed
}

func discordBlocks(m alertMessage) string {
	var blocks []string
	for _, mon := range m.Monitors {
		blocks = append(blocks, fmt.Sprintf("**%s** · %s · %s\nLast check-in: %s · Next run: %s · [View](%s)",
			monitorChange(mon), discordEscape(truncate(mon.Slug, 200)), discordEscape(environmentsText([]string{mon.Environment})),
			checkinText(mon), timeText(mon.NextExpectedAt), m.ProjectURL))
	}
	for _, c := range m.Activity {
		actor, title := discordEscape(truncate(actorName(c.Actor), 100)), discordEscape(truncate(c.Title, 200))
		var line string
		switch {
		case c.Kind == models.ActivityAssigned && c.Assignee != nil:
			line = fmt.Sprintf("**%s** assigned %s to **%s**", actor, title, discordEscape(truncate(*c.Assignee, 100)))
		case c.Kind == models.ActivityAssigned:
			line = fmt.Sprintf("**%s** unassigned %s", actor, title)
		default:
			line = fmt.Sprintf("**%s** %s %s", actor, c.Kind, title)
		}
		blocks = append(blocks, fmt.Sprintf("%s · [View](%s)", line, c.URL))
	}
	for _, l := range m.Issues {
		kind := "New"
		if l.Kind == models.TriggerRegressed {
			kind = "Regression"
		}
		b := fmt.Sprintf("**%s** · %s", kind, discordEscape(truncate(l.Title, 200)))
		if l.Culprit != "" {
			b += "\n*" + discordEscape(truncate(l.Culprit, 200)) + "*"
		}
		events := fmt.Sprintf("%d events", l.TimesSeen)
		if l.TimesSeen == 1 {
			events = "1 event"
		}
		if len(l.Environments) > 0 {
			events += " · " + discordEscape(environmentsText(l.Environments))
		}
		blocks = append(blocks, fmt.Sprintf("%s\n%s · [View](%s)", b, events, l.URL))
	}
	var desc strings.Builder
	more := m.more()
	for i, b := range blocks {
		if desc.Len()+len(b) > discordDescription {
			more += len(blocks) - i
			break
		}
		desc.WriteString(b + "\n\n")
	}
	if more > 0 {
		fmt.Fprintf(&desc, "And %d more · [View all](%s)", more, m.ProjectURL)
	}
	return strings.TrimSpace(desc.String())
}

// actorName is who did something, or a stand-in once their account is gone.
func actorName(name string) string {
	if name == "" {
		return "Someone"
	}
	return name
}

// monitorChange says what happened to a monitor: missed, failed, timed out, recovered.
func monitorChange(m models.AlertMonitor) string {
	switch {
	case m.Kind == models.TriggerMonitorMissed:
		return "Missed"
	case m.Kind == models.TriggerMonitorFailed && m.State == models.MonitorTimeout:
		return "Timed out"
	case m.Kind == models.TriggerMonitorFailed:
		return "Failed"
	}
	return "Recovered"
}

// checkinText is a monitor's last check-in: when, and its status.
func checkinText(m models.AlertMonitor) string {
	if m.LastCheckinAt == nil {
		return "none"
	}
	return fmt.Sprintf("%s (%s)", timeText(m.LastCheckinAt), strings.ReplaceAll(m.LastStatus, "_", " "))
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func timeText(t *time.Time) string {
	if t == nil {
		return "not scheduled"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// slackEscape neutralizes Slack's control sequences (<!here>, <@U1>, links)
// by escaping &, < and >, and breaks @channel and @everyone with a zero-width
// space. The message also turns markdown off.
func slackEscape(s string) string {
	s = flat(s)
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	return strings.ReplaceAll(s, "@", "@​")
}

var discordMarkdown = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, ">", `\>`, "#", `\#`,
	"-", `\-`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "<", `\<`, ":", `\:`,
)

// discordEscape escapes Discord's markdown with backslashes and breaks
// mentions; allowed_mentions turns them off as well.
func discordEscape(s string) string {
	return strings.ReplaceAll(discordMarkdown.Replace(flat(s)), "@", "@​")
}

// flat puts SDK text on one line: a line break, a line or paragraph
// separator or any other control character would let it forge lines of
// the alert (docs/security-review.md, outbound 5).
func flat(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// SendTestNotification sends a test message to a channel at once, without
// the outbox. A failed test isn't retried.
func SendTestNotification(ctx context.Context, channel *models.AlertChannel) (models.AlertDelivery, error) {
	d := models.AlertDelivery{
		ChannelID: &channel.ID,
		Test:      true,
		Payload:   db.JSON[models.AlertPayload]{V: models.AlertPayload{Issues: []models.AlertIssue{}}},
		Status:    models.DeliveryPending,
		// Not due yet for the worker's tick, which would take it first: the
		// request sends it, and the worker only if the request dies.
		NextAttemptAt: date.Now(ctx).Add(time.Minute),
	}
	if err := model.Create(ctx, &d); err != nil {
		return d, err
	}
	return DeliverNow(ctx, d.ID)
}

// PruneDeliveries deletes the deliveries older than 30 days.
func PruneDeliveries(ctx context.Context) error {
	_, err := db.Exec(ctx, `delete from alert_deliveries where created_at < ?`, date.Now(ctx).Add(-30*24*time.Hour))
	return err
}

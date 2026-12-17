// Package issues shows an issue with one of its events.
package issues

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
	"app/telemetry"
)

// Show is an issue with its latest event.
func Show(r *web.Request) *web.Response {
	return Render(r, "")
}

// Render is the issue page of the route's {issue}, found through the
// organization and the project, with the event eventID of that issue, or its
// latest event when eventID is empty. Another issue's event is 404.
func Render(r *web.Request, eventID string) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	issue, err := Find(r, &project)
	if err != nil {
		return web.Fail(err)
	}

	// The issue's events are those of its fingerprint and of the merged ones.
	merged, err := telemetry.MergedFingerprints(r, project.ID, []int64{issue.ID})
	if err != nil {
		return web.Fail(err)
	}
	fingerprints := telemetry.IssueFingerprints(issue.Fingerprint, merged[issue.ID])

	now := date.Now(r)
	q := r.URL.Query()
	chart := q.Get("chart")
	if _, ok := telemetry.ChartPeriods[chart]; !ok {
		chart = "24h"
	}
	rng := telemetry.IssueRange(chart, now)
	ret, err := actions.CurrentRetention(r)
	if err != nil {
		return web.Fail(err)
	}
	// A selection on the chart: its events and users, and the navigation
	// between events, stay inside it.
	var within *telemetry.Range
	lim := telemetry.RangeLimits{Oldest: projects.Days(min(ret.Events, ret.Hour)), Minutes: projects.Days(ret.Minute)}
	if custom, ok := telemetry.CustomRange(chart, q.Get("from"), q.Get("to"), now, lim); ok {
		rng, within = custom, &custom
	}

	var event telemetry.Event
	if eventID == "" {
		event, err = telemetry.LatestEvent(r, project.ID, fingerprints, within)
	} else {
		event, err = telemetry.FindEvent(r, project.ID, fingerprints, eventID)
	}
	// Every event past the retention: the latest one kept with the issue.
	kept := false
	if db.IsNotFound(err) && eventID == "" && within == nil {
		event, err = telemetry.KeptEvent(r, project.ID, issue.ID)
		kept = err == nil
	}
	mergedList := merged[issue.ID]
	if mergedList == nil {
		mergedList = []telemetry.MergedFingerprint{}
	}
	props := inertia.Props{"project": project, "issue": issue, "merged": mergedList, "canMerge": canMerge(r), "event": nil, "eventKept": kept, "neighbors": nil, "traceUrl": nil, "traceLogs": []telemetry.LogRow{}}
	switch {
	case err == nil && kept:
		// Its trace, logs and neighbors are gone with the retention.
		props["event"] = telemetry.NewEventView(event, issue.FingerprintParts.V)
	case err == nil:
		props["event"] = telemetry.NewEventView(event, issue.FingerprintParts.V)
		neighbors, err := telemetry.EventNeighbors(r, project.ID, fingerprints, event, within)
		if err != nil {
			return web.Fail(err)
		}
		props["neighbors"] = neighbors
		if event.TraceID != "" {
			found, err := telemetry.TraceExists(r, org.ID, event.TraceID, event.TS)
			if err != nil {
				return web.Fail(err)
			}
			if found {
				props["traceUrl"] = fmt.Sprintf("/orgs/%s/projects/%s/traces/%s?ts=%d", org.Slug, project.Slug, event.TraceID, event.TS.Unix())
			}
			from, to := telemetry.TraceWindow(&event.TS, event.TS)
			logs, err := telemetry.TraceLogs(r, org.ID, event.TraceID, from, to, eventLogLimit)
			if err != nil {
				return web.Fail(err)
			}
			if logs != nil {
				props["traceLogs"] = logs
			}
		}
	case db.IsNotFound(err) && eventID == "":
		// No event in the selection, or none kept: the issue stays, without events.
	default:
		return web.Fail(err)
	}

	members, err := actions.Assignees(r, org)
	if err != nil {
		return web.Fail(err)
	}
	environments, err := telemetry.IssueEnvironments(r, project.ID, issue.ID)
	if err != nil {
		return web.Fail(err)
	}
	history, err := actions.IssueHistory(r, &issue)
	if err != nil {
		return web.Fail(err)
	}

	props["members"] = members
	props["environments"] = environments
	props["history"] = history
	props["chartPeriod"] = chart
	props["range"] = rng
	props["chart"] = inertia.Defer(func(ctx context.Context) ([]telemetry.Point, error) {
		return telemetry.IssueSeries(ctx, project.ID, fingerprints, rng)
	})
	props["occurrences"] = inertia.Defer(func(ctx context.Context) ([]telemetry.Occurrence, error) {
		return telemetry.Occurrences(ctx, project.ID, fingerprints, within, occurrenceLimit)
	})
	props["affectedUsers"] = inertia.Defer(func(ctx context.Context) (int64, error) {
		return telemetry.AffectedUsers(ctx, project.ID, fingerprints, rng)
	})
	return inertia.Render("issues/Show", props)
}

// occurrenceLimit is how many of an issue's latest events its page lists.
const occurrenceLimit = 15

// eventLogLimit is how many logs of its trace an event's page shows.
const eventLogLimit = 100

// Find is the {issue} of the route, looked up inside project.
func Find(r *web.Request, project *models.Project) (models.Issue, error) {
	return model.Query[models.Issue]().WhereEq("project_id", project.ID).FromRoute(r, "issue")
}

var uuidText = regexp.MustCompile(`^[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}$`)

// EventID reads an event id from the URL: a uuid with or without dashes, or
// "" for anything else.
func EventID(s string) string {
	if !uuidText.MatchString(s) {
		return ""
	}
	return strings.ToLower(s)
}

// canMerge tells the page whether the user may merge issues: admins and owners.
func canMerge(r *web.Request) bool {
	_, role := middleware.CurrentOrganization(r)
	return role.AtLeast(models.Admin)
}

// Throttle counts a change of issues by the user (actions.CountIssueChange):
// past the limit it is the response to give, back to the page with a
// message; nil otherwise.
func Throttle(r *web.Request) *web.Response {
	err := actions.CountIssueChange(r, models.CurrentUser(r).ID)
	if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
		inertia.Flash(r, "status", "Too many changes to issues: try again in a minute.")
		return web.Back()
	}
	if err != nil {
		return web.Fail(err)
	}
	return nil
}

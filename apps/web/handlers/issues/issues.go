// Package issues shows an issue with one of its events.
package issues

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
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

	var event telemetry.Event
	if eventID == "" {
		event, err = telemetry.LatestEvent(r, project.ID, fingerprints)
	} else {
		event, err = telemetry.FindEvent(r, project.ID, fingerprints, eventID)
	}
	mergedList := merged[issue.ID]
	if mergedList == nil {
		mergedList = []telemetry.MergedFingerprint{}
	}
	props := inertia.Props{"project": project, "issue": issue, "merged": mergedList, "canMerge": canMerge(r), "event": nil, "neighbors": nil, "traceUrl": nil, "traceLogs": []telemetry.LogRow{}}
	switch {
	case err == nil:
		props["event"] = telemetry.NewEventView(event, issue.FingerprintParts.V)
		neighbors, err := telemetry.EventNeighbors(r, project.ID, fingerprints, event)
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
				props["traceUrl"] = fmt.Sprintf("/orgs/%s/traces/%s?ts=%d", org.Slug, event.TraceID, event.TS.Unix())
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
		// Every event is past the retention: the issue stays, without events.
	default:
		return web.Fail(err)
	}

	members, err := db.Select[Member](r, `
		select u.id, u.name from organization_user ou join users u on u.id = ou.user_id
		where ou.organization_id = ? order by u.name, u.id`, org.ID)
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

	chart := r.URL.Query().Get("chart")
	if _, ok := telemetry.ChartPeriods[chart]; !ok {
		chart = "24h"
	}
	now := date.Now(r)
	props["members"] = members
	props["environments"] = environments
	props["history"] = history
	props["chartPeriod"] = chart
	props["chart"] = inertia.Defer(func(ctx context.Context) ([]telemetry.Point, error) {
		return telemetry.IssueSeries(ctx, project.ID, fingerprints, chart, now)
	})
	props["affectedUsers"] = inertia.Defer(func(ctx context.Context) (int64, error) {
		p := telemetry.ChartPeriods[chart]
		return telemetry.AffectedUsers(ctx, project.ID, fingerprints, now.Add(-time.Duration(p.Count)*p.Step))
	})
	return inertia.Render("issues/Show", props)
}

// eventLogLimit is how many logs of its trace an event's page shows.
const eventLogLimit = 100

// Member is someone an issue can be assigned to.
type Member struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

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

package actions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/jobs"
	"app/models"
)

// CreateProject creates a project in the organization with a slug free in it.
func CreateProject(ctx context.Context, org *models.Organization, name string, platform models.Platform) (models.Project, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Project, error) {
		project := models.Project{OrganizationID: org.ID, Name: name, Platform: platform}
		var err error
		project.Slug, err = freeSlug(ctx,
			`select slug from projects where (slug = ? or slug like ?) and organization_id = ?`, name, org.ID)
		if err != nil {
			return project, err
		}
		if err := model.Create(ctx, &project); err != nil {
			return project, err
		}
		return project, CreateDefaultRule(ctx, &project)
	})
}

// ProjectSettings are the ingestion settings of a project.
type ProjectSettings struct {
	AllowedOrigins        []string
	ErrorsPerMinute       int64
	TransactionsPerMinute int64
	NPlusOneThreshold     int64
}

// UpdateProjectSettings stores the settings, with origins deduplicated and sorted.
func UpdateProjectSettings(ctx context.Context, project *models.Project, settings ProjectSettings) error {
	origins := slices.Clone(settings.AllowedOrigins)
	slices.Sort(origins)
	return model.Update(ctx, project, db.Values{
		"allowed_origins":         models.TextArray(slices.Compact(origins)),
		"errors_per_minute":       settings.ErrorsPerMinute,
		"transactions_per_minute": settings.TransactionsPerMinute,
		// Still read by the phase 1 image after a rollback (docs/architecture.md, "Trace e correzioni").
		"events_per_minute":    settings.ErrorsPerMinute,
		"n_plus_one_threshold": settings.NPlusOneThreshold,
	})
}

// Origin checks that s is an origin as browsers send it (scheme://host[:port],
// no path) and returns it in that form.
func Origin(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", fmt.Errorf("%q is not an origin like https://app.example.com", s)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// CreateKey adds a DSN key to the project.
func CreateKey(ctx context.Context, project *models.Project, label string) (models.ProjectKey, error) {
	key := models.ProjectKey{ProjectID: project.ID, PublicKey: randomHex(16), Label: label}
	return key, model.Create(ctx, &key)
}

// DSN is the address an SDK sends a project's events to with key.
func DSN(ingestURL string, key *models.ProjectKey, projectID int64) (string, error) {
	base, err := url.Parse(ingestURL)
	if err != nil || base.Host == "" {
		return "", fmt.Errorf("RONDA_INGEST_URL is not a URL: %q", ingestURL)
	}
	dsn := *base
	dsn.User = url.User(key.PublicKey)
	dsn.Path = fmt.Sprintf("/%d", projectID)
	return dsn.String(), nil
}

// RevokeKey stops a key from authenticating events.
func RevokeKey(ctx context.Context, key *models.ProjectKey) error {
	if key.RevokedAt != nil {
		return nil
	}
	return model.Update(ctx, key, db.Values{"revoked_at": date.Now(ctx)})
}

// RequestProjectDeletion revokes the project's keys, hides it, and queues
// the deletion of its data (docs/architecture.md, "Cancellazione di un progetto").
func RequestProjectDeletion(ctx context.Context, project *models.Project) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx)
		if _, err := db.Exec(ctx, `update project_keys set revoked_at = ?, updated_at = ?
			where project_id = ? and revoked_at is null`, now, now, project.ID); err != nil {
			return err
		}
		if err := model.Update(ctx, project, db.Values{"deletion_requested_at": now}); err != nil {
			return err
		}
		_, err := queue.Dispatch(ctx, jobs.DeleteProject{ProjectID: project.ID})
		return err
	})
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails: crypto/rand panics instead
	return hex.EncodeToString(b)
}

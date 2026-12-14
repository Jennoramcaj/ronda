package commands

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/models"
	"app/services"
)

// CreateProject creates an organization (if missing), a project (if missing)
// and a new DSN key, and prints the DSN, with the same code as the dashboard.
type CreateProject struct {
	org, owner, project, platform, ingestURL, origins string
}

func (*CreateProject) Name() string { return "ronda:project:create" }
func (*CreateProject) Description() string {
	return "Create an organization, a project and a DSN key"
}

func (p *CreateProject) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.org, "org", "", "Organization `name`, created if missing")
	flags.StringVar(&p.owner, "owner", "", "`Email` of the existing user who owns the organization, when it is created")
	flags.StringVar(&p.project, "project", "", "Project `name`, created in the organization if missing")
	flags.StringVar(&p.platform, "platform", "other", "Project `platform`: "+platformList())
	flags.StringVar(&p.origins, "origins", "", "Comma-separated `origins` allowed to send events from a browser (CORS)")
	flags.StringVar(&p.ingestURL, "ingest-url", "", "Public `URL` of the ingest service (default RONDA_INGEST_URL)")
}

func (p *CreateProject) Run(ctx context.Context, c *console.Console) error {
	if strings.TrimSpace(p.org) == "" || strings.TrimSpace(p.project) == "" {
		return errors.New("--org and --project are required")
	}
	platform := models.Platform(p.platform)
	if !slices.Contains(models.Platforms, platform) {
		return fmt.Errorf("--platform must be one of %s", platformList())
	}
	origins := []string{}
	for o := range strings.SplitSeq(p.origins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			origin, err := actions.Origin(o)
			if err != nil {
				return fmt.Errorf("--origins: %w", err)
			}
			origins = append(origins, origin)
		}
	}
	ingestURL := cmp.Or(p.ingestURL, services.From(ctx).IngestURL)

	var dsn string
	var projectID int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		org, err := p.organization(ctx)
		if err != nil {
			return err
		}
		project, err := model.Query[models.Project]().
			WhereEq("organization_id", org.ID).
			WhereEq("slug", actions.Slug(p.project)).
			WhereNull("deletion_requested_at").
			First(ctx)
		if db.IsNotFound(err) {
			project, err = actions.CreateProject(ctx, &org, p.project, platform)
		}
		if err != nil {
			return err
		}
		settings := actions.ProjectSettings{
			AllowedOrigins:        append(slices.Clone(project.AllowedOrigins), origins...),
			ErrorsPerMinute:       project.ErrorsPerMinute,
			TransactionsPerMinute: project.TransactionsPerMinute,
			LogsPerMinute:         project.LogsPerMinute,
			NPlusOneThreshold:     project.NPlusOneThreshold,
		}
		if err := actions.UpdateProjectSettings(ctx, &project, settings); err != nil {
			return err
		}
		key, err := actions.CreateKey(ctx, &project, "Created by ronda:project:create")
		if err != nil {
			return err
		}
		projectID = project.ID
		dsn, err = actions.DSN(ingestURL, &key, project.ID)
		return err
	})
	if err != nil {
		return err
	}

	c.Successf("Project %d ready.", projectID)
	c.Line(dsn)
	return nil
}

func (p *CreateProject) organization(ctx context.Context) (models.Organization, error) {
	org, err := model.Query[models.Organization]().WhereEq("slug", actions.Slug(p.org)).First(ctx)
	if !db.IsNotFound(err) {
		return org, err
	}
	if p.owner == "" {
		return org, errors.New("--owner is required to create a new organization")
	}
	owner, err := model.Query[models.User]().WhereEq("email", strings.ToLower(p.owner)).First(ctx)
	if db.IsNotFound(err) {
		return org, fmt.Errorf("--owner: no user with email %q", p.owner)
	}
	if err != nil {
		return org, err
	}
	return actions.CreateOrganization(ctx, &owner, p.org)
}

func platformList() string {
	names := make([]string, len(models.Platforms))
	for i, p := range models.Platforms {
		names[i] = string(p)
	}
	return strings.Join(names, ", ")
}

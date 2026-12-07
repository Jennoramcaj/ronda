package commands

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
)

// CreateProject creates an organization (if missing), a project (if missing)
// and a new DSN key, and prints the DSN. It stands in for the UI until phase 1B.
type CreateProject struct {
	org, project, platform, ingestURL, origins string
}

var platforms = []string{"laravel", "javascript", "react-native", "other"}

func (*CreateProject) Name() string { return "ronda:project:create" }
func (*CreateProject) Description() string {
	return "Create an organization, a project and a DSN key"
}

func (p *CreateProject) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.org, "org", "", "Organization `name`, created if missing")
	flags.StringVar(&p.project, "project", "", "Project `name`, created in the organization if missing")
	flags.StringVar(&p.platform, "platform", "other", "Project `platform`: "+strings.Join(platforms, ", "))
	flags.StringVar(&p.origins, "origins", "", "Comma-separated `origins` allowed to send events from a browser (CORS)")
	flags.StringVar(&p.ingestURL, "ingest-url", "http://127.0.0.1:8090", "Public `URL` of the ingest service, used in the DSN")
}

func (p *CreateProject) Run(ctx context.Context, c *console.Console) error {
	orgSlug, projectSlug := slug(p.org), slug(p.project)
	if orgSlug == "" || projectSlug == "" {
		return errors.New("--org and --project are required")
	}
	if !slices.Contains(platforms, p.platform) {
		return fmt.Errorf("--platform must be one of %s", strings.Join(platforms, ", "))
	}
	base, err := url.Parse(p.ingestURL)
	if err != nil || base.Host == "" {
		return fmt.Errorf("--ingest-url: not a URL: %q", p.ingestURL)
	}

	origins := []string{}
	for o := range strings.SplitSeq(p.origins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			u, err := url.Parse(o)
			if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" {
				return fmt.Errorf("--origins: %q is not an origin like https://app.example.com", o)
			}
			origins = append(origins, o)
		}
	}

	key, err := newPublicKey()
	if err != nil {
		return err
	}

	var projectID int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		orgID, err := db.SelectOne[int64](ctx, `
			insert into organizations (name, slug, created_at, updated_at) values (?, ?, now(), now())
			on conflict (slug) do update set updated_at = organizations.updated_at
			returning id`, p.org, orgSlug)
		if err != nil {
			return err
		}
		projectID, err = db.SelectOne[int64](ctx, `
			insert into projects (organization_id, name, slug, platform, allowed_origins, created_at, updated_at)
			values (?, ?, ?, ?, ?, now(), now())
			on conflict (organization_id, slug) do update set
				allowed_origins = array(select distinct unnest(projects.allowed_origins || excluded.allowed_origins)),
				updated_at = projects.updated_at
			returning id`, orgID, p.project, projectSlug, p.platform, origins)
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `
			insert into project_keys (project_id, public_key, label, created_at, updated_at)
			values (?, ?, ?, now(), now())`, projectID, key, "Created by ronda:project:create")
		return err
	})
	if err != nil {
		return err
	}

	dsn := *base
	dsn.User = url.User(key)
	dsn.Path = fmt.Sprintf("/%d", projectID)
	c.Successf("Project %d ready.", projectID)
	c.Line(dsn.String())
	return nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// newPublicKey returns 32 random hex characters.
func newPublicKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

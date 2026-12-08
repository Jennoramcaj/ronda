package models

import (
	"context"
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.laravel.com/db"
)

type Platform string

const (
	Laravel     Platform = "laravel"
	JavaScript  Platform = "javascript"
	ReactNative Platform = "react-native"
	Other       Platform = "other"
)

var Platforms = []Platform{Laravel, JavaScript, ReactNative, Other}

type Project struct {
	ID                  int64      `json:"id"`
	OrganizationID      int64      `json:"-"`
	Name                string     `json:"name"`
	Slug                string     `json:"slug"`
	Platform            Platform   `json:"platform"`
	EventsPerMinute     int64      `json:"events_per_minute" db:",default"`
	AllowedOrigins      Origins    `json:"allowed_origins" db:",default"`
	DeletionRequestedAt *time.Time `json:"-"`
	CreatedAt           time.Time  `json:"-"`
	UpdatedAt           time.Time  `json:"-"`
}

func (Project) RouteKeyName() string { return "slug" }

type ProjectKey struct {
	ID        int64      `json:"id"`
	ProjectID int64      `json:"-"`
	PublicKey string     `json:"public_key"`
	Label     string     `json:"label"`
	RevokedAt *time.Time `json:"revoked_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"-"`
}

// ProjectSummary is a project as the layout shows it.
type ProjectSummary struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Slug     string   `json:"slug"`
	Platform Platform `json:"platform"`
}

// ProjectsOf lists the organization's projects, without those being deleted.
func ProjectsOf(ctx context.Context, organizationID int64) ([]ProjectSummary, error) {
	return db.Select[ProjectSummary](ctx, `
		select id, name, slug, platform from projects
		where organization_id = ? and deletion_requested_at is null order by name, id`, organizationID)
}

// Origins is the text[] of origins a browser may send a project's events from.
type Origins []string

var types = pgtype.NewMap()

func (o *Origins) Scan(src any) error {
	var s []string
	if err := types.SQLScanner(&s).Scan(src); err != nil {
		return fmt.Errorf("allowed_origins: %w", err)
	}
	*o = s
	return nil
}

func (o Origins) Value() (driver.Value, error) {
	codec := pgtype.FlatArray[string](o)
	if o == nil {
		codec = pgtype.FlatArray[string]{}
	}
	buf, err := types.Encode(pgtype.TextArrayOID, pgtype.TextFormatCode, codec, nil)
	return string(buf), err
}

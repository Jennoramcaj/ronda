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
	ID                    int64      `json:"id"`
	OrganizationID        int64      `json:"-"`
	Name                  string     `json:"name"`
	Slug                  string     `json:"slug"`
	Platform              Platform   `json:"platform"`
	ErrorsPerMinute       int64      `json:"errors_per_minute" db:",default"`
	TransactionsPerMinute int64      `json:"transactions_per_minute" db:",default"`
	EventsPerMinute       int64      `json:"-" db:",default"` // errors_per_minute for the phase 1 image, until a release drops it
	AllowedOrigins        TextArray  `json:"allowed_origins" db:",default"`
	NPlusOneThreshold     int64      `json:"n_plus_one_threshold" db:",default"`
	DeletionRequestedAt   *time.Time `json:"-"`
	CreatedAt             time.Time  `json:"-"`
	UpdatedAt             time.Time  `json:"-"`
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
	ID                int64    `json:"id"`
	Name              string   `json:"name"`
	Slug              string   `json:"slug"`
	Platform          Platform `json:"platform"`
	NPlusOneThreshold int64    `json:"-"`
}

// ProjectsOf lists the organization's projects, without those being deleted.
func ProjectsOf(ctx context.Context, organizationID int64) ([]ProjectSummary, error) {
	return db.Select[ProjectSummary](ctx, `
		select id, name, slug, platform, n_plus_one_threshold from projects
		where organization_id = ? and deletion_requested_at is null order by name, id`, organizationID)
}

// TextArray is a Postgres text[], such as a project's allowed origins or an
// alert rule's triggers and environments.
type TextArray []string

var types = pgtype.NewMap()

func (o *TextArray) Scan(src any) error {
	var s []string
	if err := types.SQLScanner(&s).Scan(src); err != nil {
		return fmt.Errorf("text[]: %w", err)
	}
	*o = s
	return nil
}

func (o TextArray) Value() (driver.Value, error) {
	codec := pgtype.FlatArray[string](o)
	if o == nil {
		codec = pgtype.FlatArray[string]{}
	}
	buf, err := types.Encode(pgtype.TextArrayOID, pgtype.TextFormatCode, codec, nil)
	return string(buf), err
}

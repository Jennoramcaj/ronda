package actions

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// CreateOrganization creates an organization owned by owner.
func CreateOrganization(ctx context.Context, owner *models.User, name string) (models.Organization, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Organization, error) {
		org := models.Organization{Name: name}
		var err error
		org.Slug, err = freeSlug(ctx, `select slug from organizations where slug = ? or slug like ?`, name)
		if err != nil {
			return org, err
		}
		if err := model.Create(ctx, &org); err != nil {
			return org, err
		}
		_, err = db.Exec(ctx, `
			insert into organization_user (organization_id, user_id, role, created_at, updated_at)
			values (?, ?, 'owner', now(), now())`, org.ID, owner.ID)
		if err == nil {
			_, err = CreateDefaultChannel(ctx, &org)
		}
		return org, err
	})
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug is the URL form of a name: lowercase letters, digits and dashes.
func Slug(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		s = "untitled"
	}
	return s
}

// freeSlug returns the slug of name, or the slug with the first free numeric
// suffix. query receives the slug and its suffix pattern, then any args.
func freeSlug(ctx context.Context, query string, name string, args ...any) (string, error) {
	base := Slug(name)
	taken, err := db.Select[string](ctx, query, append([]any{base, base + "-%"}, args...)...)
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, s := range taken {
		used[s] = true
	}
	candidate := base
	for i := 2; used[candidate]; i++ {
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return candidate, nil
}

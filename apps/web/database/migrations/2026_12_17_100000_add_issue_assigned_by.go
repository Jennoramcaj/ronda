package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// addIssueAssignedBy records who assigned an issue, for the emails of its
// status changes (docs/architecture.md, "Issue views").
func addIssueAssignedBy(ctx context.Context) error {
	return schema.Alter(ctx, "issues", func(table *schema.Blueprint) {
		table.ForeignID("assigned_by").Nullable().References("users").NullOnDelete()
	})
}

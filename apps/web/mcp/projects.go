package mcp

import (
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/db"

	"app/models"
)

type noInput struct{}

type projectRow struct {
	OrganizationID int64           `db:"organization_id"`
	Name           string          `db:"name"`
	Slug           string          `db:"slug"`
	Platform       models.Platform `db:"platform"`
	Open           int64           `db:"open"`
}

func addProjectTools(server *sdk.Server) {
	addTool(server, &sdk.Tool{
		Name:        "list_projects",
		Description: "Lists the organizations and projects this API key can read, with their platform and open (unresolved) issues, and what the key may do. Start here: other tools name projects as \"org/project\".",
	}, false, func(c *call, _ noInput) (string, error) {
		var b strings.Builder
		permission := "read only"
		if c.access.CanWrite() {
			permission = "read and write (resolve, ignore, reopen and assign issues where your role allows it)"
		}
		fmt.Fprintf(&b, "# Projects of %s\n\nAPI key %q: %s.\n", plain(c.access.User.Name), plain(c.access.Key.Name), permission)
		if len(c.access.Organizations) == 0 {
			b.WriteString("\nThis key reaches no organization: you left them, or it names none you still belong to.\n")
			return b.String(), nil
		}
		ids := make([]int64, len(c.access.Organizations))
		for i, o := range c.access.Organizations {
			ids[i] = o.ID
		}
		rows, err := db.Select[projectRow](c.ctx, `
			select p.organization_id, p.name, p.slug, p.platform,
				(select count(*) from issues i where i.project_id = p.id and i.status = 'unresolved') as open
			from projects p
			where p.organization_id in (?) and p.deletion_requested_at is null
			order by p.name, p.id`, db.In(ids))
		if err != nil {
			return "", err
		}
		for _, o := range c.access.Organizations {
			fmt.Fprintf(&b, "\n## %s (`%s`), your role: %s\n\n", plain(o.Name), o.Slug, o.Role)
			n := 0
			for _, p := range rows {
				if p.OrganizationID != o.ID {
					continue
				}
				n++
				fmt.Fprintf(&b, "- `%s/%s` %s, %s, %d open issues: %s\n", o.Slug, p.Slug, plain(p.Name), p.Platform, p.Open,
					c.link("/orgs/%s/projects/%s", o.Slug, p.Slug))
			}
			if n == 0 {
				b.WriteString("No projects.\n")
			}
		}
		return b.String(), nil
	})
}

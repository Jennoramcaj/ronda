package commands

import (
	"context"
	"errors"
	"flag"
	"strconv"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/actions"
	"app/models"
)

// MergeIssues merges issues of a project from the console, with the same
// code as the dashboard: into the oldest, which it prints.
type MergeIssues struct {
	project int64
	issues  string
}

func (*MergeIssues) Name() string        { return "ronda:issues:merge" }
func (*MergeIssues) Description() string { return "Merge issues of a project into the oldest" }

func (m *MergeIssues) Flags(flags *flag.FlagSet) {
	flags.Int64Var(&m.project, "project", 0, "Project `id`")
	flags.StringVar(&m.issues, "issues", "", "Comma-separated issue `ids`, two or more, all of the project")
}

func (m *MergeIssues) Run(ctx context.Context, c *console.Console) error {
	var ids []int64
	for s := range strings.SplitSeq(m.issues, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return errors.New("--issues: ids separated by commas")
		}
		ids = append(ids, id)
	}
	project, err := model.Query[models.Project]().WhereEq("id", m.project).First(ctx)
	if db.IsNotFound(err) {
		return errors.New("--project: no such project")
	}
	if err != nil {
		return err
	}
	target, err := actions.MergeIssues(ctx, &project, ids, 0)
	if err != nil {
		return err
	}
	c.Line("Merged into issue " + strconv.FormatInt(target.ID, 10) + ".")
	return nil
}

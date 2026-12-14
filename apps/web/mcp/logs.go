package mcp

import (
	"cmp"
	"fmt"
	"net/url"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/date"

	"app/services"
	"app/telemetry"
)

type searchLogsInput struct {
	Project     string   `json:"project" jsonschema:"the project, as org/project"`
	Query       string   `json:"query,omitempty" jsonschema:"text searched in the log bodies"`
	Levels      []string `json:"levels,omitempty" jsonschema:"some of trace, debug, info, warn, error, fatal; all by default"`
	TraceID     string   `json:"trace_id,omitempty" jsonschema:"only the logs of this trace"`
	Environment string   `json:"environment,omitempty" jsonschema:"only this environment"`
	Period      string   `json:"period,omitempty" jsonschema:"1h (the default), 6h or 24h"`
	Limit       int      `json:"limit,omitempty" jsonschema:"logs per page, 1 to 100 (default 50)"`
	Cursor      string   `json:"cursor,omitempty" jsonschema:"the cursor of the next (older) page, from the previous answer"`
}

var logPeriods = []string{"1h", "6h", "24h"}

const maxAttributes = 500

func addLogTools(server *sdk.Server) {
	addTool(server, &sdk.Tool{
		Name: "search_logs",
		Description: "Searches a project's structured logs, newest first, over at most the last 24 hours: by text, levels, trace id and environment, up to 100 a page with a cursor. A text search may time out after 5 seconds: narrow it then." +
			untrusted,
	}, false, searchLogs)
}

func searchLogs(c *call, in searchLogsInput) (string, error) {
	s, err := c.project(in.Project)
	if err != nil {
		return "", err
	}
	period := cmp.Or(in.Period, "1h")
	if err := oneOf("period", period, logPeriods); err != nil {
		return "", err
	}
	for _, l := range in.Levels {
		if err := oneOf("each level", l, telemetry.LogLevels); err != nil {
			return "", err
		}
	}
	limit := cmp.Or(in.Limit, telemetry.LogPageSize)
	if limit < 1 || limit > telemetry.MaxLogPage {
		return "", failf("limit must be between 1 and %d.", telemetry.MaxLogPage)
	}
	f := telemetry.LogFilter{
		Environment: in.Environment, Period: period, Level: strings.Join(in.Levels, ","), Query: in.Query,
		Trace: in.TraceID, Limit: limit,
	}
	if in.Cursor != "" {
		f.BeforeTS, f.BeforeID, _ = strings.Cut(in.Cursor, "|")
	}
	f = f.Normalize()
	if in.Cursor != "" && f.BeforeTS == "" {
		return "", failf("The cursor is not one this tool gave: start again without it.")
	}
	if in.TraceID != "" && f.Trace == "" {
		return "", failf("trace_id must be 32 hex characters.")
	}
	if len(in.Query) > 200 {
		return "", failf("query must be at most 200 characters.")
	}

	// A text search may read the whole period: a bounded number run at once,
	// as in the dashboard (docs/security-review.md, data 3).
	if f.Query != "" {
		release, ok := services.From(c.ctx).LogSearches.Acquire(c.access.User.ID)
		if !ok {
			return "", limitedf("Too many log searches running: try again in a few seconds.")
		}
		defer release()
	}
	page, err := telemetry.SearchLogs(c.ctx, s.Project.ID, f, telemetry.NewRange(period, date.Now(c.ctx)))
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Logs of %s, last %s, newest first", s.name(), period)
	if f.Query != "" {
		fmt.Fprintf(&b, ", matching %s", sdkText(f.Query))
	}
	if f.Level != "" {
		fmt.Fprintf(&b, ", levels %s", f.Level)
	}
	if f.Trace != "" {
		fmt.Fprintf(&b, ", trace %s", f.Trace)
	}
	if f.Environment != "" {
		fmt.Fprintf(&b, ", environment %s", sdkText(f.Environment))
	}
	q := url.Values{"period": {period}}
	for k, v := range map[string]string{"query": f.Query, "level": f.Level, "trace": f.Trace, "environment": f.Environment} {
		if v != "" {
			q.Set(k, v)
		}
	}
	fmt.Fprintf(&b, "\n\nDashboard: %s\n\n", c.link("%s/logs?%s", s.path(), q.Encode()))
	if len(page.Logs) == 0 {
		b.WriteString("No logs.\n")
	}
	for _, l := range page.Logs {
		writeLog(&b, l)
	}
	if page.Older {
		last := page.Logs[len(page.Logs)-1]
		fmt.Fprintf(&b, "\nOlder logs: call search_logs again with cursor %q.\n", last.TS.UTC().Format(time.RFC3339Nano)+"|"+last.ID)
	}
	return b.String(), nil
}

// writeLog writes a log on one line: time, level, body, trace and
// attributes, delimited.
func writeLog(b *strings.Builder, l telemetry.LogRow) {
	fmt.Fprintf(b, "- %s %s %s", l.TS.UTC().Format("2006-01-02 15:04:05.000"), sdkText(l.Level), sdkText(clip(l.Body, 2<<10)))
	if l.TraceID != "" {
		fmt.Fprintf(b, " · trace %s", l.TraceID)
	}
	if a := string(l.Attributes); a != "" && a != "{}" && a != "null" {
		fmt.Fprintf(b, " · attributes %s", sdkText(clip(a, maxAttributes)))
	}
	b.WriteString("\n")
}

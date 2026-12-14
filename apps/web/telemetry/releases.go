package telemetry

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
)

// Release health over a range, from session_stats (docs/architecture.md,
// "Release health"). Errored sessions are the distinct sessions with errors
// minus the crashed, abnormal and unhandled ones, plus the SDK's own groups.
const (
	sessionTotals = `coalesce(sum(started), 0) as started, coalesce(sum(exited), 0) as exited,
		coalesce(sum(crashed), 0) as crashed, coalesce(sum(abnormal), 0) as abnormal, coalesce(sum(unhandled), 0) as unhandled,
		greatest(coalesce(distinct_count(rollup(errored_sessions)), 0) - coalesce(sum(terminal_updates), 0), 0)
			+ coalesce(sum(errored_groups), 0) as errored,
		coalesce(distinct_count(rollup(users)), 0) as users, coalesce(distinct_count(rollup(crashed_users)), 0) as crashed_users`
	crashFree = `1 - crashed::float / nullif(started, 0) as crash_free_sessions,
		1 - crashed_users::float / nullif(users, 0) as crash_free_users`
)

// SessionStats are the sessions of a release, or of a chart bucket.
type SessionStats struct {
	Started           int64    `json:"started"`
	Exited            int64    `json:"exited"`
	Errored           int64    `json:"errored"`
	Crashed           int64    `json:"crashed"`
	Abnormal          int64    `json:"abnormal"`
	Unhandled         int64    `json:"unhandled"`
	Users             int64    `json:"users"`
	CrashedUsers      int64    `json:"crashed_users" db:"crashed_users"`
	CrashFreeSessions *float64 `json:"crash_free_sessions" db:"crash_free_sessions"`
	CrashFreeUsers    *float64 `json:"crash_free_users" db:"crash_free_users"`
}

// ReleaseRow is a release of the list: its sessions in the range, their
// share of the project's (adoption), when the release was first and last
// seen (sessions and issues) and the issues born in it.
type ReleaseRow struct {
	Release   string     `json:"release"`
	FirstSeen *time.Time `json:"first_seen" db:"first_seen"`
	LastSeen  *time.Time `json:"last_seen" db:"last_seen"`
	Adoption  *float64   `json:"adoption"`
	NewIssues int64      `json:"new_issues" db:"new_issues"`
	SessionStats
}

var releaseSorts = map[string]string{
	"last_seen":  "last_seen desc nulls last",
	"first_seen": "first_seen desc nulls last",
	"sessions":   "started desc",
	"adoption":   "adoption desc nulls last",
	"crash_free": "crash_free_sessions asc nulls last",
	"users":      "crash_free_users asc nulls last",
	"issues":     "new_issues desc",
	"release":    "release asc",
}

// ReleaseSorts are the orders of the release list.
var ReleaseSorts = keys(releaseSorts)

// Releases lists a project's releases with sessions in the range, or with
// an issue born in them, at most 100. A release seen only through issues has
// no session measures.
func Releases(ctx context.Context, projectID int64, environment, query string, r Range, sort string) ([]ReleaseRow, error) {
	filter, args := r.within("bucket", projectID, environment)
	q, qi, qargs := "", "", []any{}
	if query != "" {
		q, qi = ` and release ilike ?`, ` and first_release ilike ?`
		qargs = append(qargs, "%"+escapeLike(query)+"%")
	}
	return db.Select[ReleaseRow](ctx, `
		with s as (
			select release, `+sessionTotals+`
			from `+r.totals("session_stats")+` where`+filter+q+`
			group by release
		),
		issues_born as (
			select first_release as release, count(*) as new_issues, min(first_seen) as first_seen, max(last_seen) as last_seen
			from issues where project_id = ? and first_release is not null`+qi+`
			group by first_release
		),
		seen as (
			select release, min(bucket) as first_seen, max(bucket) + interval '1 day' as last_seen
			from aggregates.session_stats_1d where project_id = ?`+q+`
			group by release
		),
		releases as (
			select release from s union
			select release from issues_born where last_seen >= ?
		)
		select r.release,
			least(seen.first_seen, i.first_seen) as first_seen,
			least(greatest(seen.last_seen, i.last_seen), ?::timestamptz) as last_seen,
			coalesce(s.started, 0)::float / nullif((select sum(started) from s), 0) as adoption,
			coalesce(i.new_issues, 0) as new_issues,
			coalesce(s.started, 0) as started, coalesce(s.exited, 0) as exited, coalesce(s.errored, 0) as errored,
			coalesce(s.crashed, 0) as crashed, coalesce(s.abnormal, 0) as abnormal, coalesce(s.unhandled, 0) as unhandled,
			coalesce(s.users, 0) as users, coalesce(s.crashed_users, 0) as crashed_users,
			1 - s.crashed::float / nullif(s.started, 0) as crash_free_sessions,
			1 - s.crashed_users::float / nullif(s.users, 0) as crash_free_users
		from releases r
		left join s using (release) left join issues_born i using (release) left join seen using (release)
		order by `+orderBy(releaseSorts, sort, "last_seen")+`, r.release limit 100`,
		slices.Concat(args, qargs, []any{projectID}, qargs, []any{projectID}, qargs, []any{r.Start, r.End})...)
}

// ReleaseStats totals the sessions of one release over the range.
func ReleaseStats(ctx context.Context, projectID int64, environment string, r Range, release string) (SessionStats, error) {
	filter, args := r.within("bucket", projectID, environment)
	return db.SelectOne[SessionStats](ctx, `
		select *, `+crashFree+` from (
			select `+sessionTotals+`
			from `+r.totals("session_stats")+` where`+filter+` and release = ?
		) s`, append(args, release)...)
}

// SessionPoint is a chart bucket of a release's sessions.
type SessionPoint struct {
	T time.Time `json:"t"`
	SessionStats
}

// ReleaseSeries charts the sessions of one release.
func ReleaseSeries(ctx context.Context, projectID int64, environment string, r Range, release string) ([]SessionPoint, error) {
	filter, args := r.within("bucket", projectID, environment)
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[SessionPoint](ctx, `
		select *, `+crashFree+` from (
			select `+bucket+` as t, `+sessionTotals+`
			from `+r.series("session_stats")+` where`+filter+` and release = ?
			group by 1
		) s`, slices.Concat(bargs, args, []any{release})...)
	if err != nil {
		return nil, err
	}
	return fillBuckets(r, rows, func(p *SessionPoint) *time.Time { return &p.T }), nil
}

// ReleaseIssue is an issue born in a release, or that regressed in it.
type ReleaseIssue struct {
	IssueID   int64      `json:"issue_id" db:"issue_id"`
	Title     string     `json:"title"`
	Level     string     `json:"level"`
	Status    string     `json:"status"`
	TimesSeen int64      `json:"times_seen" db:"times_seen"`
	FirstSeen time.Time  `json:"first_seen" db:"first_seen"`
	Regressed *time.Time `json:"regressed_at" db:"regressed_at"`
}

// ReleaseIssues are the issues born in a release and those that regressed
// in it (their last release, with a regression), 50 of each, newest first.
func ReleaseIssues(ctx context.Context, projectID int64, release string) (born, regressed []ReleaseIssue, err error) {
	const columns = `id as issue_id, title, level, status, times_seen, first_seen, regressed_at`
	if born, err = db.Select[ReleaseIssue](ctx, `select `+columns+` from issues
		where project_id = ? and first_release = ? order by first_seen desc, id desc limit 50`, projectID, release); err != nil {
		return nil, nil, err
	}
	regressed, err = db.Select[ReleaseIssue](ctx, `select `+columns+` from issues
		where project_id = ? and last_release = ? and regressed_at is not null
		order by regressed_at desc, id desc limit 50`, projectID, release)
	return born, regressed, err
}

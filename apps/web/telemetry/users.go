package telemetry

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
)

// The users of a project are the signed-in users the SDK reports in the
// user context of transactions and events (sentry-laravel sends it with
// send_default_pii): a user is its id. Name and email come from the SDK, as
// text, cut to 200 characters. These read the raw rows: the aggregates have
// no user.

// hasUser is the condition of the rows of a signed-in user; the jsonb ?
// operator can't be used, as ? is a placeholder.
const hasUser = `"user"->>'id' is not null`

// UserRow is a user with its requests and exceptions over a range.
type UserRow struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Requests   float64   `json:"requests"`
	Exceptions int64     `json:"exceptions"`
	LastSeen   time.Time `json:"last_seen" db:"last_seen"`
}

var userSorts = map[string]string{
	"requests":   "requests desc",
	"exceptions": "exceptions desc",
	"last_seen":  "last_seen desc",
}

// UserSorts are the orders of the users list.
var UserSorts = keys(userSorts)

// Users lists the users of a project with requests or exceptions in the
// range, whose id, name or email contain query, at most limit. With
// withExceptions, only the users with exceptions.
func Users(ctx context.Context, projectID int64, environment, query string, r Range, sort string, limit int, withExceptions bool) ([]UserRow, error) {
	filter, args := r.within("ts", projectID, environment)
	who := `left("user"->>'id', 200) as id, left(max(coalesce("user"->>'name', "user"->>'username', '')), 200) as name,
		left(max(coalesce("user"->>'email', '')), 200) as email`
	where := ""
	var qargs []any
	if query != "" {
		where = ` where id ilike ? or name ilike ? or email ilike ?`
		like := "%" + escapeLike(query) + "%"
		qargs = []any{like, like, like}
	}
	join := "full join"
	if withExceptions {
		join = "right join"
	}
	var rows []UserRow
	err := ReadOnly(ctx, RawReadTimeout, func(ctx context.Context) (err error) {
		rows, err = db.Select[UserRow](ctx, `
		select * from (
			select coalesce(r.id, e.id) as id, coalesce(nullif(r.name, ''), e.name, '') as name,
				coalesce(nullif(r.email, ''), e.email, '') as email, coalesce(r.requests, 0) as requests,
				coalesce(e.exceptions, 0) as exceptions, greatest(r.last_seen, e.last_seen) as last_seen
			from (
				select `+who+`, sum(1 / sample_rate) as requests, max(ts) as last_seen
				from transactions where`+filter+` and `+isRequest+` and `+hasUser+`
				group by 1
			) r
			`+join+` (
				select `+who+`, count(*) as exceptions, max(ts) as last_seen
				from events where`+filter+` and `+hasUser+`
				group by 1
			) e on e.id = r.id
		) u`+where+`
		order by `+orderBy(userSorts, sort, "requests")+`, id limit ?`, slices.Concat(args, args, qargs, []any{limit})...)
		return err
	})
	return rows, err
}

// RawReadTimeout bounds the reads of the users views, which read the raw
// transactions of the period: a member can't hold the shared database with
// them (docs/security-review.md, data 4). Past it, ErrTimeout.
var RawReadTimeout = 10 * time.Second

// UserPoint is one chart bucket of the users of a project: the distinct
// signed-in users, and the requests of signed-in users and of guests.
type UserPoint struct {
	T             time.Time `json:"t"`
	Users         int64     `json:"users"`
	Authenticated float64   `json:"authenticated"`
	Guests        float64   `json:"guests"`
}

// UserActivity charts the users of a project over a range, and counts its
// distinct signed-in users.
// ponytail: counts every request of the range in the raw rows; an aggregate
// of requests with and without a user when a range holds millions.
func UserActivity(ctx context.Context, projectID int64, environment string, r Range) ([]UserPoint, int64, error) {
	filter, args := r.within("ts", projectID, environment)
	bucket, bargs := r.bucketOf("ts")
	var rows []UserPoint
	var total int64
	err := ReadOnly(ctx, RawReadTimeout, func(ctx context.Context) (err error) {
		rows, err = db.Select[UserPoint](ctx, `
			select `+bucket+` as t, count(distinct "user"->>'id') as users,
				coalesce(sum(1 / sample_rate) filter (where `+hasUser+`), 0) as authenticated,
				coalesce(sum(1 / sample_rate) filter (where not (`+hasUser+`)), 0) as guests
			from transactions where`+filter+` and `+isRequest+`
			group by 1`, append(bargs, args...)...)
		if err != nil {
			return err
		}
		total, err = db.SelectOne[int64](ctx, `
			select count(distinct "user"->>'id') from transactions where`+filter+` and `+isRequest+` and `+hasUser, args...)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return fillBuckets(r, rows, func(p *UserPoint) *time.Time { return &p.T }), total, nil
}

// TopIssue is an issue with events in a range.
type TopIssue struct {
	IssueID  int64     `json:"issue_id"`
	Title    string    `json:"title"`
	Level    string    `json:"level"`
	Events   int64     `json:"events"`
	Users    int64     `json:"users"`
	LastSeen time.Time `json:"last_seen"`
}

// TopIssues are the issues of a project with the most events in the range.
func TopIssues(ctx context.Context, projectID int64, environment string, r Range, limit int) ([]TopIssue, error) {
	filter, args := r.within("ts", projectID, environment)
	return db.Select[TopIssue](ctx, `
		select i.id as issue_id, i.title, i.level, e.events, e.users, e.last_seen
		from (
			select `+issueOfEvent+` as issue_id, count(*) as events, count(distinct e."user"->>'id') as users, max(e.ts) as last_seen
			from events e`+eventIssue+`
			where`+prefixedFilter("e", filter)+`
			group by 1
		) e
		join issues i on i.project_id = ? and i.id = e.issue_id
		order by e.events desc, i.id limit ?`, append(args, projectID, limit)...)
}

// JobsTotal are the queued jobs of a project over a range, or one chart
// bucket of them: first attempts, every attempt, the failed ones, and the
// durations of the attempts (docs/architecture.md, "Jobs, monitors and logs").
type JobsTotal struct {
	T        time.Time `json:"t"`
	Jobs     float64   `json:"jobs"`
	Attempts float64   `json:"attempts"`
	Failed   float64   `json:"failed"`
	Avg      *float64  `json:"avg"`
	P95      *float64  `json:"p95" db:"p95"`
}

const jobsOverviewMeasures = `sum(jobs) as jobs, sum(attempts) as attempts, sum(failed_attempts) as failed,
	sum(duration_sum * attempts / count) / nullif(sum(attempts), 0) as avg,
	approx_percentile(0.95, rollup(durations)) as p95`

// JobsOverview totals the jobs of a project over a range and charts them.
func JobsOverview(ctx context.Context, projectID int64, environment string, r Range) (JobsTotal, []JobsTotal, error) {
	filter, args := r.within("bucket", projectID, environment)
	total, err := db.SelectOne[JobsTotal](ctx, `
		select coalesce(sum(jobs), 0) as jobs, coalesce(sum(attempts), 0) as attempts, coalesce(sum(failed_attempts), 0) as failed,
			sum(duration_sum * attempts / count) / nullif(sum(attempts), 0) as avg,
			approx_percentile(0.95, rollup(durations)) as p95
		from `+r.totals("job_stats")+` where`+filter, args...)
	if err != nil {
		return JobsTotal{}, nil, err
	}
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[JobsTotal](ctx, `
		select `+bucket+` as t, `+jobsOverviewMeasures+`
		from `+r.series("job_stats")+` where`+filter+`
		group by 1`, append(bargs, args...)...)
	if err != nil {
		return JobsTotal{}, nil, err
	}
	return total, fillBuckets(r, rows, func(p *JobsTotal) *time.Time { return &p.T }), nil
}

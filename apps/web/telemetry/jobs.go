package telemetry

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
)

// A job is a queue.process transaction per attempt (docs/architecture.md,
// "Job, monitor e log"); the views read job_stats for the measures and the raw
// attempts, by message_id, for the outcome of each job.
const isJob = `op = 'queue.process'`

// Job names a job of the views: its class and queue ("" without one).
type Job struct {
	Name  string `json:"name"`
	Queue string `json:"queue"`
}

// JobRow is a job class on a queue over a range. Jobs are first attempts and
// Attempts all of them, weighted by their sample rate; Latency is the average
// time a first attempt waited in the queue.
type JobRow struct {
	Job
	Jobs           float64  `json:"jobs"`
	Attempts       float64  `json:"attempts"`
	FailedAttempts float64  `json:"failed_attempts"`
	FailureRate    float64  `json:"failure_rate"`
	P50            *float64 `json:"p50" db:"p50"`
	P95            *float64 `json:"p95" db:"p95"`
	P99            *float64 `json:"p99" db:"p99"`
	Latency        *float64 `json:"latency"`
}

var jobSorts = map[string]string{
	"jobs":     "jobs desc",
	"attempts": "attempts desc",
	"failed":   "failure_rate desc",
	"p50":      "p50 desc nulls last",
	"p95":      "p95 desc nulls last",
	"latency":  "latency desc nulls last",
	"name":     "name asc",
	"queue":    "queue asc",
}

// JobSorts are the orders of the job list.
var JobSorts = keys(jobSorts)

const jobMeasures = `jobs, attempts, failed_attempts, coalesce(failed_attempts / nullif(attempts, 0), 0) as failure_rate,
	` + percentiles + `, latency_sum / nullif(latency_count, 0) as latency`

const jobTotals = `coalesce(sum(jobs), 0) as jobs, coalesce(sum(attempts), 0) as attempts,
	coalesce(sum(failed_attempts), 0) as failed_attempts, rollup(durations) as sketch,
	sum(latency_sum) as latency_sum, sum(latency_count) as latency_count`

// Jobs lists the job classes of a project whose name or queue contains query,
// most jobs first, at most 100.
func Jobs(ctx context.Context, projectID int64, environment, query string, r Range, sort string) ([]JobRow, error) {
	filter, args := r.within("bucket", projectID, environment)
	if query != "" {
		filter += ` and name || ' ' || coalesce(queue, '') ilike ?`
		args = append(args, "%"+escapeLike(query)+"%")
	}
	return db.Select[JobRow](ctx, `
		select name, queue, `+jobMeasures+` from (
			select name, coalesce(queue, '') as queue, `+jobTotals+`
			from `+r.totals("job_stats")+` where`+filter+`
			group by 1, 2
		) s
		order by `+orderBy(jobSorts, sort, "jobs")+`, name, queue limit 100`, args...)
}

// JobStats totals one job class on its queue.
func JobStats(ctx context.Context, projectID int64, environment string, r Range, job Job) (JobRow, error) {
	filter, args := r.within("bucket", projectID, environment)
	row, err := db.SelectOne[JobRow](ctx, `
		select ?::text as name, ?::text as queue, `+jobMeasures+` from (
			select `+jobTotals+`
			from `+r.totals("job_stats")+` where`+filter+` and name = ? and coalesce(queue, '') = ?
		) s`, slices.Concat([]any{job.Name, job.Queue}, args, []any{job.Name, job.Queue})...)
	return row, err
}

// JobPoint is a chart bucket of a job: throughput, failures, duration and
// time waited in the queue.
type JobPoint struct {
	T              time.Time `json:"t"`
	Jobs           float64   `json:"jobs"`
	Attempts       float64   `json:"attempts"`
	FailedAttempts float64   `json:"failed_attempts" db:"failed_attempts"`
	P50            *float64  `json:"p50" db:"p50"`
	P95            *float64  `json:"p95" db:"p95"`
	Latency        *float64  `json:"latency"`
}

// JobSeries charts one job class on its queue.
func JobSeries(ctx context.Context, projectID int64, environment string, r Range, job Job) ([]JobPoint, error) {
	filter, args := r.within("bucket", projectID, environment)
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[JobPoint](ctx, `
		select t, jobs, attempts, failed_attempts, approx_percentile(0.5, sketch) as p50,
			approx_percentile(0.95, sketch) as p95, latency_sum / nullif(latency_count, 0) as latency from (
			select `+bucket+` as t, `+jobTotals+`
			from `+r.series("job_stats")+` where`+filter+` and name = ? and coalesce(queue, '') = ?
			group by 1
		) s`, slices.Concat(bargs, args, []any{job.Name, job.Queue})...)
	if err != nil {
		return nil, err
	}
	return fillBuckets(r, rows, func(p *JobPoint) *time.Time { return &p.T }), nil
}

// Outcomes of an attempt and of a job. A released attempt ended ok and was
// followed by another one; an attempt not reported is a retry_count missing
// between two known ones, a worker killed by a timeout or a crash. Missing
// attempts before the first known one are counted apart (EarlierNotFound):
// before the retention, or never reported, there is no telling.
const (
	OutcomeOK          = "ok"
	OutcomeFailed      = "failed"
	OutcomeReleased    = "released"
	OutcomeNotReported = "not_reported"
)

// RecentJob is a job, by message_id, with its attempts in order.
type RecentJob struct {
	MessageID   string    `json:"message_id"`
	Started     time.Time `json:"started"`
	Outcome     string    `json:"outcome"`
	Environment string    `json:"environment"`
	// EarlierNotFound is how many attempts before the first known one are in
	// no stored row: older than the retention, or never reported.
	EarlierNotFound int          `json:"earlier_not_found"`
	Attempts        []JobAttempt `json:"attempts"`
}

// JobAttempt is one attempt of a job. One not reported has only its number.
type JobAttempt struct {
	RetryCount int            `json:"retry_count" db:"retry_count"`
	Outcome    string         `json:"outcome"`
	TS         *time.Time     `json:"ts"`
	DurationMS *float64       `json:"duration_ms" db:"duration_ms"`
	TraceID    string         `json:"trace_id" db:"trace_id"`
	Issues     []AttemptIssue `json:"issues"`
}

// AttemptIssue is an issue with an event in the trace of an attempt.
type AttemptIssue struct {
	TraceID string `json:"-" db:"trace_id"`
	IssueID int64  `json:"issue_id" db:"issue_id"`
	Title   string `json:"title"`
	Level   string `json:"level"`
}

// recentJobsWindow is how far back the recent jobs of a job class are found:
// the raw rows of a day are never compressed (a chunk is compressed once it
// is wholly older than a day). Their earlier attempts, for the jobs whose
// first attempt in the window isn't the first, are looked for by message_id
// back to the retention (transactionRetention): compressed batches are
// skipped by their sparse index on message_id, 70-90 ms for 50 jobs over
// 4.5 days of 1.5 million compressed attempts (docs/architecture.md,
// "Viste della 3B").
const (
	recentJobsWindow     = 24 * time.Hour
	transactionRetention = 30 * 24 * time.Hour
)

type attemptRow struct {
	MessageID   string    `db:"message_id"`
	TS          time.Time `db:"ts"`
	RetryCount  int       `db:"retry_count"`
	Status      string    `db:"status"`
	DurationMS  float64   `db:"duration_ms"`
	TraceID     string    `db:"trace_id"`
	Environment string    `db:"environment"`
}

// RecentJobs are the last 50 jobs of a class on its queue, from the raw
// attempts of the last day of the range, each attempt with the issues of its
// trace: a job's errors are found by the trace ids of its attempts.
func RecentJobs(ctx context.Context, projectID int64, environment string, r Range, job Job) ([]RecentJob, error) {
	window := Range{Start: r.Start, End: r.End}
	if window.Start.Before(r.End.Add(-recentJobsWindow)) {
		window.Start = r.End.Add(-recentJobsWindow)
	}
	filter, args := window.within("ts", projectID, environment)
	tfilter, targs := window.within("t.ts", projectID, environment)
	rows, err := db.Select[attemptRow](ctx, `
		with recent as (
			select message_id, max(ts) as last from transactions
			where`+filter+` and `+isJob+` and name = ? and coalesce(queue, '') = ? and message_id is not null
			group by message_id order by last desc limit 50
		)
		select t.message_id, t.ts, coalesce(t.retry_count, 0) as retry_count, coalesce(t.status, '') as status,
			t.duration_ms, replace(t.trace_id::text, '-', '') as trace_id, coalesce(t.environment, '') as environment
		from transactions t join recent using (message_id)
		where`+tfilter+` and `+isJob+`
		order by recent.last desc, t.message_id, retry_count, t.ts`,
		slices.Concat(args, []any{job.Name, job.Queue}, targs)...)
	if err != nil {
		return nil, err
	}
	if rows, err = withEarlierAttempts(ctx, projectID, environment, Range{Start: r.End.Add(-transactionRetention), End: window.Start}, rows); err != nil {
		return nil, err
	}
	jobs := buildJobs(rows)
	from := window.Start
	for _, row := range rows {
		if row.TS.Before(from) {
			from = row.TS
		}
	}

	var traces []string
	for _, j := range jobs {
		for _, a := range j.Attempts {
			if a.TraceID != "" {
				traces = append(traces, a.TraceID)
			}
		}
	}
	if len(traces) == 0 {
		return jobs, nil
	}
	issues, err := db.Select[AttemptIssue](ctx, `
		select distinct replace(e.trace_id::text, '-', '') as trace_id, i.id as issue_id, i.title, i.level
		from events e join issues i on i.project_id = e.project_id and i.fingerprint = e.fingerprint
		where e.project_id = ? and e.ts >= ? and e.ts < ? and e.trace_id in (?)
		order by 2`, projectID, from, window.End, db.In(traces))
	if err != nil {
		return nil, err
	}
	byTrace := map[string][]AttemptIssue{}
	for _, i := range issues {
		byTrace[i.TraceID] = append(byTrace[i.TraceID], i)
	}
	for _, j := range jobs {
		for k := range j.Attempts {
			if is := byTrace[j.Attempts[k].TraceID]; is != nil {
				j.Attempts[k].Issues = is
			}
		}
	}
	return jobs, nil
}

// withEarlierAttempts adds to rows, ordered by job then retry_count, the
// attempts in before of the jobs whose first attempt in rows isn't their first.
func withEarlierAttempts(ctx context.Context, projectID int64, environment string, before Range, rows []attemptRow) ([]attemptRow, error) {
	var partial []string
	for i, row := range rows {
		if (i == 0 || rows[i-1].MessageID != row.MessageID) && row.RetryCount > 0 {
			partial = append(partial, row.MessageID)
		}
	}
	if len(partial) == 0 {
		return rows, nil
	}
	filter, args := before.within("ts", projectID, environment)
	earlier, err := db.Select[attemptRow](ctx, `
		select message_id, ts, coalesce(retry_count, 0) as retry_count, coalesce(status, '') as status,
			duration_ms, replace(trace_id::text, '-', '') as trace_id, coalesce(environment, '') as environment
		from transactions
		where`+filter+` and `+isJob+` and message_id in (?)
		order by message_id, retry_count, ts`, append(args, db.In(partial))...)
	if err != nil || len(earlier) == 0 {
		return rows, err
	}
	byJob := map[string][]attemptRow{}
	for _, row := range earlier {
		byJob[row.MessageID] = append(byJob[row.MessageID], row)
	}
	out := make([]attemptRow, 0, len(rows)+len(earlier))
	for i, row := range rows {
		if i == 0 || rows[i-1].MessageID != row.MessageID {
			out = append(out, byJob[row.MessageID]...)
		}
		out = append(out, row)
	}
	return out, nil
}

// buildJobs groups attempts, ordered by job then retry_count, into jobs with
// the outcome of each attempt and the job's: the outcome of its last known
// attempt.
func buildJobs(rows []attemptRow) []RecentJob {
	var jobs []RecentJob
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && rows[j].MessageID == rows[i].MessageID {
			j++
		}
		job := RecentJob{MessageID: rows[i].MessageID, Started: rows[i].TS, Environment: rows[i].Environment, Attempts: []JobAttempt{},
			EarlierNotFound: rows[i].RetryCount}
		next, last := rows[i].RetryCount, -1 // the next retry_count, the last reported attempt
		for _, a := range rows[i:j] {
			if last >= 0 && job.Attempts[last].Outcome == OutcomeOK {
				job.Attempts[last].Outcome = OutcomeReleased
			}
			for ; next < a.RetryCount; next++ {
				job.Attempts = append(job.Attempts, JobAttempt{RetryCount: next, Outcome: OutcomeNotReported, Issues: []AttemptIssue{}})
			}
			next, last = a.RetryCount+1, len(job.Attempts)
			outcome := OutcomeOK
			if a.Status != "" && a.Status != "ok" {
				outcome = OutcomeFailed
			}
			ts, d := a.TS, a.DurationMS
			job.Attempts = append(job.Attempts, JobAttempt{RetryCount: a.RetryCount, Outcome: outcome, TS: &ts,
				DurationMS: &d, TraceID: a.TraceID, Issues: []AttemptIssue{}})
			job.Outcome = outcome
			if a.TS.Before(job.Started) {
				job.Started = a.TS
			}
		}
		jobs = append(jobs, job)
		i = j
	}
	return jobs
}

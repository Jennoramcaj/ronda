package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_07_100000_create_ronda_ingest_role", Run: createRondaIngestRole},
	{Name: "2026_12_07_100001_create_organizations_and_projects_tables", Run: createOrganizationsAndProjectsTables},
	{Name: "2026_12_07_100002_create_issues_tables", Run: createIssuesTables},
	{Name: "2026_12_07_100003_create_telemetry_tables", Run: createTelemetryTables},
	{Name: "2026_12_08_100000_add_account_tables", Run: addAccountTables},
	{Name: "2026_12_09_100000_add_issue_views_tables", Run: addIssueViewsTables},
	{Name: "2026_12_10_100000_add_alert_tables", Run: addAlertTables},
	{Name: "2026_12_11_100000_add_trace_tables", Run: addTraceTables},
	{Name: "2026_12_11_100001_add_trace_aggregates", Run: addTraceAggregates, NoTransaction: true},
	{Name: "2026_12_11_100002_compress_trace_aggregates", Run: compressTraceAggregates, NoTransaction: true},
	{Name: "2026_12_12_100000_add_query_repeats", Run: addQueryRepeats},
	{Name: "2026_12_12_100001_recreate_transaction_aggregates", Run: recreateTransactionAggregates, NoTransaction: true},
	{Name: "2026_12_12_100002_add_daily_aggregates", Run: addDailyAggregates, NoTransaction: true},
	{Name: "2026_12_13_100000_add_category_rate_limits", Run: addCategoryRateLimits},
	{Name: "2026_12_13_100001_recreate_span_aggregates", Run: recreateSpanAggregates, NoTransaction: true},
	{Name: "2026_12_13_100002_add_event_transaction", Run: addEventTransaction},
	{Name: "2026_12_14_100000_add_job_columns", Run: addJobColumns},
	{Name: "2026_12_14_100001_add_job_aggregates", Run: addJobAggregates, NoTransaction: true},
	{Name: "2026_12_14_100002_add_monitor_tables", Run: addMonitorTables},
	{Name: "2026_12_14_100003_add_logs", Run: addLogs},
	{Name: "2026_12_14_100004_add_log_aggregates", Run: addLogAggregates, NoTransaction: true},
	{Name: "2026_12_14_100005_add_monitor_alert_triggers", Run: addMonitorAlertTriggers},
	{Name: "2026_12_14_100006_add_transaction_user_index", Run: addTransactionUserIndex},
	{Name: "2026_12_15_100000_add_session_updates", Run: addSessionUpdates},
	{Name: "2026_12_15_100001_add_session_aggregates", Run: addSessionAggregates, NoTransaction: true},
}

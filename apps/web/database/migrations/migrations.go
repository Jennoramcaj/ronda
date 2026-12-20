package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_16_100000_create_account_tables", Run: createAccountTables},
	{Name: "2026_12_16_100001_create_project_tables", Run: createProjectTables},
	{Name: "2026_12_16_100002_create_issue_tables", Run: createIssueTables},
	{Name: "2026_12_16_100003_create_alert_tables", Run: createAlertTables},
	{Name: "2026_12_16_100004_create_error_telemetry_tables", Run: createErrorTelemetryTables},
	{Name: "2026_12_16_100005_create_trace_tables", Run: createTraceTables},
	{Name: "2026_12_16_100006_create_trace_aggregates", Run: createTraceAggregates, NoTransaction: true},
	{Name: "2026_12_16_100007_create_monitor_tables", Run: createMonitorTables},
	{Name: "2026_12_16_100008_create_log_tables", Run: createLogTables},
	{Name: "2026_12_16_100009_create_log_aggregates", Run: createLogAggregates, NoTransaction: true},
	{Name: "2026_12_16_100010_create_session_tables", Run: createSessionTables},
	{Name: "2026_12_16_100011_create_session_aggregates", Run: createSessionAggregates, NoTransaction: true},
	{Name: "2026_12_16_100012_grant_ronda_ingest", Run: grantRondaIngest},
	{Name: "2026_12_17_100000_add_issue_assigned_by", Run: addIssueAssignedBy},
	{Name: "2026_12_17_100001_add_issue_activity_of_users", Run: addIssueActivityOfUsers},
	{Name: "2026_12_17_100002_add_project_webhooks", Run: addProjectWebhooks},
	{Name: "2026_12_17_100003_add_personal_notifications", Run: addPersonalNotifications},
	{Name: "2026_12_17_100004_restrict_activity_of_ingest", Run: restrictActivityOfIngest},
	{Name: "2026_12_18_100000_create_api_keys", Run: createAPIKeys},
	{Name: "2026_12_19_100000_add_span_group_connection", Run: addSpanGroupConnection},
	{Name: "2026_12_20_100000_create_issue_last_events", Run: createIssueLastEvents},
	{Name: "2026_12_21_100000_add_instance_mail_settings", Run: addInstanceMailSettings},
}

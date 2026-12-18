package migrations

import (
	"context"

	"go.laravel.com/db"
)

// createAPIKeys adds the personal API keys of the MCP server
// (docs/architecture.md, "MCP server"): only the sha256 of a key is stored;
// a key sees all of its user's organizations or those listed; its calls are
// kept 30 days. A user's keys, and their calls, go with the user. What a
// call via a key did to an issue is in issue_history.data (api_key, note).
func createAPIKeys(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table api_keys (
			id                bigserial primary key,
			user_id           bigint not null references users (id) on delete cascade,
			name              varchar(100) not null,
			token_hash        char(64) not null unique,
			permission        varchar(16) not null check (permission in ('read', 'read_write')),
			all_organizations boolean not null,
			expires_at        timestamptz not null,
			last_used_at      timestamptz,
			last_used_ip      varchar(45),
			revoked_at        timestamptz,
			created_at        timestamptz not null default now(),
			updated_at        timestamptz not null default now()
		);
		create index api_keys_user_id_index on api_keys (user_id);
		create table api_key_organizations (
			api_key_id      bigint not null references api_keys (id) on delete cascade,
			organization_id bigint not null references organizations (id) on delete cascade,
			primary key (api_key_id, organization_id)
		);
		create index api_key_organizations_organization_id_index on api_key_organizations (organization_id);
		create table api_key_calls (
			id          bigserial primary key,
			api_key_id  bigint not null references api_keys (id) on delete cascade,
			ts          timestamptz not null,
			tool        varchar(64) not null,
			project_id  bigint references projects (id) on delete set null,
			outcome     varchar(16) not null check (outcome in ('ok', 'error', 'denied', 'limited')),
			duration_ms integer not null
		);
		create index api_key_calls_api_key_id_ts_index on api_key_calls (api_key_id, ts desc);
		create index api_key_calls_ts_index on api_key_calls (ts);`)
	return err
}

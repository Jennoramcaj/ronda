-- Ronda's database setup, run once by the superuser of the database resource, connected to the
-- database Ronda will use (ronda):
--   psql -U postgres -d ronda -v ronda_password='<password>' -f db-setup.sql
-- It creates the TimescaleDB extensions, the owner role `ronda`, which web and worker use, and
-- `ronda_ingest`, NOLOGIN until its password is set at the first start. ronda is not a superuser
-- and can't create roles: a dashboard taken over can't make itself a login of its own
-- (docs/architecture.md, "Infrastruttura"; docs/security-review.md, deploy 4). Safe to run again:
-- it only fills what is missing.

\set ON_ERROR_STOP on

create extension if not exists timescaledb;
-- uddsketch and approx_percentile for the phase 2 aggregates: created here because it needs a superuser.
create extension if not exists timescaledb_toolkit;

select format('create role ronda login password %L', :'ronda_password')
where not exists (select from pg_roles where rolname = 'ronda') \gexec
-- An earlier setup gave ronda CREATEROLE: not any more.
alter role ronda nocreaterole;

-- The migrations grant it what ingest reads and writes.
select 'create role ronda_ingest nologin'
where not exists (select from pg_roles where rolname = 'ronda_ingest') \gexec

-- The owner of the database owns the public schema too (pg_database_owner, PostgreSQL 15+).
select format('alter database %I owner to ronda', current_database()) \gexec
grant all on schema public to ronda;

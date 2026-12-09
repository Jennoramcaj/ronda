-- Ronda's database setup, run once by the superuser of the database resource, connected to the
-- database Ronda will use (ronda):
--   psql -U postgres -d ronda -v ronda_password='<password>' -f db-setup.sql
-- It creates the TimescaleDB extension and the owner role `ronda`, which web and worker use. ronda
-- is not a superuser; CREATEROLE lets its migrations create ronda_ingest (docs/architecture.md,
-- "Sicurezza → Infrastruttura"). Safe to run again: it only fills what is missing.

\set ON_ERROR_STOP on

create extension if not exists timescaledb;

select format('create role ronda login createrole password %L', :'ronda_password')
where not exists (select from pg_roles where rolname = 'ronda') \gexec

-- The owner of the database owns the public schema too (pg_database_owner, PostgreSQL 15+).
select format('alter database %I owner to ronda', current_database()) \gexec
grant all on schema public to ronda;

-- Run with psql -X --single-transaction -v ON_ERROR_STOP=1 -f deploy/production-grants.sql
-- as relay_migrate after migrations in a dedicated, pre-provisioned database.
-- Keep all credentials and role creation outside this script.
\set ON_ERROR_STOP on
SET LOCAL search_path = pg_catalog, public, pg_temp;

DO $check$
DECLARE
    principal name;
BEGIN
    IF current_user <> 'relay_migrate' OR
       NOT EXISTS (SELECT FROM public.goose_db_version WHERE version_id = 4 AND is_applied) THEN
        RAISE EXCEPTION 'expected relay_migrate and migrated schema';
    END IF;
    FOREACH principal IN ARRAY ARRAY['relay_migrate', 'relay_api', 'relay_worker', 'relay_admin'] LOOP
        IF NOT EXISTS (
            SELECT FROM pg_roles r WHERE r.rolname = principal AND r.rolcanlogin
                AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
                AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE m.member = r.oid)
        ) THEN
            RAISE EXCEPTION 'missing or unsafe login role %', principal;
        END IF;
        IF NOT has_database_privilege(principal, current_database(), 'CONNECT')
           OR NOT has_schema_privilege(principal, 'public', 'USAGE')
           OR has_schema_privilege(principal, 'public', 'CREATE') <> (principal = 'relay_migrate')
           OR has_database_privilege(principal, current_database(), 'CREATE') THEN
            RAISE EXCEPTION 'unsafe database or schema permissions for %', principal;
        END IF;
    END LOOP;
    IF EXISTS (SELECT FROM pg_tables WHERE schemaname = 'public' AND tableowner <> current_user) THEN
        RAISE EXCEPTION 'expected dedicated schema owned tables';
    END IF;
END
$check$;

-- Reuse the reviewed column grants exercised by the PostgreSQL integration suite.
\ir ../cmd/relay-admin/grants.sql

-- GRANT is additive. Fail on sensitive pre-existing privileges (including PUBLIC).
DO $check$
BEGIN
    IF has_column_privilege('relay_api', 'events', 'body', 'SELECT')
       OR has_column_privilege('relay_api', 'endpoints', 'encrypted_secret', 'SELECT')
       OR has_column_privilege('relay_api', 'deliveries', 'state', 'UPDATE')
       OR has_column_privilege('relay_worker', 'api_keys', 'token_digest', 'SELECT')
       OR has_column_privilege('relay_worker', 'events', 'body', 'UPDATE')
       OR has_column_privilege('relay_worker', 'endpoints', 'url', 'UPDATE')
       OR has_column_privilege('relay_admin', 'api_keys', 'token_digest', 'SELECT')
       OR has_column_privilege('relay_admin', 'events', 'body', 'SELECT')
       OR has_column_privilege('relay_admin', 'endpoints', 'encrypted_secret', 'SELECT') THEN
        RAISE EXCEPTION 'excess privileges on protected Relay columns';
    END IF;
END
$check$;

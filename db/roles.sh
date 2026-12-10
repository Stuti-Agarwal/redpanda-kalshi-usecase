#!/bin/sh
# Role bootstrap, run by the one-shot db-roles service before every migration: creates the four roles if missing and sets their passwords from env.
# migrator owns the schema objects and runs goose; connect_rw, worker_ro and api_ro get their table grants from the migrations.
# Safe to repeat. Needs the superuser because only it can create roles; nothing else in the stack uses it.
set -eu

: "${CONNECT_DB_PASSWORD:?}" "${WORKER_DB_PASSWORD:?}" "${API_DB_PASSWORD:?}" "${MIGRATE_DB_PASSWORD:?}"

# psql variables are quoted by psql itself (:'name'), so a password cannot break out of the statement.
psql -v ON_ERROR_STOP=1 \
     -v connect_pw="$CONNECT_DB_PASSWORD" -v worker_pw="$WORKER_DB_PASSWORD" -v api_pw="$API_DB_PASSWORD" -v migrate_pw="$MIGRATE_DB_PASSWORD" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN', r)
FROM unnest(ARRAY['migrator', 'connect_rw', 'worker_ro', 'api_ro']) AS r
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) \gexec

ALTER ROLE migrator   PASSWORD :'migrate_pw';
ALTER ROLE connect_rw PASSWORD :'connect_pw';
ALTER ROLE worker_ro  PASSWORD :'worker_pw';
ALTER ROLE api_ro     PASSWORD :'api_pw';

REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO connect_rw, worker_ro, api_ro;
GRANT USAGE, CREATE ON SCHEMA public TO migrator;

-- A database built by the old init script has these tables owned by the superuser.
-- Hand them to migrator so later migrations can alter them. A no-op everywhere else.
ALTER TABLE IF EXISTS findings OWNER TO migrator;
ALTER TABLE IF EXISTS connect_cursor OWNER TO migrator;
SQL

#!/bin/sh
# Postgres init script: runs after schema.sql and creates the three least-privilege roles with passwords from env.
# connect_rw may write findings and connect_cursor; worker_ro and api_ro may only SELECT findings.
# Runs once, on first start of the data volume.
set -eu

: "${CONNECT_DB_PASSWORD:?}" "${WORKER_DB_PASSWORD:?}" "${API_DB_PASSWORD:?}"

# psql variables are quoted by psql itself (:'name'), so a password cannot break out of the statement.
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
     -v connect_pw="$CONNECT_DB_PASSWORD" -v worker_pw="$WORKER_DB_PASSWORD" -v api_pw="$API_DB_PASSWORD" <<'SQL'
CREATE ROLE connect_rw LOGIN PASSWORD :'connect_pw';
CREATE ROLE worker_ro  LOGIN PASSWORD :'worker_pw';
CREATE ROLE api_ro     LOGIN PASSWORD :'api_pw';

REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO connect_rw, worker_ro, api_ro;

GRANT SELECT, INSERT, UPDATE ON findings TO connect_rw;
GRANT SELECT, INSERT, UPDATE ON connect_cursor TO connect_rw;
GRANT SELECT ON findings TO worker_ro, api_ro;
SQL

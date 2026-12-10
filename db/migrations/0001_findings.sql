-- Migration 0001: tables findings (current state per move, version-guarded upserts) and connect_cursor (Connect sql cache), their indexes and grants.
-- Every statement is safe to repeat, so it also runs cleanly on a database the old init script already built.
-- Roles and passwords are not here: db/roles.sh creates them from env before goose runs.

-- +goose Up

CREATE TABLE IF NOT EXISTS findings (
    finding_id     text PRIMARY KEY,           -- ticker:window_start, deterministic
    ticker         text        NOT NULL,
    label          text        NOT NULL CHECK (label IN ('explained', 'unexplained', 'expected', 'needs_review')),
    status         text        NOT NULL CHECK (status IN ('published', 'review', 'extraction_failed')),
    confidence     double precision NOT NULL,
    window_start   timestamptz NOT NULL,
    window_end     timestamptz NOT NULL,
    input_hash     text        NOT NULL,       -- with prompt_version: the worker's seen-check
    prompt_version text        NOT NULL,
    reason         text        NOT NULL DEFAULT '',  -- 'recheck' once a finding has had its second look
    version        bigint      NOT NULL,       -- offset of the move in kalshi.moves; guards the upsert
    payload        jsonb       NOT NULL,       -- the whole finding as produced
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS findings_label_window ON findings (label, window_start DESC);
CREATE INDEX IF NOT EXISTS findings_status ON findings (status);

CREATE TABLE IF NOT EXISTS connect_cursor (
    key   text PRIMARY KEY,
    value text NOT NULL
);

-- Seeded so that the ingest never has to tell "no cursor yet" from "the read failed".
-- 0 means: start a few minutes back.
INSERT INTO connect_cursor (key, value) VALUES ('trades_min_ts', '{"_cursor":0}')
ON CONFLICT (key) DO NOTHING;

-- Least privilege: Connect writes, the worker and the API only read findings.
GRANT SELECT, INSERT, UPDATE ON findings, connect_cursor TO connect_rw;
GRANT SELECT ON findings TO worker_ro, api_ro;

-- +goose Down
DROP TABLE connect_cursor;
DROP TABLE findings;

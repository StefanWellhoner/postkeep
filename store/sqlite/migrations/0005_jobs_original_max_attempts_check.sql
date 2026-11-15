-- Postkeep SQLite schema, version 5 (PK-90).
--
-- A CHECK constraint ensures original_max_attempts > 0, so a future insert
-- path that forgets the column (or would have stored the DEFAULT 0 left by
-- migration 4) fails loudly instead of making manual retry a no-op.
--
-- SQLite cannot add a CHECK to an existing table, and PRAGMA foreign_keys
-- cannot be turned off inside the migrator's per-migration transaction, so
-- DROP TABLE jobs would cascade-delete job_attempts. Rebuild both tables
-- (child first on drop) and recreate the jobs indexes (ADR 0003).
--
-- The rebuilt jobs table also drops DEFAULT 0: every insert must set the
-- real value. Rows that would violate the check are repaired first.
-- InsertJob stores max_attempts <= 0 as 1, so in practice none exist; this
-- only guards hand-edited databases.

UPDATE jobs SET original_max_attempts = MAX(max_attempts, 1) WHERE original_max_attempts <= 0;

CREATE TABLE jobs_new (
    id               INTEGER PRIMARY KEY,
    queue            TEXT    NOT NULL REFERENCES queues (name) ON UPDATE CASCADE,
    kind             TEXT    NOT NULL,
    args             BLOB    NOT NULL,
    state            TEXT    NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'running', 'completed', 'failed', 'cancelled')),
    event_id         INTEGER REFERENCES events (id) ON DELETE CASCADE,
    attempt          INTEGER NOT NULL DEFAULT 0,
    max_attempts     INTEGER NOT NULL,
    scheduled_at     INTEGER NOT NULL,
    lease_owner      TEXT    NOT NULL DEFAULT '',
    lease_expires_at INTEGER,
    attempted_at     INTEGER,
    last_error       TEXT    NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    original_max_attempts INTEGER NOT NULL
        CHECK (original_max_attempts > 0)
);

INSERT INTO jobs_new (
    id, queue, kind, args, state, event_id, attempt, max_attempts,
    scheduled_at, lease_owner, lease_expires_at, attempted_at, last_error,
    created_at, updated_at, original_max_attempts
)
SELECT
    id, queue, kind, args, state, event_id, attempt, max_attempts,
    scheduled_at, lease_owner, lease_expires_at, attempted_at, last_error,
    created_at, updated_at, original_max_attempts
FROM jobs;

CREATE TABLE job_attempts_new (
    id                   INTEGER PRIMARY KEY,
    job_id               INTEGER NOT NULL REFERENCES jobs_new (id) ON DELETE CASCADE,
    number               INTEGER NOT NULL,
    started_at           INTEGER NOT NULL,
    finished_at          INTEGER NOT NULL,
    error                TEXT    NOT NULL DEFAULT '',
    output               BLOB,
    http_status          INTEGER,
    output_truncated     INTEGER NOT NULL DEFAULT 0
        CHECK (output_truncated IN (0, 1)),
    output_original_size INTEGER,
    UNIQUE (job_id, number)
);

INSERT INTO job_attempts_new (
    id, job_id, number, started_at, finished_at, error, output,
    http_status, output_truncated, output_original_size
)
SELECT
    id, job_id, number, started_at, finished_at, error, output,
    http_status, output_truncated, output_original_size
FROM job_attempts;

DROP TABLE job_attempts;
DROP TABLE jobs;
ALTER TABLE jobs_new RENAME TO jobs;
ALTER TABLE job_attempts_new RENAME TO job_attempts;

CREATE INDEX jobs_claim_idx ON jobs (queue, scheduled_at, id) WHERE state = 'pending';
CREATE INDEX jobs_lease_idx ON jobs (lease_expires_at) WHERE state = 'running';
CREATE INDEX jobs_created_at_id_idx ON jobs (created_at, id);
CREATE INDEX jobs_queue_created_at_id_idx ON jobs (queue, created_at, id);
CREATE INDEX jobs_state_created_at_id_idx ON jobs (state, created_at, id);
CREATE INDEX jobs_event_id_idx ON jobs (event_id) WHERE event_id IS NOT NULL;
CREATE INDEX jobs_state_scheduled_at_idx ON jobs (state, scheduled_at);

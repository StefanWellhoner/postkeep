-- Postkeep SQLite schema, version 1.
--
-- Timestamps are INTEGER Unix nanoseconds (UTC) so keyset cursors round-trip
-- exactly. Booleans are INTEGER 0/1. Headers are a JSON object stored as TEXT;
-- bodies, job args, and attempt output are BLOBs.

CREATE TABLE queues (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    paused     INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE events (
    id           INTEGER PRIMARY KEY,
    created_at   INTEGER NOT NULL,
    source       TEXT    NOT NULL,
    endpoint     TEXT    NOT NULL,
    content_type TEXT    NOT NULL DEFAULT '',
    headers      TEXT    NOT NULL DEFAULT '{}',
    body         BLOB    NOT NULL,
    dedupe_key   TEXT    NOT NULL DEFAULT ''
);

-- Newest-first keyset listing and retention purge.
CREATE INDEX events_created_at_id_idx ON events (created_at, id);

-- Dedupe keys are stored only (no suppression until Next), so this index is
-- deliberately non-unique: it makes a future lookup cheap without rejecting
-- duplicate deliveries today.
CREATE INDEX events_dedupe_idx ON events (source, endpoint, dedupe_key)
    WHERE dedupe_key != '';

CREATE TABLE jobs (
    id               INTEGER PRIMARY KEY,
    queue            TEXT    NOT NULL REFERENCES queues (name) ON UPDATE CASCADE,
    kind             TEXT    NOT NULL,
    args             BLOB    NOT NULL,
    state            TEXT    NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'running', 'completed', 'failed', 'cancelled')),
    -- Finished jobs are history of their event and go with it on purge.
    event_id         INTEGER REFERENCES events (id) ON DELETE CASCADE,
    attempt          INTEGER NOT NULL DEFAULT 0,
    max_attempts     INTEGER NOT NULL,
    scheduled_at     INTEGER NOT NULL,
    lease_owner      TEXT    NOT NULL DEFAULT '',
    lease_expires_at INTEGER,
    -- Start of the current attempt; copied into job_attempts.started_at.
    attempted_at     INTEGER,
    last_error       TEXT    NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

-- Claim scan: pending jobs on a queue that are due.
CREATE INDEX jobs_claim_idx ON jobs (queue, scheduled_at, id) WHERE state = 'pending';
-- Rescue scan: running jobs by lease expiry.
CREATE INDEX jobs_lease_idx ON jobs (lease_expires_at) WHERE state = 'running';
-- Newest-first keyset listing (optionally filtered by queue/state).
CREATE INDEX jobs_created_at_id_idx ON jobs (created_at, id);
CREATE INDEX jobs_queue_created_at_id_idx ON jobs (queue, created_at, id);
CREATE INDEX jobs_state_created_at_id_idx ON jobs (state, created_at, id);
-- Event timeline and purge guard.
CREATE INDEX jobs_event_id_idx ON jobs (event_id) WHERE event_id IS NOT NULL;

CREATE TABLE job_attempts (
    id          INTEGER PRIMARY KEY,
    job_id      INTEGER NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    number      INTEGER NOT NULL,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL,
    error       TEXT    NOT NULL DEFAULT '',
    output      BLOB,
    UNIQUE (job_id, number)
);

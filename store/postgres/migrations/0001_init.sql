-- Postkeep Postgres schema, version 1 (PK-50, ADR-0006).
--
-- Same logical model as SQLite schema v6: the same tables, columns,
-- nullability, foreign keys and indexes. Only the physical types are native:
-- identity IDs, timestamptz (the driver writes microsecond-truncated values),
-- jsonb headers, bytea payloads, boolean flags, and a text job state guarded
-- by a CHECK constraint rather than an ENUM.
--
-- Everything lives in the dedicated postkeep schema so it cannot collide with
-- the application's own tables. Every statement is schema-qualified because
-- transactional enqueue runs under the caller's search_path. The schema itself
-- is created by the driver before this file runs, because the migrator keeps
-- its version table (postkeep.schema_migrations) inside it. The driver skips
-- that step when a DBA has already created the schema: CREATE SCHEMA needs
-- CREATE on the database even with IF NOT EXISTS.

CREATE TABLE postkeep.queues (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text        NOT NULL UNIQUE,
    paused     boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE postkeep.events (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at   timestamptz NOT NULL,
    source       text        NOT NULL,
    endpoint     text        NOT NULL,
    content_type text        NOT NULL DEFAULT '',
    headers      jsonb       NOT NULL DEFAULT '{}',
    body         bytea       NOT NULL,
    dedupe_key   text        NOT NULL DEFAULT ''
);

-- Newest-first keyset listing and the retention purge scan.
CREATE INDEX events_created_at_id_idx ON postkeep.events (created_at, id);

-- Dedupe keys are stored but not enforced yet (PK-53 decides), so this
-- partial index is non-unique: lookups are cheap and duplicates still land.
CREATE INDEX events_dedupe_idx ON postkeep.events (source, endpoint, dedupe_key)
    WHERE dedupe_key <> '';

-- Distinct endpoint listing and the input= filter.
CREATE INDEX events_endpoint_idx ON postkeep.events (endpoint);

CREATE TABLE postkeep.jobs (
    id                    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    queue                 text        NOT NULL
        REFERENCES postkeep.queues (name) ON UPDATE CASCADE,
    kind                  text        NOT NULL,
    args                  bytea       NOT NULL,
    state                 text        NOT NULL DEFAULT 'pending'
        CONSTRAINT jobs_state_check
        CHECK (state IN ('pending', 'running', 'completed', 'failed', 'cancelled')),
    -- A job belongs to its event's history and is purged with it.
    event_id              bigint
        REFERENCES postkeep.events (id) ON DELETE CASCADE,
    attempt               integer     NOT NULL DEFAULT 0,
    max_attempts          integer     NOT NULL,
    original_max_attempts integer     NOT NULL
        CONSTRAINT jobs_original_max_attempts_check
        CHECK (original_max_attempts > 0),
    scheduled_at          timestamptz NOT NULL,
    lease_owner           text        NOT NULL DEFAULT '',
    lease_expires_at      timestamptz,
    -- When the current attempt started; copied to job_attempts.started_at.
    attempted_at          timestamptz,
    last_error            text        NOT NULL DEFAULT '',
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL
);

-- Claim scan: due pending jobs per queue.
CREATE INDEX jobs_claim_idx ON postkeep.jobs (queue, scheduled_at, id) WHERE state = 'pending';
-- Rescue scan: running jobs ordered by lease expiry.
CREATE INDEX jobs_lease_idx ON postkeep.jobs (lease_expires_at) WHERE state = 'running';
-- Newest-first keyset listing, optionally narrowed by queue or state.
CREATE INDEX jobs_created_at_id_idx ON postkeep.jobs (created_at, id);
CREATE INDEX jobs_queue_created_at_id_idx ON postkeep.jobs (queue, created_at, id);
CREATE INDEX jobs_state_created_at_id_idx ON postkeep.jobs (state, created_at, id);
-- Display-state counts and filters split pending jobs by scheduled_at.
CREATE INDEX jobs_state_scheduled_at_idx ON postkeep.jobs (state, scheduled_at);
-- Event timeline, the purge guard, and ON DELETE CASCADE from events.
CREATE INDEX jobs_event_id_idx ON postkeep.jobs (event_id) WHERE event_id IS NOT NULL;

CREATE TABLE postkeep.job_attempts (
    id                   bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job_id               bigint      NOT NULL
        REFERENCES postkeep.jobs (id) ON DELETE CASCADE,
    number               integer     NOT NULL,
    started_at           timestamptz NOT NULL,
    finished_at          timestamptz NOT NULL,
    error                text        NOT NULL DEFAULT '',
    output               bytea,
    -- NULL when the attempt got no HTTP response; never stored as 0.
    http_status          integer,
    output_truncated     boolean     NOT NULL DEFAULT false,
    -- Output size before the 64 KiB persistence cap; NULL when not recorded.
    output_original_size bigint,
    UNIQUE (job_id, number)
);

-- Job queries for the Postgres driver. Every name is schema-qualified, and
-- every time comes from the driver's Go clock (never now()).

-- name: InsertJob :one
INSERT INTO postkeep.jobs (queue, kind, args, state, event_id, attempt, max_attempts,
                           original_max_attempts, scheduled_at, created_at, updated_at)
VALUES (sqlc.arg(queue), sqlc.arg(kind), sqlc.arg(args), 'pending', sqlc.narg(event_id), 0,
        sqlc.arg(max_attempts), sqlc.arg(max_attempts), sqlc.arg(scheduled_at), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: GetJob :one
SELECT * FROM postkeep.jobs WHERE id = $1;

-- name: GetJobForUpdate :one
-- Locks the job so two finalizers of one lease serialize; the loser then
-- sees the new state and reports a conflict.
SELECT * FROM postkeep.jobs WHERE id = $1 FOR UPDATE;

-- name: GetJobEventID :one
SELECT event_id FROM postkeep.jobs WHERE id = $1;

-- name: LockEventKeyShare :one
-- Taken before a job of this event becomes pending again. KEY SHARE
-- conflicts only with the purge's FOR UPDATE, not with other enqueues or
-- with claims (which lock jobs rows, not events rows).
SELECT id FROM postkeep.events WHERE id = $1 FOR KEY SHARE;

-- name: ClaimJobs :many
-- One statement: lock up to row_limit due pending jobs of an unpaused queue,
-- skipping rows another claimer holds, and move them to running under a new
-- lease with the attempt counter bumped. Concurrent claimers never block
-- each other or take the same job.
--
-- The ids are picked in a MATERIALIZED CTE so the LIMIT ... FOR UPDATE SKIP
-- LOCKED runs exactly once. Written as WHERE id IN (SELECT ... LIMIT n ...),
-- the planner may run that subquery again for each row of the outer scan,
-- and because the rows the UPDATE already changed are no longer pending, each
-- run picks the next job: the statement then claims more than row_limit
-- (PK-106). Keep the pick in a materialized CTE.
WITH picked AS MATERIALIZED (
    SELECT c.id FROM postkeep.jobs AS c
    WHERE c.queue = sqlc.arg(queue)
      AND c.state = 'pending'
      AND c.scheduled_at <= sqlc.arg(now)::timestamptz
      AND NOT EXISTS (SELECT 1 FROM postkeep.queues AS q WHERE q.name = c.queue AND q.paused)
    ORDER BY c.scheduled_at, c.id
    LIMIT sqlc.arg(row_limit)
    FOR UPDATE OF c SKIP LOCKED
)
UPDATE postkeep.jobs AS j
SET state            = 'running',
    lease_owner      = sqlc.arg(worker_id),
    lease_expires_at = sqlc.arg(lease_expires_at)::timestamptz,
    attempt          = j.attempt + 1,
    attempted_at     = sqlc.arg(now)::timestamptz,
    updated_at       = sqlc.arg(now)::timestamptz
FROM picked
WHERE j.id = picked.id
RETURNING j.*;

-- name: ExtendLease :one
UPDATE postkeep.jobs
SET lease_expires_at = sqlc.arg(lease_expires_at)::timestamptz, updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_owner = sqlc.arg(worker_id)
RETURNING *;

-- name: FinishJob :one
-- Running job to a terminal state; only the current lease and attempt match.
UPDATE postkeep.jobs
SET state            = sqlc.arg(state),
    last_error       = sqlc.arg(last_error),
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND state = 'running'
  AND lease_owner = sqlc.arg(worker_id)
  AND attempt = sqlc.arg(attempt)
RETURNING *;

-- name: RetryJob :one
-- Running job back to pending at scheduled_at; same guard as FinishJob.
UPDATE postkeep.jobs
SET state            = 'pending',
    scheduled_at     = sqlc.arg(scheduled_at),
    last_error       = sqlc.arg(last_error),
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND state = 'running'
  AND lease_owner = sqlc.arg(worker_id)
  AND attempt = sqlc.arg(attempt)
RETURNING *;

-- name: CancelJob :one
UPDATE postkeep.jobs
SET state = 'cancelled', lease_owner = '', lease_expires_at = NULL, updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state IN ('pending', 'running')
RETURNING *;

-- name: ManualRetryJob :one
-- Failed job back to pending, claimable now, with a fresh budget of the
-- enqueue-time attempts. attempt is kept so attempt numbers stay unique.
UPDATE postkeep.jobs
SET state            = 'pending',
    scheduled_at     = sqlc.arg(now),
    last_error       = '',
    lease_owner      = '',
    lease_expires_at = NULL,
    max_attempts     = attempt + original_max_attempts,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'failed'
RETURNING *;

-- name: LockExpiredLeases :many
-- SKIP LOCKED lets several processes rescue at once without double work.
SELECT * FROM postkeep.jobs
WHERE state = 'running' AND lease_expires_at <= sqlc.arg(now)::timestamptz
ORDER BY lease_expires_at, id
LIMIT sqlc.arg(batch_size)
FOR UPDATE SKIP LOCKED;

-- name: ListJobs :many
-- Empty queue/state/kind/display_state match everything. The optional
-- cursor continues strictly after (cursor_created_at, cursor_id).
SELECT * FROM postkeep.jobs
WHERE (sqlc.arg(queue)::text = '' OR queue = sqlc.arg(queue)::text)
  AND (sqlc.arg(state)::text = '' OR state = sqlc.arg(state)::text)
  AND (sqlc.arg(kind)::text = '' OR kind = sqlc.arg(kind)::text)
  AND (
        sqlc.arg(display_state)::text = ''
        OR (sqlc.arg(display_state)::text = 'available' AND state = 'pending' AND scheduled_at <= sqlc.arg(now)::timestamptz)
        OR (sqlc.arg(display_state)::text = 'scheduled' AND state = 'pending' AND scheduled_at > sqlc.arg(now)::timestamptz AND attempt = 0)
        OR (sqlc.arg(display_state)::text = 'retrying' AND state = 'pending' AND scheduled_at > sqlc.arg(now)::timestamptz AND attempt > 0)
        OR (sqlc.arg(display_state)::text IN ('running', 'completed', 'failed', 'cancelled') AND state = sqlc.arg(display_state)::text)
      )
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.arg(cursor_id)::bigint))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(row_limit);

-- name: ListJobsByEvent :many
SELECT * FROM postkeep.jobs
WHERE event_id = sqlc.arg(event_id)
ORDER BY created_at, id
LIMIT sqlc.arg(row_limit);

-- name: InsertAttempt :one
INSERT INTO postkeep.job_attempts (job_id, number, started_at, finished_at, error, output,
                                   http_status, output_truncated, output_original_size)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListAttempts :many
SELECT * FROM postkeep.job_attempts
WHERE job_id = sqlc.arg(job_id)
ORDER BY number, id
LIMIT sqlc.arg(row_limit);

-- name: CountJobsAt :one
-- Display-state totals at a caller-supplied now, in one scan. The pending
-- split matches store.JobDisplayState.
SELECT
    count(*) FILTER (WHERE state = 'pending' AND scheduled_at <= sqlc.arg(now)::timestamptz)               AS available,
    count(*) FILTER (WHERE state = 'pending' AND scheduled_at > sqlc.arg(now)::timestamptz AND attempt = 0) AS scheduled,
    count(*) FILTER (WHERE state = 'pending' AND scheduled_at > sqlc.arg(now)::timestamptz AND attempt > 0) AS retrying,
    count(*) FILTER (WHERE state = 'running')   AS running,
    count(*) FILTER (WHERE state = 'completed') AS completed,
    count(*) FILTER (WHERE state = 'failed')    AS failed,
    count(*) FILTER (WHERE state = 'cancelled') AS cancelled
FROM postkeep.jobs;

-- name: JobCountsByEventIDs :many
SELECT
    event_id::bigint AS event_id,
    count(*) AS total,
    count(*) FILTER (WHERE state IN ('pending', 'running')) AS unfinished,
    count(*) FILTER (WHERE state = 'failed')    AS failed,
    count(*) FILTER (WHERE state = 'cancelled') AS cancelled
FROM postkeep.jobs
WHERE event_id = ANY(sqlc.arg(event_ids)::bigint[])
GROUP BY event_id;

-- name: Notify :exec
-- Delivered to listeners only when the surrounding transaction commits.
SELECT pg_notify(sqlc.arg(channel)::text, '');

-- name: InsertJob :one
INSERT INTO jobs (queue, kind, args, state, event_id, attempt, max_attempts,
                  original_max_attempts, scheduled_at, created_at, updated_at)
VALUES (sqlc.arg(queue), sqlc.arg(kind), sqlc.arg(args), 'pending', sqlc.narg(event_id), 0,
        sqlc.arg(max_attempts), sqlc.arg(max_attempts), sqlc.arg(scheduled_at), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: GetJob :one
SELECT * FROM jobs WHERE id = ?;

-- name: ClaimJobs :many
-- Atomic claim: one UPDATE...RETURNING flips due pending jobs on an unpaused
-- queue to running under a fresh lease and bumps the attempt counter.
--
-- Unlike the Postgres claim, the IN subquery with LIMIT is safe here: it is
-- uncorrelated, so SQLite evaluates it once into a temporary list before the
-- UPDATE changes any row (EXPLAIN QUERY PLAN shows "LIST SUBQUERY"), and the
-- single BEGIN IMMEDIATE writer means no other claim runs meanwhile (PK-106).
UPDATE jobs
SET state            = 'running',
    lease_owner      = sqlc.arg(worker_id),
    lease_expires_at = CAST(sqlc.arg(lease_expires_at) AS INTEGER),
    attempt          = attempt + 1,
    attempted_at     = CAST(sqlc.arg(now) AS INTEGER),
    updated_at       = sqlc.arg(now)
WHERE id IN (
    SELECT j.id FROM jobs AS j
    JOIN queues AS q ON q.name = j.queue
    WHERE j.queue = sqlc.arg(queue)
      AND j.state = 'pending'
      AND j.scheduled_at <= sqlc.arg(now)
      AND q.paused = 0
    ORDER BY j.scheduled_at, j.id
    LIMIT sqlc.arg(limit)
)
RETURNING *;

-- name: ExtendLease :one
UPDATE jobs
SET lease_expires_at = CAST(sqlc.arg(lease_expires_at) AS INTEGER), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_owner = sqlc.arg(worker_id)
RETURNING *;

-- name: FinishJob :one
-- Moves a running job to a terminal state (completed or failed) and drops its lease.
-- Only the current lease holder and attempt can finalize; a stale worker's
-- update matches no row after the lease has been reclaimed.
UPDATE jobs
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
-- Returns a running job to pending, claimable again at scheduled_at.
-- Guarded by lease_owner and attempt, same as FinishJob.
UPDATE jobs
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
UPDATE jobs
SET state            = 'cancelled',
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state IN ('pending', 'running')
RETURNING *;

-- name: ManualRetryJob :one
-- Re-queues a failed job for immediate claim with a fresh attempt budget.
-- attempt is left unchanged so job_attempts.number stays unique; the new
-- ceiling is attempt + original_max_attempts (the enqueue-time budget).
-- This is not the worker's RetryJob path.
UPDATE jobs
SET state            = 'pending',
    scheduled_at     = sqlc.arg(now),
    last_error       = '',
    lease_owner      = '',
    lease_expires_at = NULL,
    max_attempts     = attempt + original_max_attempts,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'failed'
RETURNING *;

-- name: ListExpiredLeases :many
SELECT * FROM jobs
WHERE state = 'running' AND lease_expires_at <= CAST(sqlc.arg(now) AS INTEGER)
ORDER BY lease_expires_at, id;

-- name: ListJobs :many
-- Empty queue/state/kind/display_state filters match everything.
SELECT * FROM jobs
WHERE (CAST(sqlc.arg(queue) AS TEXT) = '' OR queue = sqlc.arg(queue))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR state = sqlc.arg(state))
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR kind = sqlc.arg(kind))
  AND (
        CAST(sqlc.arg(display_state) AS TEXT) = ''
        OR (sqlc.arg(display_state) = 'available' AND state = 'pending' AND scheduled_at <= sqlc.arg(now))
        OR (sqlc.arg(display_state) = 'scheduled' AND state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt = 0)
        OR (sqlc.arg(display_state) = 'retrying' AND state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt > 0)
        OR (sqlc.arg(display_state) = 'running' AND state = 'running')
        OR (sqlc.arg(display_state) = 'completed' AND state = 'completed')
        OR (sqlc.arg(display_state) = 'failed' AND state = 'failed')
        OR (sqlc.arg(display_state) = 'cancelled' AND state = 'cancelled')
      )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit);

-- name: ListJobsBefore :many
SELECT * FROM jobs
WHERE (CAST(sqlc.arg(queue) AS TEXT) = '' OR queue = sqlc.arg(queue))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR state = sqlc.arg(state))
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR kind = sqlc.arg(kind))
  AND (
        CAST(sqlc.arg(display_state) AS TEXT) = ''
        OR (sqlc.arg(display_state) = 'available' AND state = 'pending' AND scheduled_at <= sqlc.arg(now))
        OR (sqlc.arg(display_state) = 'scheduled' AND state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt = 0)
        OR (sqlc.arg(display_state) = 'retrying' AND state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt > 0)
        OR (sqlc.arg(display_state) = 'running' AND state = 'running')
        OR (sqlc.arg(display_state) = 'completed' AND state = 'completed')
        OR (sqlc.arg(display_state) = 'failed' AND state = 'failed')
        OR (sqlc.arg(display_state) = 'cancelled' AND state = 'cancelled')
      )
  AND (created_at < sqlc.arg(cursor_created_at)
       OR (created_at = sqlc.arg(cursor_created_at) AND id < sqlc.arg(cursor_id)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit);

-- name: ListJobsByEvent :many
SELECT * FROM jobs
WHERE event_id = sqlc.arg(event_id)
ORDER BY created_at, id
LIMIT sqlc.arg(limit);

-- name: InsertAttempt :one
INSERT INTO job_attempts (job_id, number, started_at, finished_at, error, output,
                          http_status, output_truncated, output_original_size)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: ListAttempts :many
SELECT * FROM job_attempts
WHERE job_id = sqlc.arg(job_id)
ORDER BY number, id
LIMIT sqlc.arg(limit);

-- name: CountPendingAvailable :one
-- Predicates match store.JobDisplayState. now is a caller-supplied Unix-nanos
-- parameter (never SQLite's own now). Sargable on (state, scheduled_at).
SELECT COUNT(*) FROM jobs
WHERE state = 'pending' AND scheduled_at <= sqlc.arg(now);

-- name: CountPendingScheduled :one
SELECT COUNT(*) FROM jobs
WHERE state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt = 0;

-- name: CountPendingRetrying :one
SELECT COUNT(*) FROM jobs
WHERE state = 'pending' AND scheduled_at > sqlc.arg(now) AND attempt > 0;

-- name: CountJobsByStoredState :many
SELECT state, COUNT(*) AS n
FROM jobs
WHERE state != 'pending'
GROUP BY state;

-- name: JobCountsByEventIDs :many
-- event_ids is a JSON array of integers, decoded with json_each.
SELECT
    event_id,
    COUNT(*) AS total,
    CAST(SUM(CASE WHEN state IN ('pending', 'running') THEN 1 ELSE 0 END) AS INTEGER) AS unfinished,
    CAST(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END) AS INTEGER) AS failed,
    CAST(SUM(CASE WHEN state = 'cancelled' THEN 1 ELSE 0 END) AS INTEGER) AS cancelled
FROM jobs
WHERE event_id IN (SELECT CAST(value AS INTEGER) FROM json_each(sqlc.arg(event_ids)))
GROUP BY event_id;

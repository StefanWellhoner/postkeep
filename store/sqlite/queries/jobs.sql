-- name: InsertJob :one
INSERT INTO jobs (queue, kind, args, state, event_id, attempt, max_attempts,
                  scheduled_at, created_at, updated_at)
VALUES (sqlc.arg(queue), sqlc.arg(kind), sqlc.arg(args), 'pending', sqlc.narg(event_id), 0,
        sqlc.arg(max_attempts), sqlc.arg(scheduled_at), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: GetJob :one
SELECT * FROM jobs WHERE id = ?;

-- name: ClaimJobs :many
-- Atomic claim: one UPDATE...RETURNING flips due pending jobs on an unpaused
-- queue to running under a fresh lease and bumps the attempt counter.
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
UPDATE jobs
SET state            = sqlc.arg(state),
    last_error       = sqlc.arg(last_error),
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running'
RETURNING *;

-- name: RetryJob :one
-- Returns a running job to pending, claimable again at scheduled_at.
UPDATE jobs
SET state            = 'pending',
    scheduled_at     = sqlc.arg(scheduled_at),
    last_error       = sqlc.arg(last_error),
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running'
RETURNING *;

-- name: CancelJob :one
UPDATE jobs
SET state            = 'cancelled',
    lease_owner      = '',
    lease_expires_at = NULL,
    updated_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state IN ('pending', 'running')
RETURNING *;

-- name: ListExpiredLeases :many
SELECT * FROM jobs
WHERE state = 'running' AND lease_expires_at <= CAST(sqlc.arg(now) AS INTEGER)
ORDER BY lease_expires_at, id;

-- name: ListJobs :many
-- Empty queue/state filters match everything.
SELECT * FROM jobs
WHERE (CAST(sqlc.arg(queue) AS TEXT) = '' OR queue = sqlc.arg(queue))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR state = sqlc.arg(state))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit);

-- name: ListJobsBefore :many
SELECT * FROM jobs
WHERE (CAST(sqlc.arg(queue) AS TEXT) = '' OR queue = sqlc.arg(queue))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR state = sqlc.arg(state))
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

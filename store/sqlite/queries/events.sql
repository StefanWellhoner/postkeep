-- name: InsertEvent :one
-- A redelivery of a live event (same non-empty source, endpoint, dedupe_key)
-- bumps duplicate_count and returns the original row; duplicate_count = 0
-- means a new row was stored (ADR-0007).
INSERT INTO events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (source, endpoint, dedupe_key) WHERE dedupe_key <> '' AND duplicate_of IS NULL
DO UPDATE SET duplicate_count = events.duplicate_count + 1
RETURNING *;

-- name: GetEvent :one
SELECT * FROM events WHERE id = ?;

-- name: ListEvents :many
-- Empty input / source / zero time bounds / empty has_failed_jobs match everything.
SELECT events.id, events.created_at, events.source, events.endpoint,
       events.content_type, events.headers, events.dedupe_key, events.duplicate_count
FROM events
WHERE (CAST(sqlc.arg(input) AS TEXT) = '' OR events.endpoint = sqlc.arg(input))
  AND (CAST(sqlc.arg(source) AS TEXT) = '' OR events.source = sqlc.arg(source))
  AND (sqlc.arg(received_after) = 0 OR events.created_at >= sqlc.arg(received_after))
  AND (sqlc.arg(received_before) = 0 OR events.created_at < sqlc.arg(received_before))
  AND (
        CAST(sqlc.arg(has_failed_jobs) AS TEXT) = ''
        OR EXISTS (
            SELECT 1 FROM jobs
            WHERE jobs.event_id = events.id AND jobs.state = 'failed'
        )
      )
ORDER BY events.created_at DESC, events.id DESC
LIMIT sqlc.arg(limit);

-- name: ListEventsBefore :many
SELECT events.id, events.created_at, events.source, events.endpoint,
       events.content_type, events.headers, events.dedupe_key, events.duplicate_count
FROM events
WHERE (CAST(sqlc.arg(input) AS TEXT) = '' OR events.endpoint = sqlc.arg(input))
  AND (CAST(sqlc.arg(source) AS TEXT) = '' OR events.source = sqlc.arg(source))
  AND (sqlc.arg(received_after) = 0 OR events.created_at >= sqlc.arg(received_after))
  AND (sqlc.arg(received_before) = 0 OR events.created_at < sqlc.arg(received_before))
  AND (
        CAST(sqlc.arg(has_failed_jobs) AS TEXT) = ''
        OR EXISTS (
            SELECT 1 FROM jobs
            WHERE jobs.event_id = events.id AND jobs.state = 'failed'
        )
      )
  AND (events.created_at < sqlc.arg(cursor_created_at)
       OR (events.created_at = sqlc.arg(cursor_created_at) AND events.id < sqlc.arg(cursor_id)))
ORDER BY events.created_at DESC, events.id DESC
LIMIT sqlc.arg(limit);

-- name: PurgeEventsOlderThan :execrows
-- Events with unfinished (pending/running) jobs are kept so live work is never
-- deleted; finished jobs and their attempts cascade with the event.
-- Batched (PK-80) so a large purge does not hold the single writer lock for
-- one huge DELETE; the Go loop repeats this until a short batch remains.
DELETE FROM events
WHERE id IN (
    SELECT events.id FROM events
    WHERE events.created_at < sqlc.arg(cutoff)
      AND NOT EXISTS (
          SELECT 1 FROM jobs
          WHERE jobs.event_id = events.id
            AND jobs.state IN ('pending', 'running')
      )
    ORDER BY events.id
    LIMIT sqlc.arg(batch_size)
);

-- name: CountEvents :one
SELECT COUNT(*) FROM events;

-- name: CountEventsSince :one
SELECT COUNT(*) FROM events WHERE created_at >= sqlc.arg(since);

-- name: CountEventsMatching :one
SELECT COUNT(*) FROM events
WHERE (CAST(sqlc.arg(input) AS TEXT) = '' OR events.endpoint = sqlc.arg(input))
  AND (CAST(sqlc.arg(source) AS TEXT) = '' OR events.source = sqlc.arg(source))
  AND (sqlc.arg(received_after) = 0 OR events.created_at >= sqlc.arg(received_after))
  AND (sqlc.arg(received_before) = 0 OR events.created_at < sqlc.arg(received_before))
  AND (
        CAST(sqlc.arg(has_failed_jobs) AS TEXT) = ''
        OR EXISTS (
            SELECT 1 FROM jobs
            WHERE jobs.event_id = events.id AND jobs.state = 'failed'
        )
      );

-- name: ListEventEndpoints :many
SELECT DISTINCT endpoint FROM events
WHERE endpoint != ''
ORDER BY endpoint;

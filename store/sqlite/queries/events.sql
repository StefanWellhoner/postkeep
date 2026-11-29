-- name: InsertEvent :one
INSERT INTO events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetEvent :one
SELECT * FROM events WHERE id = ?;

-- name: ListEvents :many
SELECT id, created_at, source, endpoint, content_type, headers, dedupe_key
FROM events
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit);

-- name: ListEventsBefore :many
SELECT id, created_at, source, endpoint, content_type, headers, dedupe_key
FROM events
WHERE created_at < sqlc.arg(cursor_created_at)
   OR (created_at = sqlc.arg(cursor_created_at) AND id < sqlc.arg(cursor_id))
ORDER BY created_at DESC, id DESC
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

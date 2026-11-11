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
DELETE FROM events
WHERE events.created_at < sqlc.arg(cutoff)
  AND NOT EXISTS (
      SELECT 1 FROM jobs
      WHERE jobs.event_id = events.id
        AND jobs.state IN ('pending', 'running')
  );

-- name: CountEvents :one
SELECT COUNT(*) FROM events;

-- name: CountEventsSince :one
SELECT COUNT(*) FROM events WHERE created_at >= sqlc.arg(since);

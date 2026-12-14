-- Event queries for the Postgres driver. Every name is schema-qualified
-- because a bound transaction runs with the caller's search_path.

-- name: InsertEvent :one
-- A redelivery of a live event (same non-empty source, endpoint, dedupe_key)
-- bumps duplicate_count and returns the original row; duplicate_count = 0
-- means a new row was stored (ADR-0007).
INSERT INTO postkeep.events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (source, endpoint, dedupe_key) WHERE dedupe_key <> '' AND duplicate_of IS NULL
DO UPDATE SET duplicate_count = events.duplicate_count + 1
RETURNING *;

-- name: GetEvent :one
SELECT * FROM postkeep.events WHERE id = $1;

-- name: ListEvents :many
-- Filters are optional: an empty input or source, a NULL time bound, or a false
-- has_failed_jobs matches every row. The optional cursor continues strictly
-- after (cursor_created_at, cursor_id) in newest-first order. Body is not
-- selected so listings never read TOASTed payloads.
SELECT e.id, e.created_at, e.source, e.endpoint, e.content_type, e.headers, e.dedupe_key, e.duplicate_count
FROM postkeep.events AS e
WHERE (sqlc.arg(input)::text = '' OR e.endpoint = sqlc.arg(input)::text)
  AND (sqlc.arg(source)::text = '' OR e.source = sqlc.arg(source)::text)
  AND (sqlc.narg(received_after)::timestamptz IS NULL OR e.created_at >= sqlc.narg(received_after)::timestamptz)
  AND (sqlc.narg(received_before)::timestamptz IS NULL OR e.created_at < sqlc.narg(received_before)::timestamptz)
  AND (NOT sqlc.arg(has_failed_jobs)::boolean OR EXISTS (
        SELECT 1 FROM postkeep.jobs AS j
        WHERE j.event_id = e.id AND j.state = 'failed'))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (e.created_at, e.id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.arg(cursor_id)::bigint))
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg(row_limit);

-- name: CountEventsMatching :one
SELECT count(*) FROM postkeep.events AS e
WHERE (sqlc.arg(input)::text = '' OR e.endpoint = sqlc.arg(input)::text)
  AND (sqlc.arg(source)::text = '' OR e.source = sqlc.arg(source)::text)
  AND (sqlc.narg(received_after)::timestamptz IS NULL OR e.created_at >= sqlc.narg(received_after)::timestamptz)
  AND (sqlc.narg(received_before)::timestamptz IS NULL OR e.created_at < sqlc.narg(received_before)::timestamptz)
  AND (NOT sqlc.arg(has_failed_jobs)::boolean OR EXISTS (
        SELECT 1 FROM postkeep.jobs AS j
        WHERE j.event_id = e.id AND j.state = 'failed'));

-- name: CountEvents :one
-- A NULL since counts every event.
SELECT count(*) FROM postkeep.events
WHERE sqlc.narg(since)::timestamptz IS NULL OR created_at >= sqlc.narg(since)::timestamptz;

-- name: ListEventEndpoints :many
SELECT DISTINCT endpoint FROM postkeep.events
WHERE endpoint <> ''
ORDER BY endpoint;

-- name: LockPurgeCandidates :many
-- First half of one retention batch: lock the oldest events before cutoff
-- that look free of pending or running jobs. SKIP LOCKED lets concurrent
-- purgers take disjoint batches, and skips events a manual retry holds with
-- FOR KEY SHARE.
SELECT e.id FROM postkeep.events AS e
WHERE e.created_at < sqlc.arg(cutoff)::timestamptz
  AND NOT EXISTS (
      SELECT 1 FROM postkeep.jobs AS j
      WHERE j.event_id = e.id AND j.state IN ('pending', 'running'))
ORDER BY e.created_at, e.id
LIMIT sqlc.arg(batch_size)
FOR UPDATE OF e SKIP LOCKED;

-- name: DeleteLockedEvents :execrows
-- Second half: a new statement, so under READ COMMITTED it takes a fresh
-- snapshot and re-checks for pending or running jobs that committed after
-- the candidates were chosen. Jobs and attempts go by ON DELETE CASCADE.
DELETE FROM postkeep.events AS e
WHERE e.id = ANY(sqlc.arg(ids)::bigint[])
  AND NOT EXISTS (
      SELECT 1 FROM postkeep.jobs AS j
      WHERE j.event_id = e.id AND j.state IN ('pending', 'running'));

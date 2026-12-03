-- Queue queries for the Postgres driver. Every name is schema-qualified.

-- name: GetQueueByName :one
SELECT * FROM postkeep.queues WHERE name = $1;

-- name: InsertQueueIfMissing :one
-- Returns no row when the queue already exists. DO NOTHING (not DO UPDATE)
-- so an existing queue row is never locked: enqueues on one queue, possibly
-- inside long application transactions, must not serialize on it.
INSERT INTO postkeep.queues (name, paused, created_at, updated_at)
VALUES (sqlc.arg(name), false, sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (name) DO NOTHING
RETURNING *;

-- name: GetQueue :one
SELECT * FROM postkeep.queues WHERE id = $1;

-- name: ListQueues :many
-- Name ascending. The optional cursor is exclusive on name (names are unique).
SELECT * FROM postkeep.queues
WHERE sqlc.narg(cursor_name)::text IS NULL OR name > sqlc.narg(cursor_name)::text
ORDER BY name
LIMIT sqlc.arg(row_limit);

-- name: SetQueuePaused :one
UPDATE postkeep.queues
SET paused = sqlc.arg(paused), updated_at = sqlc.arg(now)
WHERE name = sqlc.arg(name)
RETURNING *;

-- name: CountQueues :one
SELECT count(*) AS total, count(*) FILTER (WHERE paused) AS paused FROM postkeep.queues;

-- name: ListQueueStats :many
SELECT
    q.id, q.name, q.paused, q.created_at, q.updated_at,
    coalesce(j.depth, 0)::bigint   AS depth,
    coalesce(j.running, 0)::bigint AS running,
    coalesce(j.failed, 0)::bigint  AS failed
FROM postkeep.queues AS q
LEFT JOIN (
    SELECT queue,
           count(*) FILTER (WHERE state = 'pending') AS depth,
           count(*) FILTER (WHERE state = 'running') AS running,
           count(*) FILTER (WHERE state = 'failed')  AS failed
    FROM postkeep.jobs
    WHERE state IN ('pending', 'running', 'failed')
    GROUP BY queue
) AS j ON j.queue = q.name
WHERE sqlc.narg(cursor_name)::text IS NULL OR q.name > sqlc.narg(cursor_name)::text
ORDER BY q.name
LIMIT sqlc.arg(row_limit);

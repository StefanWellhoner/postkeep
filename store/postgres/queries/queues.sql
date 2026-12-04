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
-- The page of queues is chosen first, and jobs are aggregated only for the
-- queues on that page.
WITH page AS (
    SELECT * FROM postkeep.queues
    WHERE sqlc.narg(cursor_name)::text IS NULL OR name > sqlc.narg(cursor_name)::text
    ORDER BY name
    LIMIT sqlc.arg(row_limit)
)
SELECT
    p.id, p.name, p.paused, p.created_at, p.updated_at,
    coalesce(j.depth, 0)::bigint   AS depth,
    coalesce(j.running, 0)::bigint AS running,
    coalesce(j.failed, 0)::bigint  AS failed
FROM page AS p
LEFT JOIN (
    SELECT queue,
           count(*) FILTER (WHERE state = 'pending') AS depth,
           count(*) FILTER (WHERE state = 'running') AS running,
           count(*) FILTER (WHERE state = 'failed')  AS failed
    FROM postkeep.jobs
    WHERE state IN ('pending', 'running', 'failed')
      AND queue IN (SELECT name FROM page)
    GROUP BY queue
) AS j ON j.queue = p.name
ORDER BY p.name;

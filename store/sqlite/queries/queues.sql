-- name: EnsureQueue :one
INSERT INTO queues (name, paused, created_at, updated_at)
VALUES (sqlc.arg(name), 0, sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (name) DO UPDATE SET name = excluded.name
RETURNING *;

-- name: GetQueue :one
SELECT * FROM queues WHERE id = ?;

-- name: GetQueueByName :one
SELECT * FROM queues WHERE name = ?;

-- name: ListQueues :many
SELECT * FROM queues
ORDER BY name, id
LIMIT sqlc.arg(limit);

-- name: ListQueuesAfter :many
SELECT * FROM queues
WHERE name > sqlc.arg(cursor_name)
   OR (name = sqlc.arg(cursor_name) AND id > sqlc.arg(cursor_id))
ORDER BY name, id
LIMIT sqlc.arg(limit);

-- name: SetQueuePaused :one
UPDATE queues
SET paused = sqlc.arg(paused), updated_at = sqlc.arg(now)
WHERE name = sqlc.arg(name)
RETURNING *;

-- name: CountQueues :one
SELECT COUNT(*) AS total, CAST(COALESCE(SUM(paused), 0) AS INTEGER) AS paused FROM queues;

-- name: ListQueueStats :many
SELECT
    q.id, q.name, q.paused, q.created_at, q.updated_at,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'pending' THEN 1 ELSE 0 END), 0) AS INTEGER) AS depth,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'running' THEN 1 ELSE 0 END), 0) AS INTEGER) AS running,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'failed' THEN 1 ELSE 0 END), 0) AS INTEGER) AS failed
FROM queues AS q
LEFT JOIN jobs AS j ON j.queue = q.name
GROUP BY q.id, q.name, q.paused, q.created_at, q.updated_at
ORDER BY q.name, q.id
LIMIT sqlc.arg(limit);

-- name: ListQueueStatsAfter :many
SELECT
    q.id, q.name, q.paused, q.created_at, q.updated_at,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'pending' THEN 1 ELSE 0 END), 0) AS INTEGER) AS depth,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'running' THEN 1 ELSE 0 END), 0) AS INTEGER) AS running,
    CAST(COALESCE(SUM(CASE WHEN j.state = 'failed' THEN 1 ELSE 0 END), 0) AS INTEGER) AS failed
FROM queues AS q
LEFT JOIN jobs AS j ON j.queue = q.name
WHERE q.name > sqlc.arg(cursor_name)
   OR (q.name = sqlc.arg(cursor_name) AND q.id > sqlc.arg(cursor_id))
GROUP BY q.id, q.name, q.paused, q.created_at, q.updated_at
ORDER BY q.name, q.id
LIMIT sqlc.arg(limit);

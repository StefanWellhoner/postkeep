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
ORDER BY name
LIMIT sqlc.arg(limit);

-- name: ListQueuesAfter :many
-- Queue names are unique, so the cursor is exclusive on name only.
SELECT * FROM queues
WHERE name > sqlc.arg(cursor_name)
ORDER BY name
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
    CAST(COALESCE(j.depth, 0) AS INTEGER) AS depth,
    CAST(COALESCE(j.running, 0) AS INTEGER) AS running,
    CAST(COALESCE(j.failed, 0) AS INTEGER) AS failed
FROM queues AS q
LEFT JOIN (
    SELECT
        queue,
        CAST(SUM(CASE WHEN state = 'pending' THEN 1 ELSE 0 END) AS INTEGER) AS depth,
        CAST(SUM(CASE WHEN state = 'running' THEN 1 ELSE 0 END) AS INTEGER) AS running,
        CAST(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END) AS INTEGER) AS failed
    FROM jobs
    WHERE state IN ('pending', 'running', 'failed')
    GROUP BY queue
) AS j ON j.queue = q.name
ORDER BY q.name
LIMIT sqlc.arg(limit);

-- name: ListQueueStatsAfter :many
SELECT
    q.id, q.name, q.paused, q.created_at, q.updated_at,
    CAST(COALESCE(j.depth, 0) AS INTEGER) AS depth,
    CAST(COALESCE(j.running, 0) AS INTEGER) AS running,
    CAST(COALESCE(j.failed, 0) AS INTEGER) AS failed
FROM queues AS q
LEFT JOIN (
    SELECT
        queue,
        CAST(SUM(CASE WHEN state = 'pending' THEN 1 ELSE 0 END) AS INTEGER) AS depth,
        CAST(SUM(CASE WHEN state = 'running' THEN 1 ELSE 0 END) AS INTEGER) AS running,
        CAST(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END) AS INTEGER) AS failed
    FROM jobs
    WHERE state IN ('pending', 'running', 'failed')
    GROUP BY queue
) AS j ON j.queue = q.name
WHERE q.name > sqlc.arg(cursor_name)
ORDER BY q.name
LIMIT sqlc.arg(limit);

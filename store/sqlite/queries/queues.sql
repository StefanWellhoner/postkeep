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

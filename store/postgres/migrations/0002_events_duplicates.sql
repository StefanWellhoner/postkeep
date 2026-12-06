-- Postkeep Postgres schema, version 2 (PK-53, ADR-0007). Mirrors SQLite
-- migration 0007.
--
-- Duplicate delivery suppression. A redelivery with the same non-empty
-- (source, endpoint, dedupe_key) as a live event bumps that event's
-- duplicate_count instead of storing a new event and new jobs.
--
-- v0.1.0 databases may already hold several events per key. Nothing is
-- deleted or rewritten: later rows in each group get duplicate_of set to the
-- earliest row (lowest id), the earliest row's duplicate_count records how
-- many later rows exist, and the unique index only covers rows whose
-- duplicate_of is NULL. duplicate_of is a plain column, not a foreign key,
-- so retention purges of the earliest row never cascade or turn legacy rows
-- back into index members.
--
-- Down: 0002_events_duplicates.down.sql (applied by hand; the migrator is
-- forward-only and ignores .down.sql files).
ALTER TABLE postkeep.events
    ADD COLUMN duplicate_count integer NOT NULL DEFAULT 0,
    ADD COLUMN duplicate_of bigint;

-- Backfill uses a window function and a grouped count, not correlated
-- subqueries, so it does not depend on the partial events_dedupe_idx
-- the way the SQLite 0007 updates do.
WITH grouped AS (
    SELECT id, min(id) OVER (PARTITION BY source, endpoint, dedupe_key) AS first_id
    FROM postkeep.events
    WHERE dedupe_key <> ''
)
UPDATE postkeep.events AS e
SET duplicate_of = g.first_id
FROM grouped AS g
WHERE e.id = g.id AND g.id <> g.first_id;

UPDATE postkeep.events AS e
SET duplicate_count = d.n
FROM (
    SELECT duplicate_of AS id, count(*)::integer AS n
    FROM postkeep.events
    WHERE duplicate_of IS NOT NULL
    GROUP BY duplicate_of
) AS d
WHERE e.id = d.id;

DROP INDEX postkeep.events_dedupe_idx;
CREATE UNIQUE INDEX events_dedupe_idx ON postkeep.events (source, endpoint, dedupe_key)
    WHERE dedupe_key <> '' AND duplicate_of IS NULL;

-- Postkeep SQLite schema, version 7 (PK-53, ADR-0007).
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
-- Down: 0007_events_duplicates.down.sql (applied by hand; the migrator is
-- forward-only and ignores .down.sql files).
ALTER TABLE events ADD COLUMN duplicate_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE events ADD COLUMN duplicate_of INTEGER;

UPDATE events
SET duplicate_of = (
    SELECT MIN(f.id) FROM events AS f
    WHERE f.source = events.source
      AND f.endpoint = events.endpoint
      AND f.dedupe_key = events.dedupe_key
)
WHERE dedupe_key <> ''
  AND id > (
    SELECT MIN(f.id) FROM events AS f
    WHERE f.source = events.source
      AND f.endpoint = events.endpoint
      AND f.dedupe_key = events.dedupe_key
  );

UPDATE events
SET duplicate_count = (SELECT COUNT(*) FROM events AS d WHERE d.duplicate_of = events.id)
WHERE duplicate_of IS NULL
  AND dedupe_key <> ''
  AND EXISTS (SELECT 1 FROM events AS d WHERE d.duplicate_of = events.id);

DROP INDEX events_dedupe_idx;
CREATE UNIQUE INDEX events_dedupe_idx ON events (source, endpoint, dedupe_key)
    WHERE dedupe_key <> '' AND duplicate_of IS NULL;

-- Reverts 0002_events_duplicates.sql (PK-53, ADR-0007). Run by hand with
-- postkeepd stopped, then start a binary older than PK-53. Events are kept;
-- only the suppression columns and the unique index go away. The migrator
-- never runs this file (it only loads "<version>_<name>.sql").
DROP INDEX postkeep.events_dedupe_idx;
CREATE INDEX events_dedupe_idx ON postkeep.events (source, endpoint, dedupe_key) WHERE dedupe_key <> '';
ALTER TABLE postkeep.events DROP COLUMN duplicate_of, DROP COLUMN duplicate_count;
DELETE FROM postkeep.schema_migrations WHERE version = 2;

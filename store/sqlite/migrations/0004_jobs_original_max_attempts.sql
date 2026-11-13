-- Postkeep SQLite schema, version 4 (PK-89).
--
-- original_max_attempts is the enqueue-time attempt budget. Manual retry
-- raises max_attempts to attempt + original_max_attempts so each retry
-- grants exactly N more claims without repeating attempt numbers.
-- Existing rows are backfilled from max_attempts (they have never been
-- manually retried).
ALTER TABLE jobs ADD COLUMN original_max_attempts INTEGER NOT NULL DEFAULT 0;
UPDATE jobs SET original_max_attempts = max_attempts;

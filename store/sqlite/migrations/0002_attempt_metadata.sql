-- Postkeep SQLite schema, version 2 (PK-35).
--
-- Additive attempt metadata for the event/job timeline: a nullable HTTP
-- status (NULL when the attempt had no HTTP response — generic workers,
-- rescue, missing events — never stored as 0) and explicit output-truncation
-- columns. Stored output is capped at 64 KiB at the persistence boundary;
-- output_truncated is 1 if capture or persistence dropped bytes, and
-- output_original_size is the size presented to persistence before that cap
-- (NULL when no output metadata was recorded).
--
-- No status-filter index: PK-35/37/39 only need timeline display.

ALTER TABLE job_attempts ADD COLUMN http_status INTEGER;
ALTER TABLE job_attempts ADD COLUMN output_truncated INTEGER NOT NULL DEFAULT 0
    CHECK (output_truncated IN (0, 1));
ALTER TABLE job_attempts ADD COLUMN output_original_size INTEGER;

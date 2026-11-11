-- Postkeep SQLite schema, version 3 (PK-73).
--
-- Index for display-state counts and filters, which split pending jobs by
-- scheduled_at (and attempt) against a caller-supplied now. No new state
-- column: display states stay a Go derivation.
CREATE INDEX jobs_state_scheduled_at_idx ON jobs (state, scheduled_at);

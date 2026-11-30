-- Postkeep SQLite schema, version 6 (PK-98).
--
-- Index leading with endpoint, so ListEventEndpoints (SELECT DISTINCT
-- endpoint) and input= filtering can use it. events_dedupe_idx is
-- (source, endpoint, dedupe_key) and does not lead with endpoint.
CREATE INDEX events_endpoint_idx ON events (endpoint);

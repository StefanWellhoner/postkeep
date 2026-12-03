-- sqlc input only; never applied. At runtime the driver creates the postkeep
-- schema (when missing) before running migrations/, because the migrator's
-- version table lives in it. sqlc needs the schema declared before the
-- migrations that create tables inside it.
CREATE SCHEMA postkeep;

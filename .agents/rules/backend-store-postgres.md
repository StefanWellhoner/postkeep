---
trigger: glob
globs: "**/store/postgres/**/*.go, **/store/postgres/**/*.sql, **/store/postgres/sqlc.yaml"
description: Postgres driver rules (pgx/v5, postkeep schema, SKIP LOCKED, LISTEN/NOTIFY, sqlc)
---

Read `.cursor/rules/backend/store/postgres.mdc` and follow its rules when working in `store/postgres/`.

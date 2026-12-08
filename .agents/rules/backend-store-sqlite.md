---
trigger: glob
globs: "**/store/sqlite/**/*.go, **/store/sqlite/**/*.sql, **/store/sqlite/sqlc.yaml"
description: SQLite driver rules (WAL, dual pools, pragmas, sqlc)
---

Read `.cursor/rules/backend/store/sqlite.mdc` and follow its rules when working in `store/sqlite/`.

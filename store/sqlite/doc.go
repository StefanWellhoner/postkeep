// Package sqlite is the SQLite driver for store. It owns schema migrations and
// sqlc-generated queries under this directory and must not be imported by the
// library core—only by cmd/postkeepd or other wiring.
//
// Layout:
//   - migrations/*.sql: versioned schema, embedded and applied by Open through
//     internal/migrate; also the schema input for sqlc.
//   - queries/*.sql: sqlc query definitions; generated Go (db.go, models.go,
//     *.sql.go) is committed. Regenerate with `make generate`.
//   - sqlite.go, events.go, jobs.go, queues.go, notify.go: hand-written wrappers
//     that map sqlc rows to store domain types.
//
// Concurrency model: one writer connection (all writes run in BEGIN IMMEDIATE
// transactions) plus a read-only pool, with the database in WAL mode. Claim
// loops are woken by an in-process broadcast (see Notify); there is no DB
// polling and no cross-process wake.
package sqlite

import (
	_ "modernc.org/sqlite" // pure-Go SQLite driver; CGO_ENABLED=0
)

// Package postgres is the Postgres driver for store (ADR-0006). Like
// store/sqlite it is wiring, not library core: only the root package's
// constructors and embedders that wire a store directly import it.
//
// Layout:
//   - migrations/*.sql: the Postgres schema, embedded and applied by OpenDB
//     through internal/migrate, and the schema input for sqlc. Version numbers
//     advance independently of SQLite's; 0001 is the logical equivalent of
//     SQLite schema v6.
//   - queries/*.sql: sqlc query definitions (engine postgresql, pgx/v5). The
//     generated Go (db.go, models.go, *.sql.go) is committed; regenerate with
//     `make generate`.
//   - postgres.go, events.go, convert.go: hand-written wrappers that map sqlc
//     rows to store types.
//
// All tables live in the dedicated "postkeep" schema, and every query is
// schema-qualified, so the driver never depends on a connection's
// search_path. The first OpenDB needs CREATE on the database, or a DBA can
// create the postkeep schema up front and make the driver's role its owner.
//
// Timestamps are timestamptz, which stores microseconds. The driver truncates
// every time it writes to microseconds, so values and keyset cursors
// round-trip exactly.
//
// The driver is being built in slices under PK-50. This slice provides the
// schema, migrations and the EventStore; JobStore, QueueStore, Notifier,
// WithTx and the transactional enqueue binding follow, after which *DB
// implements store.Store and runs the shared drivertest suite.
package postgres

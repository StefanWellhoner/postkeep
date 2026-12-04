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
//   - postgres.go, events.go, jobs.go, queues.go, tx.go, notify.go,
//     convert.go: hand-written wrappers that map sqlc rows to store types.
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
// Claims are one short transaction: the queue row is read (paused queues
// fail with store.ErrQueuePaused), then one UPDATE moves up to Limit due
// jobs to running, choosing them with FOR UPDATE SKIP LOCKED so concurrent
// claimers neither block each other nor share a job. All times come from the
// driver's Go clock (Options.Now), not the server's now().
//
// WithTx is a driver-owned READ COMMITTED transaction; nested calls are
// savepoints. WithReadTx is REPEATABLE READ READ ONLY.
//
// Wake-ups use pg_notify on the postkeep_jobs channel, sent inside the
// transaction so they are delivered on commit and dropped on rollback. Wait
// listens on one dedicated connection outside the pool, opened on the first
// Wait and reconnected with backoff if it drops; the caller's poll interval
// covers any gap. Options.DisableListen keeps wake-ups in-process.
//
// *DB implements store.Store and passes the shared drivertest suite. The
// transactional enqueue binding and postkeep.NewPostgres follow in later
// PK-50 slices.
package postgres

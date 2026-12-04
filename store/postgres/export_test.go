package postgres

import "github.com/jackc/pgx/v5/pgxpool"

// Pool exposes the driver's pool so tests can seed rows directly and run
// statements on other connections.
func (db *DB) Pool() *pgxpool.Pool { return db.c.pool }

// SetPurgeBatchSize overrides the purge batch size and returns a restore func.
func SetPurgeBatchSize(n int) (restore func()) {
	prev := purgeBatchSize
	purgeBatchSize = n
	return func() { purgeBatchSize = prev }
}

// SetAfterPurgeBatch installs a per-batch hook and returns a restore func.
func SetAfterPurgeBatch(fn func(int64)) (restore func()) {
	prev := afterPurgeBatch
	afterPurgeBatch = fn
	return func() { afterPurgeBatch = prev }
}

// SetAfterPurgeLock installs a hook that runs between a purge batch's lock
// and delete statements, and returns a restore func.
func SetAfterPurgeLock(fn func(ids []int64)) (restore func()) {
	prev := afterPurgeLock
	afterPurgeLock = fn
	return func() { afterPurgeLock = prev }
}

// SetAfterListen installs a hook that runs each time a LISTEN connection is
// ready, and returns a restore func.
func SetAfterListen(fn func()) (restore func()) {
	prev := afterListen
	afterListen = fn
	return func() { afterListen = prev }
}

// SetRescueBatchSize overrides the RescueExpired batch size and returns a
// restore func.
func SetRescueBatchSize(n int) (restore func()) {
	prev := rescueBatchSize
	rescueBatchSize = n
	return func() { rescueBatchSize = prev }
}

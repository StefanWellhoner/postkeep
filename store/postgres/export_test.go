package postgres

import "github.com/jackc/pgx/v5/pgxpool"

// Pool exposes the driver's pool so tests can seed rows (such as jobs) that
// this slice's public API cannot create yet.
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

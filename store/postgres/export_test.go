package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
)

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

// ApplyMigrationsThroughForTest creates the postkeep schema on conn and
// applies migrations up to and including version through, so tests can seed a
// database at an older schema before OpenDB migrates it the rest of the way.
func ApplyMigrationsThroughForTest(ctx context.Context, conn *pgx.Conn, through int64) error {
	migs, err := migrate.FromFS(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	var keep []migrate.Migration
	for _, m := range migs {
		if m.Version <= through {
			keep = append(keep, m)
		}
	}
	if _, err := conn.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+DefaultSchema); err != nil {
		return err
	}
	return migrate.ApplySession(ctx, pgxSession{conn}, keep, migrate.WithDollarPlaceholders(), migrate.WithSchema(DefaultSchema))
}

// SetLockTimeout overrides the SET LOCAL lock_timeout of migration
// transactions (a Postgres interval literal such as "2s") and returns a
// restore func.
func SetLockTimeout(d string) (restore func()) {
	prev := lockTimeout
	lockTimeout = d
	return func() { lockTimeout = prev }
}

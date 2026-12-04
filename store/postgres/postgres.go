package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// schemaName is the fixed Postgres schema that holds every Postkeep object,
// including the migrator's version table (ADR-0006, D3).
const schemaName = "postkeep"

// migrationLockKey is the pg_advisory_lock key held while migrating, so
// several processes starting at once apply each migration exactly once.
// The value is arbitrary but fixed; it spells "pkmigrat" in ASCII.
const migrationLockKey int64 = 0x706b6d6967726174

// Defaults applied by OpenDB when the matching Options field is zero.
const (
	DefaultMaxConns       int32 = 4
	DefaultMaxBodyBytes         = 1 << 20  // 1 MiB, as in store/sqlite
	DefaultMaxHeaderBytes       = 64 << 10 // 64 KiB, as in store/sqlite

	defaultListLimit = 50
	maxListLimit     = 1000
)

// Options configures OpenDB. The zero value is valid with a non-empty DSN.
type Options struct {
	// Pool, when set, is an application-owned pool the driver shares instead
	// of opening its own. The DSN passed to OpenDB must then be empty, and
	// Close leaves the pool open.
	Pool *pgxpool.Pool
	// MaxConns caps the pool the driver opens from the DSN. Zero means
	// DefaultMaxConns. It is ignored when Pool is set.
	MaxConns int32
	// MaxBodyBytes caps Event.Body; larger inserts fail with
	// store.ErrBodyTooLarge. Zero means DefaultMaxBodyBytes; negative
	// disables the cap.
	MaxBodyBytes int64
	// MaxHeaderBytes caps the length of Event.Headers encoded as JSON by Go,
	// measured the same way as store/sqlite. Larger inserts fail with
	// store.ErrHeadersTooLarge. Zero means DefaultMaxHeaderBytes; negative
	// disables the cap.
	MaxHeaderBytes int64
	// Now overrides the clock used for timestamps (tests). Nil means
	// time.Now. Values are truncated to microseconds before they are stored.
	Now func() time.Time
	// DisableListen turns off the dedicated LISTEN connection. Wait then
	// wakes only on Notify (and automatic wake-ups) from this process, and
	// work from other processes is found by the caller's poll interval.
	// Use it behind a transaction-mode pooler, which cannot hold LISTEN.
	// Callers must bound every Wait (for example with a poll-interval
	// timeout, as the Client does), because nothing else will end it.
	DisableListen bool
	// OnListenError, if set, receives each error from the LISTEN
	// connection (connect, LISTEN or a dropped connection), so the caller
	// can log it. It runs on its own goroutine, so a slow callback never
	// delays reconnecting, and it must be safe for concurrent use. Errors
	// caused by Close are not reported.
	OnListenError func(error)
}

func (o Options) withDefaults() Options {
	if o.MaxConns <= 0 {
		o.MaxConns = DefaultMaxConns
	}
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if o.MaxHeaderBytes == 0 {
		o.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// DB is the Postgres driver handle. It implements store.Store, plus
// WithReadTx for consistent multi-query reads.
type DB struct {
	session
}

// readTxer matches the optional WithReadTx capability that the library core
// and postkeepd look for.
type readTxer interface {
	WithReadTx(ctx context.Context, fn func(store.Store) error) error
}

// Compile-time checks.
var (
	_ store.Store = (*DB)(nil)
	_ store.Store = (*session)(nil)
	_ readTxer    = (*DB)(nil)
)

// core is the state shared by a DB and every scope derived from it.
type core struct {
	pool    *pgxpool.Pool
	ownPool bool
	opts    Options
	// notify wakes Wait callers in this process; listen feeds it from
	// pg_notify sent by any process. listen is nil with DisableListen.
	notify notifier
	listen *listener
}

// session is the method set behind the store interfaces. For the root handle
// tx is nil and q runs on the pool; inside WithTx or WithReadTx, q runs on
// tx and wake records that the commit should wake claim loops. A session
// from BindTx has external set: the caller owns tx, so wake-ups are sent
// with pg_notify straight away instead of at a commit the driver never sees.
type session struct {
	c        *core
	q        *Queries
	tx       pgx.Tx
	wake     *bool
	external bool
}

// BindTx returns a store scoped to the caller's transaction tx. Writes
// through it, and their wake-ups (pg_notify), become visible to others only
// if the caller commits tx; a rollback discards both. The bound store never
// commits or rolls back tx, and WithTx on it uses savepoints. Once tx has
// ended, every call fails with the pgx error, wrapped. Do not call Wait on
// it, and do not use it after tx ends.
func (db *DB) BindTx(tx pgx.Tx) store.Store {
	return &session{c: db.c, q: New(tx), tx: tx, wake: new(bool), external: true}
}

// OpenDB connects to Postgres, applies pending migrations under an advisory
// lock, and returns the driver handle. Pass either a DSN (the driver opens
// and owns a pool of Options.MaxConns connections) or an empty DSN with
// Options.Pool set (the driver shares the application's pool).
func OpenDB(ctx context.Context, dsn string, opts Options) (*DB, error) {
	switch {
	case opts.Pool != nil && dsn != "":
		return nil, errors.New("postgres: open: set either a DSN or Options.Pool, not both")
	case opts.Pool == nil && dsn == "":
		return nil, errors.New("postgres: open: a DSN or Options.Pool is required")
	}
	opts = opts.withDefaults()

	pool, own := opts.Pool, false
	if pool == nil {
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			// pgx error text never includes the password.
			return nil, fmt.Errorf("postgres: open: parse DSN: %w", err)
		}
		cfg.MaxConns = opts.MaxConns
		if pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
			return nil, fmt.Errorf("postgres: open: %w", err)
		}
		own = true
	}
	c := &core{pool: pool, ownPool: own, opts: opts}
	c.notify.init()
	if !opts.DisableListen {
		c.listen = newListener(pool.Config().ConnConfig, &c.notify, opts.OnListenError)
	}
	db := &DB{session: session{c: c, q: New(pool)}}
	if err := pool.Ping(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("postgres: open: ping: %w", err)
	}
	if err := applyMigrations(ctx, pool); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Close stops the LISTEN connection and closes the pool if OpenDB opened it.
// A shared Options.Pool is left open for its owner.
func (db *DB) Close() error {
	if db.c.listen != nil {
		db.c.listen.stop()
	}
	if db.c.ownPool {
		db.c.pool.Close()
	}
	return nil
}

// applyMigrations runs internal/migrate on one connection borrowed from
// pool. It holds a session-level advisory lock for the whole run, creates the
// postkeep schema if it is missing, and keeps the version table in that
// schema. Every name is schema-qualified, so the connection's search_path is
// never changed and nothing leaks back into a shared application pool. It
// talks to pgx directly rather than through pgx's database/sql adapter, whose
// driver registration would link all of pgx into every program that imports
// the root package (see ADR-0006's binary-size cap).
func applyMigrations(ctx context.Context, pool *pgxpool.Pool) (err error) {
	migs, err := migrate.FromFS(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("postgres: load migrations: %w", err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("postgres: migrate: acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("postgres: migrate: lock: %w", err)
	}
	defer func() {
		// Use a fresh context so a cancelled ctx still releases the lock.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, uerr := conn.Exec(uctx, "SELECT pg_advisory_unlock($1)", migrationLockKey); uerr != nil {
			err = errors.Join(err, fmt.Errorf("postgres: migrate: unlock: %w", uerr))
		}
	}()

	// CREATE SCHEMA needs CREATE on the database even with IF NOT EXISTS, so
	// look first: a DBA may have created the schema for a less privileged role.
	var exists bool
	if err := conn.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)", schemaName,
	).Scan(&exists); err != nil {
		return fmt.Errorf("postgres: migrate: look up schema: %w", err)
	}
	if !exists {
		if _, err := conn.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+schemaName); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == pgInsufficientPrivilege {
				return fmt.Errorf("postgres: migrate: schema %s is missing and this role may not create it; "+
					"ask a DBA to create it with this role as owner (CREATE SCHEMA %s AUTHORIZATION <role>), "+
					"see docs/postgres.md: %w", schemaName, schemaName, err)
			}
			return fmt.Errorf("postgres: migrate: create schema %s: %w", schemaName, err)
		}
	}
	sess := pgxSession{conn.Conn()}
	if err := migrate.ApplySession(ctx, sess, migs, migrate.WithDollarPlaceholders(), migrate.WithSchema(schemaName)); err != nil {
		return fmt.Errorf("postgres: migrate: %w", err)
	}
	return nil
}

// pgxQuerier is what pgxSession needs; *pgx.Conn and pgx.Tx both have it.
type pgxQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Begin(ctx context.Context) (pgx.Tx, error)
}

// pgxSession adapts pgx to migrate.Session. Exec without arguments uses the
// simple protocol, so a migration file may hold several statements.
type pgxSession struct{ q pgxQuerier }

func (s pgxSession) Exec(ctx context.Context, query string, args ...any) error {
	_, err := s.q.Exec(ctx, query, args...)
	return err
}

func (s pgxSession) Int64s(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s pgxSession) InTx(ctx context.Context, fn func(migrate.Session) error) error {
	return pgx.BeginFunc(ctx, s.q, func(tx pgx.Tx) error { return fn(pgxSession{tx}) })
}

// now returns the driver clock in UTC, truncated to what timestamptz stores.
func (s *session) now() time.Time { return toDBTime(s.c.opts.Now()) }

// listBound applies defaultN when n is non-positive, then caps at
// maxListLimit.
func listBound(n, defaultN int) int32 {
	if n <= 0 {
		n = defaultN
	}
	return int32(min(n, maxListLimit))
}

func listLimit(n int) int32 {
	switch {
	case n <= 0:
		return defaultListLimit
	case n > maxListLimit:
		return maxListLimit
	}
	return int32(n)
}

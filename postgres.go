package postkeep

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// Postgres is an opaque handle to a Postgres-backed store. Pass it to New.
// The caller owns it and must Close it after Stop: Client never closes a
// store. It exports no store/postgres or sqlc types.
//
// The zero value is not usable: always get a handle from NewPostgres.
// Calling a method on a zero Postgres panics.
type Postgres struct {
	storeBackend
	db *postgres.DB
}

// NewPostgres connects to Postgres, applies every pending schema migration
// (under an advisory lock, so several processes can start at once) and
// returns a handle that implements store.Store. Everything lives in the
// "postkeep" schema. Pass a DSN, or an empty DSN with WithPostgresPool to
// share the application's pool. See docs/postgres.md.
//
// Errors from the dedicated LISTEN connection are logged as warnings through
// the global zerolog logger (github.com/rs/zerolog/log); work keeps moving on
// the Client's poll interval meanwhile.
func NewPostgres(ctx context.Context, dsn string, opts ...PostgresOption) (*Postgres, error) {
	db, err := postgres.OpenDB(ctx, dsn, applyPostgresOptions(opts).options())
	if err != nil {
		return nil, err
	}
	return &Postgres{storeBackend: db, db: db}, nil
}

// Close stops the LISTEN connection and closes the pool if NewPostgres
// opened it. A pool passed with WithPostgresPool is left open. Stop the
// Client first.
func (p *Postgres) Close() error { return p.db.Close() }

// WithReadTx runs fn in a read-only REPEATABLE READ transaction, so the
// timeline API reads one snapshot, as it does on SQLite.
func (p *Postgres) WithReadTx(ctx context.Context, fn func(store.Store) error) error {
	return p.db.WithReadTx(ctx, fn)
}

// bindTx lets Client.EnqueueTx bind the caller's transaction without the
// handle exporting a BindTx of its own.
func (p *Postgres) bindTx(tx pgx.Tx) store.Store { return p.db.BindTx(tx) }

// PostgresOption configures NewPostgres.
type PostgresOption func(*postgresConfig)

// postgresConfig collects option values. Zero fields mean "use the driver
// default".
type postgresConfig struct {
	pool     *pgxpool.Pool
	maxConns int32
	noListen bool
}

// applyPostgresOptions applies opts in order (later options win) and skips
// nil ones.
func applyPostgresOptions(opts []PostgresOption) postgresConfig {
	var cfg postgresConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func (c postgresConfig) options() postgres.Options {
	return postgres.Options{
		Pool:          c.pool,
		MaxConns:      c.maxConns,
		DisableListen: c.noListen,
		OnListenError: logListenError,
	}
}

// logListenError reports LISTEN connection errors. The driver calls it on
// its own goroutine.
func logListenError(err error) {
	log.Warn().Err(err).Msg("postkeep: postgres LISTEN connection failed; falling back to polling until it reconnects")
}

// WithPostgresPool shares the application's pool instead of opening one.
// The DSN passed to NewPostgres must then be empty, Close leaves the pool
// open, and Postkeep's queries take slots from it (the LISTEN connection
// does not).
func WithPostgresPool(pool *pgxpool.Pool) PostgresOption {
	return func(c *postgresConfig) { c.pool = pool }
}

// WithPostgresMaxConns caps the pool NewPostgres opens from the DSN. Zero or
// negative keeps the default (4). It is ignored with WithPostgresPool.
func WithPostgresMaxConns(n int32) PostgresOption {
	return func(c *postgresConfig) { c.maxConns = n }
}

// WithPostgresListen turns the dedicated LISTEN connection on (the default)
// or off. Turn it off behind a pooler in transaction mode, such as
// PgBouncer, which cannot hold LISTEN: wake-ups then stay in-process and
// other processes' work is found by the Client's PollInterval.
func WithPostgresListen(on bool) PostgresOption {
	return func(c *postgresConfig) { c.noListen = !on }
}

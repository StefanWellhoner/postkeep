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
// (under a transaction-level advisory lock, so several processes can start
// at once) unless WithPostgresMigrate(false) is set, and returns a handle
// that implements store.Store. Everything lives in the "postkeep" schema
// unless WithPostgresSchema chooses another. Pass a DSN, or an empty DSN
// with WithPostgresPool to share the application's pool. See docs/postgres.md.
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
	pool        *pgxpool.Pool
	maxConns    int32
	noListen    bool
	schema      string
	skipMigrate bool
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
		Schema:        c.schema,
		SkipMigrate:   c.skipMigrate,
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

// WithPostgresSchema puts every Postkeep object, including the migration
// version table, in the Postgres schema name instead of "postkeep". Names
// are lower-case [a-z_][a-z0-9_]*, at most 48 bytes, and not "public",
// "information_schema" or a name starting with "pg_"; NewPostgres rejects
// others. Wake-ups use the channel "<name>_jobs". search_path is never
// changed. Every process and every EnqueueTx caller that shares the tables
// must use the same schema (ADR-0008 D4).
func WithPostgresSchema(name string) PostgresOption {
	return func(c *postgresConfig) { c.schema = name }
}

// WithPostgresMigrate turns migrations on NewPostgres on (the default) or
// off. Off, NewPostgres runs no DDL, for setups where MigratePostgres runs
// separately as an owner role and the runtime role has no CREATE. It then
// checks the schema version without DDL: NewPostgres fails with a wrapped
// ErrPostgresMigrationsPending when the schema is behind this binary, and
// logs a warning through the global zerolog logger and continues when the
// schema is ahead, so an older replica keeps running during a rolling deploy
// (ADR-0008 D6).
func WithPostgresMigrate(on bool) PostgresOption {
	return func(c *postgresConfig) { c.skipMigrate = !on }
}

// MigratePostgres applies every pending Postgres migration in the schema
// chosen by WithPostgresSchema and reports the ones it applied. It is
// idempotent, and concurrent runs are serialised by a transaction-level
// advisory lock. Pass a DSN, or an empty DSN with WithPostgresPool.
func MigratePostgres(ctx context.Context, dsn string, opts ...PostgresOption) (PostgresMigrationReport, error) {
	r, err := postgres.Migrate(ctx, dsn, applyPostgresOptions(opts).options())
	if err != nil {
		return PostgresMigrationReport{}, err
	}
	return PostgresMigrationReport{Schema: r.Schema, Applied: fromDriverMigrations(r.Applied)}, nil
}

// PostgresMigrationStatus reads the schema version in the schema chosen by
// WithPostgresSchema without running DDL. A missing schema or version table
// means every known migration is pending.
func PostgresMigrationStatus(ctx context.Context, dsn string, opts ...PostgresOption) (PostgresSchemaStatus, error) {
	st, err := postgres.MigrationStatus(ctx, dsn, applyPostgresOptions(opts).options())
	if err != nil {
		return PostgresSchemaStatus{}, err
	}
	return PostgresSchemaStatus{
		Schema:       st.Schema,
		SchemaExists: st.SchemaExists,
		Current:      st.Current,
		Latest:       st.Latest,
		Pending:      fromDriverMigrations(st.Pending),
	}, nil
}

// ErrPostgresSchemaTooNew means the database records a migration version
// newer than any this binary knows, i.e. it was migrated by a newer release.
var ErrPostgresSchemaTooNew = postgres.ErrSchemaTooNew

// ErrPostgresMigrationsPending means the database schema is behind this
// binary: the schema or its version table is missing, or a known migration is
// not applied. NewPostgres returns it, wrapped, when
// WithPostgresMigrate(false) is set. Match it with errors.Is.
var ErrPostgresMigrationsPending = postgres.ErrMigrationsPending

// PostgresMigration names one embedded Postgres migration.
type PostgresMigration struct {
	Version int64
	Name    string
}

// PostgresMigrationReport is the result of MigratePostgres.
type PostgresMigrationReport struct {
	// Schema is the schema that was migrated.
	Schema string
	// Applied lists the migrations this run applied, in order. It is empty
	// when the database was already current.
	Applied []PostgresMigration
}

// PostgresSchemaStatus is the result of PostgresMigrationStatus.
type PostgresSchemaStatus struct {
	// Schema is the schema that was checked.
	Schema string
	// SchemaExists reports whether Schema exists.
	SchemaExists bool
	// Current is the highest applied version, 0 when none is recorded.
	Current int64
	// Latest is the highest version this binary knows.
	Latest int64
	// Pending lists the known migrations that are not recorded, in order.
	Pending []PostgresMigration
}

func fromDriverMigrations(in []postgres.MigrationInfo) []PostgresMigration {
	if len(in) == 0 {
		return nil
	}
	out := make([]PostgresMigration, len(in))
	for i, m := range in {
		out[i] = PostgresMigration{Version: m.Version, Name: m.Name}
	}
	return out
}

// WithPostgresListen turns the dedicated LISTEN connection on (the default)
// or off. Turn it off behind a pooler in transaction mode, such as
// PgBouncer, which cannot hold LISTEN: wake-ups then stay in-process and
// other processes' work is found by the Client's PollInterval.
func WithPostgresListen(on bool) PostgresOption {
	return func(c *postgresConfig) { c.noListen = !on }
}

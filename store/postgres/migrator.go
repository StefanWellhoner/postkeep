package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
)

// ErrSchemaTooNew means the database records a migration version newer than
// any this binary knows, i.e. it was migrated by a newer release.
var ErrSchemaTooNew = migrate.ErrUnknownVersion

// lockTimeout is SET LOCAL lock_timeout in every migration transaction, so
// DDL blocked behind another team's long transaction fails with a clear
// error that can be retried instead of queueing (ADR-0008 D6). It is a var
// only so tests can shorten it.
var lockTimeout = "30s"

// pgLockNotAvailable is raised when lock_timeout expires.
const pgLockNotAvailable = "55P03"

// MigrationInfo names one embedded Postgres migration.
type MigrationInfo struct {
	Version int64
	Name    string
}

// MigrationReport is the result of Migrate.
type MigrationReport struct {
	// Schema is the schema that was migrated (DefaultSchema unless
	// Options.Schema is set).
	Schema string
	// Applied lists the migrations this run applied, in order. It is empty
	// when the database was already current.
	Applied []MigrationInfo
}

// SchemaStatus reports the schema version in the database against the
// migrations this binary knows.
type SchemaStatus struct {
	// Schema is the schema that was checked.
	Schema string
	// SchemaExists reports whether Schema exists.
	SchemaExists bool
	// Current is the highest applied version, 0 when none is recorded or
	// the version table does not exist.
	Current int64
	// Latest is the highest version this binary knows.
	Latest int64
	// Pending lists the known migrations that are not recorded, in order.
	Pending []MigrationInfo
}

// UpToDate reports whether every known migration is applied and the database
// is not ahead of this binary. A status returned by MigrationStatus is never
// ahead, because that case is an error there; the Ahead() term matters for
// statuses from CheckSchemaVersion, which returns them, and for values built
// by hand.
func (s SchemaStatus) UpToDate() bool {
	return s.SchemaExists && len(s.Pending) == 0 && !s.Ahead()
}

// Ahead reports whether the database records a version newer than this
// binary knows, i.e. it was migrated by a newer release. MigrationStatus
// returns a wrapped ErrSchemaTooNew in this case; CheckSchemaVersion and
// OpenDB with SkipMigrate allow it.
func (s SchemaStatus) Ahead() bool {
	return s.Current > s.Latest
}

// Migrate applies every pending Postgres migration in Options.Schema (the
// default schema when empty) and returns the ones it applied. It is
// idempotent. Concurrent calls, from several processes or replicas, are
// serialised by a transaction-level advisory lock, so each migration is
// applied exactly once. Pass a DSN, or an empty DSN with Options.Pool; a
// pool opened here is closed before Migrate returns.
func Migrate(ctx context.Context, dsn string, opts Options) (MigrationReport, error) {
	schema, pool, release, err := migrationPool(ctx, dsn, opts)
	if err != nil {
		return MigrationReport{}, err
	}
	defer release()
	applied, err := migratePool(ctx, pool, schema)
	if err != nil {
		return MigrationReport{}, err
	}
	return MigrationReport{Schema: schema, Applied: applied}, nil
}

// MigrationStatus reads the schema version in Options.Schema without
// running any DDL, so a runtime role without CREATE can call it. A missing
// schema or version table means nothing is applied: Current is 0 and every
// known migration is pending. It returns a wrapped ErrSchemaTooNew
// when the database records a version newer than this binary knows.
//
// It only sees recorded versions above Latest as ahead: a recorded version
// at or below Latest that this binary does not know (for example from a
// branch build) is silently ignored and does not appear in Pending.
func MigrationStatus(ctx context.Context, dsn string, opts Options) (SchemaStatus, error) {
	schema, pool, release, err := migrationPool(ctx, dsn, opts)
	if err != nil {
		return SchemaStatus{}, err
	}
	defer release()
	st, err := readSchemaStatus(ctx, pool, schema)
	if err != nil {
		return SchemaStatus{}, err
	}
	if st.Ahead() {
		return SchemaStatus{}, fmt.Errorf("postgres: migration status: database at version %d: %w", st.Current, ErrSchemaTooNew)
	}
	return st, nil
}

// ErrMigrationsPending means the database schema is behind this binary: the
// schema or its version table is missing, or a known migration is not
// applied. OpenDB returns it, wrapped with the schema and the current and
// wanted versions, when Options.SkipMigrate is set. Match it with errors.Is.
var ErrMigrationsPending = errors.New("postgres: migrations pending")

// CheckSchemaVersion reads the schema version in Options.Schema without
// running DDL and reports whether the schema is behind this binary. It is the
// check OpenDB runs when Options.SkipMigrate is set, and the one postkeepd's
// startup check (PK-101 slice 3) should call instead of reading the version
// itself. Pass a DSN, or an empty DSN with Options.Pool.
//
//   - Behind (the schema or version table is missing, or a known migration is
//     not applied): it returns the status and an error that wraps
//     ErrMigrationsPending and names the schema and the current and wanted
//     versions.
//   - Ahead (the database records a version newer than this binary knows):
//     it returns the status, with Ahead() true, and a nil error, so an older
//     replica keeps running during an expand/contract rolling deploy. OpenDB
//     logs a warning in this case.
//   - Equal: it returns the status and a nil error.
//
// Like MigrationStatus, it only sees recorded versions above Latest as ahead:
// a recorded version at or below Latest that this binary does not know (for
// example from a branch build) is ignored.
func CheckSchemaVersion(ctx context.Context, dsn string, opts Options) (SchemaStatus, error) {
	schema, pool, release, err := migrationPool(ctx, dsn, opts)
	if err != nil {
		return SchemaStatus{}, err
	}
	defer release()
	return checkSchemaVersion(ctx, pool, schema)
}

// checkSchemaVersion is CheckSchemaVersion on an open pool and a validated
// schema.
func checkSchemaVersion(ctx context.Context, pool *pgxpool.Pool, schema string) (SchemaStatus, error) {
	st, err := readSchemaStatus(ctx, pool, schema)
	if err != nil {
		return SchemaStatus{}, err
	}
	if !st.Ahead() && !st.UpToDate() {
		return st, fmt.Errorf("postgres: schema %s is at version %d, this binary needs %d; "+
			"apply the migrations (postgres.Migrate) before opening with SkipMigrate: %w",
			st.Schema, st.Current, st.Latest, ErrMigrationsPending)
	}
	return st, nil
}

// readSchemaStatus reads the schema version in schema from pool without
// running DDL. Unlike MigrationStatus, it does not fail when the database is
// ahead of this binary: it returns the status with Current > Latest.
func readSchemaStatus(ctx context.Context, pool *pgxpool.Pool, schema string) (SchemaStatus, error) {
	migs, err := loadMigrations(schema)
	if err != nil {
		return SchemaStatus{}, err
	}
	st := SchemaStatus{Schema: schema}
	if len(migs) > 0 {
		st.Latest = migs[len(migs)-1].Version
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return SchemaStatus{}, fmt.Errorf("postgres: migration status: acquire connection: %w", err)
	}
	defer conn.Release()

	var tableExists bool
	if err := conn.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1),
		       EXISTS (SELECT 1 FROM pg_catalog.pg_class c
		               JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		               WHERE n.nspname = $1 AND c.relname = 'schema_migrations' AND c.relkind IN ('r', 'p'))`,
		schema).Scan(&st.SchemaExists, &tableExists); err != nil {
		return SchemaStatus{}, fmt.Errorf("postgres: migration status: look up schema: %w", err)
	}
	var applied []int64
	if tableExists {
		applied, err = pgxSession{conn.Conn()}.Int64s(ctx,
			"SELECT version FROM "+quoteIdent(schema)+`.schema_migrations ORDER BY version`)
		if err != nil {
			return SchemaStatus{}, fmt.Errorf("postgres: migration status: read versions: %w", err)
		}
	}
	if len(applied) > 0 {
		st.Current = applied[len(applied)-1]
	}
	for _, m := range migs {
		if _, ok := slices.BinarySearch(applied, m.Version); !ok {
			st.Pending = append(st.Pending, MigrationInfo{Version: m.Version, Name: m.Name})
		}
	}
	return st, nil
}

// migrationPool validates the schema and returns a pool for the migration
// helpers, plus a release func that closes a pool opened here.
func migrationPool(ctx context.Context, dsn string, opts Options) (string, *pgxpool.Pool, func(), error) {
	noop := func() {}
	switch {
	case opts.Pool != nil && dsn != "":
		return "", nil, noop, errors.New("postgres: set either a DSN or Options.Pool, not both")
	case opts.Pool == nil && dsn == "":
		return "", nil, noop, errors.New("postgres: a DSN or Options.Pool is required")
	}
	schema, err := normalizeSchema(opts.Schema)
	if err != nil {
		return "", nil, noop, err
	}
	if opts.Pool != nil {
		return schema, opts.Pool, noop, nil
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return "", nil, noop, fmt.Errorf("postgres: parse DSN: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return "", nil, noop, fmt.Errorf("postgres: connect: %w", err)
	}
	return schema, pool, pool.Close, nil
}

// loadMigrations loads the embedded migrations and rewrites their schema
// qualifier for a non-default schema.
func loadMigrations(schema string) ([]migrate.Migration, error) {
	migs, err := migrate.FromFS(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("postgres: load migrations: %w", err)
	}
	rw := newSchemaRewriter(schema)
	for i := range migs {
		migs[i].SQL = rw.rewrite(migs[i].SQL)
	}
	return migs, nil
}

func migrateOptions(schema string) []migrate.Option {
	return []migrate.Option{
		migrate.WithDollarPlaceholders(),
		migrate.WithSchema(schema),
		migrate.WithQuotedIdentifiers(),
		migrate.WithSkipVersionTableCreate(),
	}
}

// migratePool runs the migrations for schema on one connection borrowed from
// pool and returns the migrations it applied.
//
// Every transaction it runs, the bootstrap and each migration, starts with
// SET LOCAL lock_timeout and pg_advisory_xact_lock, and the applied versions
// are read again once the lock is held. A transaction-level lock is released
// at commit or rollback, so it cannot leak into a pool or through a pooler,
// and it shares the key with the session-level lock older binaries take
// (ADR-0008 D6). The bootstrap, which creates the schema if it is missing and
// the version table, sits under the lock because concurrent
// CREATE SCHEMA IF NOT EXISTS can fail on the catalog's unique index.
//
// Every name is schema-qualified and quoted, so the connection's search_path
// is never changed and nothing leaks back into a shared application pool. It
// talks to pgx directly rather than through pgx's database/sql adapter, whose
// driver registration would link all of pgx into every program that imports
// the root package (see ADR-0006's binary-size cap).
func migratePool(ctx context.Context, pool *pgxpool.Pool, schema string) ([]MigrationInfo, error) {
	migs, err := loadMigrations(schema)
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("postgres: migrate: acquire connection: %w", err)
	}
	defer conn.Release()

	if err := bootstrap(ctx, conn.Conn(), schema); err != nil {
		return nil, err
	}

	sess := pgxSession{conn.Conn()}
	key := lockKeyForSchema(schema)
	var applied []MigrationInfo
	mopts := append(migrateOptions(schema),
		migrate.WithBeforeTx(func(ctx context.Context, tx migrate.Session) error {
			return prepareMigrationTx(ctx, tx, key)
		}),
		migrate.WithOnApplied(func(m migrate.Migration) {
			applied = append(applied, MigrationInfo{Version: m.Version, Name: m.Name})
		}),
	)
	if err := migrate.ApplySession(ctx, sess, migs, mopts...); err != nil {
		return nil, fmt.Errorf("postgres: migrate: %w", err)
	}
	return applied, nil
}

// prepareMigrationTx runs at the start of a migration or bootstrap
// transaction: SET LOCAL lock_timeout, then the transaction-level lock.
func prepareMigrationTx(ctx context.Context, tx migrate.Session, key int64) error {
	if err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+lockTimeout+"'"); err != nil {
		return fmt.Errorf("postgres: migrate: set lock_timeout: %w", err)
	}
	if err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", key); err != nil {
		return lockErr(err)
	}
	return nil
}

func lockErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgLockNotAvailable {
		return fmt.Errorf("postgres: migrate: timed out after %s waiting for the migration lock; "+
			"another migration or a long transaction holds it, retry: %w", lockTimeout, err)
	}
	return fmt.Errorf("postgres: migrate: lock: %w", err)
}

// bootstrap creates the schema if it is missing and the version table, in
// one transaction under the migration lock.
func bootstrap(ctx context.Context, conn *pgx.Conn, schema string) error {
	key := lockKeyForSchema(schema)
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if err := prepareMigrationTx(ctx, pgxSession{tx}, key); err != nil {
			return err
		}
		// CREATE SCHEMA needs CREATE on the database even with IF NOT EXISTS,
		// so look first: a DBA may have created the schema for a less
		// privileged role.
		var exists bool
		if err := tx.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)", schema,
		).Scan(&exists); err != nil {
			return fmt.Errorf("postgres: migrate: look up schema: %w", err)
		}
		if !exists {
			if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+quoteIdent(schema)); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == pgInsufficientPrivilege {
					return fmt.Errorf("postgres: migrate: schema %s is missing and this role may not create it; "+
						"ask a DBA to create it with this role as owner (CREATE SCHEMA %s AUTHORIZATION <role>), "+
						"see docs/postgres.md: %w", schema, schema, err)
				}
				return fmt.Errorf("postgres: migrate: create schema %s: %w", schema, err)
			}
		}
		return migrate.CreateVersionTable(ctx, pgxSession{tx}, migrateOptions(schema)...)
	})
	if err != nil {
		return err
	}
	return nil
}

// logSchemaAhead warns that the database schema is newer than this binary.
// It uses the global zerolog logger, as the root package does for LISTEN
// errors.
func logSchemaAhead(st SchemaStatus) {
	log.Warn().
		Str("schema", st.Schema).
		Int64("database_version", st.Current).
		Int64("binary_version", st.Latest).
		Msg("postgres: database schema is newer than this binary knows; continuing, " +
			"so an older replica keeps running during a rolling deploy")
}

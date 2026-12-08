// Package migrate is Postkeep's small in-house schema migrator. Drivers embed
// versioned SQL under their own trees and apply them at startup; this package
// tracks applied versions without depending on goose or similar tools.
//
// Only "up" migrations exist: a migration is identified by a positive Version,
// applied once in ascending order, and recorded in a version table. Each
// migration runs in its own transaction together with its version row, so a
// failure leaves the database at the previous version. The package uses only
// portable SQL; drivers whose placeholders are not "?" pass WithDollarPlaceholders,
// and drivers that keep their tables in a named schema pass WithSchema.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultTable is the name of the table that records applied versions.
const DefaultTable = "schema_migrations"

// Migration is one versioned, forward-only schema change.
type Migration struct {
	Version int64  // positive and unique; applied in ascending order
	Name    string // human label, e.g. "init"
	SQL     string // one or more statements the driver can Exec in one call
}

// ErrUnknownVersion means the database records a version newer than any
// migration this binary knows, i.e. it was migrated by a newer release.
var ErrUnknownVersion = errors.New("migrate: database has unknown newer version")

// Option configures Apply.
type Option func(*config)

type config struct {
	table  string
	schema string
	dollar bool
	now    func() time.Time

	skipCreate bool
	quote      bool
	beforeTx   func(ctx context.Context, tx Session) error
	onApplied  func(m Migration)
}

// DB is the subset of database/sql that the migrator needs. *sql.DB and
// *sql.Conn both satisfy it; a driver that must hold a session-level lock
// around Apply passes a single *sql.Conn.
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// WithTable overrides the version table name (default DefaultTable). The name
// must be a plain SQL identifier.
func WithTable(name string) Option { return func(c *config) { c.table = name } }

// WithSchema qualifies the version table with schema, e.g. "postkeep" makes
// it postkeep.schema_migrations. The name must be a plain SQL identifier and
// the schema must already exist. Empty means unqualified (the default).
func WithSchema(name string) Option { return func(c *config) { c.schema = name } }

// WithDollarPlaceholders switches bind parameters from "?" to "$1, $2…"
// (Postgres-style drivers).
func WithDollarPlaceholders() Option { return func(c *config) { c.dollar = true } }

// WithSkipVersionTableCreate stops ApplySession from creating the version
// table. The caller creates it first, for example store/postgres in its
// bootstrap transaction under the migration lock, so a runtime role without
// CREATE never runs CREATE TABLE IF NOT EXISTS (Postgres checks the privilege
// even when the table exists).
func WithSkipVersionTableCreate() Option { return func(c *config) { c.skipCreate = true } }

// WithBeforeTx runs fn at the start of each migration's transaction, before
// the applied-version re-check. store/postgres uses it to set lock_timeout
// and take the transaction-level migration lock.
func WithBeforeTx(fn func(ctx context.Context, tx Session) error) Option {
	return func(c *config) { c.beforeTx = fn }
}

// WithQuotedIdentifiers writes the version table and its schema as
// double-quoted identifiers, so a schema named like a reserved word (for
// example "user") works. store/postgres always passes it.
func WithQuotedIdentifiers() Option { return func(c *config) { c.quote = true } }

// WithOnApplied calls fn for each migration that this ApplySession call
// applied and committed. Migrations another concurrent caller applied are not
// reported.
func WithOnApplied(fn func(m Migration)) Option { return func(c *config) { c.onApplied = fn } }

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Session is a driver-neutral connection for ApplySession, for drivers that
// do not go through database/sql. store/postgres uses it with pgx directly:
// linking pgx's database/sql adapter would put the whole Postgres driver into
// every program that imports the root package, postkeepd included.
type Session interface {
	// Exec runs a statement. Without args it may hold several statements.
	Exec(ctx context.Context, query string, args ...any) error
	// Int64s runs a query whose rows are one integer column.
	Int64s(ctx context.Context, query string, args ...any) ([]int64, error)
	// InTx runs fn in one transaction, committing if fn returns nil.
	InTx(ctx context.Context, fn func(Session) error) error
}

// Apply creates the version table if needed and applies every migration whose
// Version is not yet recorded, in ascending Version order. It returns
// ErrUnknownVersion (wrapped) when the database is ahead of migrations.
func Apply(ctx context.Context, db DB, migrations []Migration, opts ...Option) error {
	return ApplySession(ctx, sqlSession{db}, migrations, opts...)
}

// ApplySession is Apply over a Session.
func ApplySession(ctx context.Context, s Session, migrations []Migration, opts ...Option) error {
	cfg, err := newConfig(opts)
	if err != nil {
		return err
	}
	migs, err := sorted(migrations)
	if err != nil {
		return err
	}

	if !cfg.skipCreate {
		if err := CreateVersionTable(ctx, s, opts...); err != nil {
			return err
		}
	}

	applied, err := appliedVersions(ctx, s, cfg)
	if err != nil {
		return err
	}
	if len(applied) > 0 {
		newest := applied[len(applied)-1]
		if len(migs) == 0 || newest > migs[len(migs)-1].Version {
			return fmt.Errorf("migrate: database at version %d: %w", newest, ErrUnknownVersion)
		}
	}

	for _, m := range migs {
		if _, ok := slices.BinarySearch(applied, m.Version); ok {
			continue
		}
		if err := applyOne(ctx, s, cfg, m); err != nil {
			return err
		}
	}
	return nil
}

// Applied returns the recorded versions in ascending order. The version table
// must already exist (Apply creates it).
func Applied(ctx context.Context, db DB, opts ...Option) ([]int64, error) {
	cfg, err := newConfig(opts)
	if err != nil {
		return nil, err
	}
	return appliedVersions(ctx, sqlSession{db}, cfg)
}

// CreateVersionTable creates the version table if it does not exist.
func CreateVersionTable(ctx context.Context, s Session, opts ...Option) error {
	cfg, err := newConfig(opts)
	if err != nil {
		return err
	}
	create := "CREATE TABLE IF NOT EXISTS " + cfg.qualified() + ` (
	version    BIGINT PRIMARY KEY,
	name       TEXT   NOT NULL,
	applied_at BIGINT NOT NULL
)`
	if err := s.Exec(ctx, create); err != nil {
		return fmt.Errorf("migrate: create %s: %w", cfg.qualified(), err)
	}
	return nil
}

func appliedVersions(ctx context.Context, s Session, cfg config) ([]int64, error) {
	out, err := s.Int64s(ctx, "SELECT version FROM "+cfg.qualified()+" ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("migrate: read versions: %w", err)
	}
	return out, nil
}

func newConfig(opts []Option) (config, error) {
	cfg := config{table: DefaultTable, now: time.Now}
	for _, o := range opts {
		o(&cfg)
	}
	if !identRE.MatchString(cfg.table) {
		return config{}, fmt.Errorf("migrate: invalid table name %q", cfg.table)
	}
	if cfg.schema != "" && !identRE.MatchString(cfg.schema) {
		return config{}, fmt.Errorf("migrate: invalid schema name %q", cfg.schema)
	}
	return cfg, nil
}

// qualified is the version table name, schema-qualified when WithSchema is set.
func (c config) qualified() string {
	table := c.ident(c.table)
	if c.schema == "" {
		return table
	}
	return c.ident(c.schema) + "." + table
}

// ident quotes name as a SQL identifier when WithQuotedIdentifiers is set.
// Names are validated as plain identifiers, so they never contain a quote.
func (c config) ident(name string) string {
	if !c.quote {
		return name
	}
	return `"` + name + `"`
}

func applyOne(ctx context.Context, s Session, cfg config, m Migration) error {
	applied := false
	err := s.InTx(ctx, func(tx Session) error {
		if cfg.beforeTx != nil {
			if err := cfg.beforeTx(ctx, tx); err != nil {
				return fmt.Errorf("migrate: before %d_%s: %w", m.Version, m.Name, err)
			}
		}
		// Re-check under the transaction so concurrent starters do not
		// double-apply (SQLite drivers begin write transactions IMMEDIATE,
		// serializing this; Postgres callers hold an advisory lock).
		q := "SELECT COUNT(*) FROM " + cfg.qualified() + " WHERE version = " + ph(cfg, 1)
		n, err := tx.Int64s(ctx, q, m.Version)
		if err != nil || len(n) != 1 {
			return fmt.Errorf("migrate: check %d_%s: %w", m.Version, m.Name, errors.Join(err, errOneRow(len(n))))
		}
		if n[0] > 0 {
			return nil
		}
		if err := tx.Exec(ctx, m.SQL); err != nil {
			return fmt.Errorf("migrate: apply %d_%s: %w", m.Version, m.Name, err)
		}
		ins := "INSERT INTO " + cfg.qualified() + " (version, name, applied_at) VALUES (" +
			ph(cfg, 1) + ", " + ph(cfg, 2) + ", " + ph(cfg, 3) + ")"
		if err := tx.Exec(ctx, ins, m.Version, m.Name, cfg.now().UTC().UnixNano()); err != nil {
			return fmt.Errorf("migrate: record %d_%s: %w", m.Version, m.Name, err)
		}
		applied = true
		return nil
	})
	if err == nil && applied && cfg.onApplied != nil {
		cfg.onApplied(m)
	}
	return err
}

func errOneRow(n int) error {
	if n == 1 {
		return nil
	}
	return fmt.Errorf("got %d rows, want 1", n)
}

// sqlSession adapts database/sql to Session.
type sqlSession struct{ db DB }

func (s sqlSession) Exec(ctx context.Context, query string, args ...any) error {
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

func (s sqlSession) Int64s(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanInt64s(rows)
}

func (s sqlSession) InTx(ctx context.Context, fn func(Session) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(sqlTxSession{tx}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("migrate: commit: %w", err)
	}
	return nil
}

// sqlTxSession is a Session inside a database/sql transaction.
type sqlTxSession struct{ tx *sql.Tx }

func (s sqlTxSession) Exec(ctx context.Context, query string, args ...any) error {
	_, err := s.tx.ExecContext(ctx, query, args...)
	return err
}

func (s sqlTxSession) Int64s(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanInt64s(rows)
}

func (s sqlTxSession) InTx(context.Context, func(Session) error) error {
	return errors.New("migrate: nested transactions are not supported")
}

func scanInt64s(rows *sql.Rows) ([]int64, error) {
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func ph(cfg config, i int) string {
	if cfg.dollar {
		return "$" + strconv.Itoa(i)
	}
	return "?"
}

func sorted(in []Migration) ([]Migration, error) {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b Migration) int {
		switch {
		case a.Version < b.Version:
			return -1
		case a.Version > b.Version:
			return 1
		}
		return 0
	})
	for i, m := range out {
		if m.Version <= 0 {
			return nil, fmt.Errorf("migrate: version %d (%q) must be positive", m.Version, m.Name)
		}
		if i > 0 && out[i-1].Version == m.Version {
			return nil, fmt.Errorf("migrate: duplicate version %d (%q, %q)", m.Version, out[i-1].Name, m.Name)
		}
		if strings.TrimSpace(m.SQL) == "" {
			return nil, fmt.Errorf("migrate: version %d (%q) has empty SQL", m.Version, m.Name)
		}
	}
	return out, nil
}

var fileRE = regexp.MustCompile(`^(\d+)_([A-Za-z0-9_-]+)\.sql$`)

// FromFS loads migrations from files named "<version>_<name>.sql" in dir of
// fsys (typically an embed.FS). Other files are ignored.
func FromFS(fsys fs.FS, dir string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("migrate: read %s: %w", dir, err)
	}
	var out []Migration
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := fileRE.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("migrate: parse version in %s: %w", e.Name(), err)
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("migrate: read %s: %w", e.Name(), err)
		}
		out = append(out, Migration{Version: v, Name: m[2], SQL: string(b)})
	}
	return sorted(out)
}

// ErrPending means the database is missing one or more of the migrations
// this binary knows (including when the version table does not exist yet).
var ErrPending = errors.New("migrate: pending migrations")

// EnsureApplied reports whether every migration has been recorded. It
// returns a wrapped ErrPending when the version table is missing or a
// version has not been applied, and ErrUnknownVersion when the database
// is ahead of this binary.
func EnsureApplied(ctx context.Context, db DB, migrations []Migration, opts ...Option) error {
	migs, err := sorted(migrations)
	if err != nil {
		return err
	}
	applied, err := Applied(ctx, db, opts...)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrPending, err)
	}
	if len(applied) > 0 && (len(migs) == 0 || applied[len(applied)-1] > migs[len(migs)-1].Version) {
		return fmt.Errorf("migrate: database at version %d: %w", applied[len(applied)-1], ErrUnknownVersion)
	}
	for _, m := range migs {
		if _, ok := slices.BinarySearch(applied, m.Version); !ok {
			return fmt.Errorf("%w: missing version %d (%s)", ErrPending, m.Version, m.Name)
		}
	}
	return nil
}

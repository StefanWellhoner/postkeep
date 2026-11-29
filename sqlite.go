package postkeep

import (
	"context"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// storeBackend names the embedded store.Store without exporting a field, so
// SQLite gets the store.Store method set but exposes no driver type.
type storeBackend = store.Store

// SQLite is an opaque handle to a SQLite-backed store. Pass it to New. The
// caller owns it and must Close it after Stop: Client never closes a store.
// It exports no store/sqlite or sqlc types.
//
// The zero value is not usable: always get a handle from NewSQLite. Calling a
// method on a zero SQLite panics.
type SQLite struct {
	storeBackend
	db *sqlite.DB
}

// Compile-time check that the handle can be passed to New.
var _ store.Store = (*SQLite)(nil)

// NewSQLite opens (creating if needed) the SQLite database at path, applies
// pragmas and every pending schema migration, and returns a handle that
// implements store.Store. It wraps sqlite.OpenDB and follows its rules: path
// must be a file path (empty, ":memory:" and "mode=memory" paths are
// rejected, as is a path containing '?'), and migrations always run on open.
//
// Omitted options keep the sqlite.OpenDB defaults: a 1 MiB body cap, a 64 KiB
// header cap, a 5 s busy timeout and 4 read connections.
func NewSQLite(ctx context.Context, path string, opts ...SQLiteOption) (*SQLite, error) {
	db, err := sqlite.OpenDB(ctx, path, applySQLiteOptions(opts).options())
	if err != nil {
		return nil, err
	}
	return &SQLite{storeBackend: db, db: db}, nil
}

// Close closes the reader pool and the writer connection. Stop the Client
// first.
func (s *SQLite) Close() error { return s.db.Close() }

// IncrementalVacuum returns up to pages free pages to the filesystem
// (PRAGMA incremental_vacuum); pages <= 0 frees the whole freelist. It is
// SQLite-specific and pairs with retention purges: the Client's retention loop
// calls it after each purge with a bounded page count
// (retention.DefaultVacuumPages), and you can call it yourself after your own
// PurgeOlderThan.
func (s *SQLite) IncrementalVacuum(ctx context.Context, pages int) error {
	return s.db.IncrementalVacuum(ctx, pages)
}

// SQLiteOption configures NewSQLite.
type SQLiteOption func(*sqliteConfig)

// sqliteConfig collects option values. Zero fields mean "use the driver
// default".
type sqliteConfig struct {
	maxBodyBytes   int64
	maxHeaderBytes int64
	busyTimeout    time.Duration
	readConns      int
}

// applySQLiteOptions applies opts in order (later options win) and skips nil
// ones.
func applySQLiteOptions(opts []SQLiteOption) sqliteConfig {
	var cfg sqliteConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func (c sqliteConfig) options() sqlite.Options {
	return sqlite.Options{
		MaxBodyBytes:   c.maxBodyBytes,
		MaxHeaderBytes: c.maxHeaderBytes,
		BusyTimeout:    c.busyTimeout,
		ReadConns:      c.readConns,
	}
}

// WithSQLiteMaxBodyBytes caps the size of a stored event body; larger inserts fail
// with store.ErrBodyTooLarge. Zero keeps the default (1 MiB); a negative
// value disables the cap.
func WithSQLiteMaxBodyBytes(n int64) SQLiteOption {
	return func(c *sqliteConfig) { c.maxBodyBytes = n }
}

// WithSQLiteMaxHeaderBytes caps the encoded JSON size of a stored event's headers;
// larger inserts fail with store.ErrHeadersTooLarge. Zero keeps the default
// (64 KiB); a negative value disables the cap.
func WithSQLiteMaxHeaderBytes(n int64) SQLiteOption {
	return func(c *sqliteConfig) { c.maxHeaderBytes = n }
}

// WithSQLiteBusyTimeout sets how long a connection waits on a locked
// database before failing with SQLITE_BUSY. Zero or negative keeps the
// default (5 s).
func WithSQLiteBusyTimeout(d time.Duration) SQLiteOption {
	return func(c *sqliteConfig) { c.busyTimeout = d }
}

// WithSQLiteReadConns sets the size of the read-only connection pool. Zero or
// negative keeps the default (4).
func WithSQLiteReadConns(n int) SQLiteOption {
	return func(c *sqliteConfig) { c.readConns = n }
}

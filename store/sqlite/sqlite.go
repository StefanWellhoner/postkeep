package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Defaults applied by Open when the matching Options field is zero.
const (
	DefaultMaxBodyBytes   = 1 << 20  // 1 MiB
	DefaultMaxHeaderBytes = 64 << 10 // 64 KiB
	DefaultBusyTimeout    = 5 * time.Second
	DefaultReadConns      = 4

	defaultListLimit   = 50
	maxListLimit       = 1000
	defaultMaxAttempts = 1
)

// Options configures Open. The zero value is valid.
type Options struct {
	// MaxBodyBytes caps Event.Body; larger inserts fail with store.ErrBodyTooLarge.
	// Zero means DefaultMaxBodyBytes; negative disables the cap.
	MaxBodyBytes int64
	// MaxHeaderBytes caps the encoded JSON length of Event.Headers
	// (including pseudo-headers such as :method and :path). Larger inserts
	// fail with store.ErrHeadersTooLarge before any row is written.
	// Zero means DefaultMaxHeaderBytes (64 KiB); negative disables the cap.
	MaxHeaderBytes int64
	// BusyTimeout is how long a connection waits on a locked database before
	// failing with SQLITE_BUSY. Zero means DefaultBusyTimeout.
	BusyTimeout time.Duration
	// ReadConns is the size of the read-only connection pool. Zero means
	// DefaultReadConns.
	ReadConns int
	// Now overrides the clock used for timestamps (tests). Nil means time.Now.
	Now func() time.Time
}

func (o Options) withDefaults() Options {
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if o.MaxHeaderBytes == 0 {
		o.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if o.BusyTimeout <= 0 {
		o.BusyTimeout = DefaultBusyTimeout
	}
	if o.ReadConns <= 0 {
		o.ReadConns = DefaultReadConns
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// DB is the SQLite implementation of store.Store. It also exposes
// SQLite-only maintenance (IncrementalVacuum) and Close, which are not part of
// store.Store.
type DB struct {
	session
}

// Compile-time checks that the concrete types satisfy the store contracts.
// *session is what WithTx hands to callers; *DB embeds it for the root handle.
var (
	_ store.Store      = (*DB)(nil)
	_ store.Store      = (*session)(nil)
	_ store.EventStore = (*session)(nil)
	_ store.JobStore   = (*session)(nil)
	_ store.QueueStore = (*session)(nil)
	_ store.Notifier   = (*session)(nil)
)

// core is the state shared by a DB and every transaction scope derived from it.
type core struct {
	writer *sql.DB // MaxOpenConns=1; BEGIN IMMEDIATE
	reader *sql.DB // read-only pool
	rq     *Queries
	opts   Options
	notify notifier
}

// Open opens (creating if needed) the SQLite database at path, applies
// pragmas and pending migrations, and returns it as a store.Store. Use OpenDB
// to get the concrete *DB (for Close and IncrementalVacuum).
func Open(ctx context.Context, path string, opts Options) (store.Store, error) {
	db, err := OpenDB(ctx, path, opts)
	if err != nil {
		return nil, err
	}
	return db, nil
}

// OpenDB is Open returning the concrete driver type.
func OpenDB(ctx context.Context, path string, opts Options) (*DB, error) {
	if path == "" || strings.HasPrefix(path, ":memory:") || strings.Contains(path, "mode=memory") {
		return nil, fmt.Errorf("sqlite: open: a file path is required (got %q); in-memory databases cannot share a writer and read pool", path)
	}
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("sqlite: open: path %q must not contain '?'", path)
	}
	opts = opts.withDefaults()
	busy := strconv.FormatInt(opts.BusyTimeout.Milliseconds(), 10)

	wp := url.Values{}
	wp.Set("_busy_timeout", busy)
	wp.Set("_auto_vacuum", "incremental") // only takes effect on a new file
	wp.Set("_journal_mode", "WAL")
	wp.Set("_synchronous", "NORMAL")
	wp.Set("_foreign_keys", "on")
	wp.Set("_txlock", "immediate")
	writer, err := sql.Open("sqlite", path+"?"+wp.Encode())
	if err != nil {
		return nil, fmt.Errorf("sqlite: open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	writer.SetConnMaxLifetime(0)
	writer.SetConnMaxIdleTime(0)

	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("sqlite: open writer: %w", err)
	}
	migs, err := migrate.FromFS(migrationsFS, "migrations")
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("sqlite: load migrations: %w", err)
	}
	if err := migrate.Apply(ctx, writer, migs); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("sqlite: migrate: %w", err)
	}

	rp := url.Values{}
	rp.Set("_busy_timeout", busy)
	rp.Set("_foreign_keys", "on")
	rp.Set("_query_only", "on")
	reader, err := sql.Open("sqlite", path+"?"+rp.Encode())
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("sqlite: open reader: %w", err)
	}
	reader.SetMaxOpenConns(opts.ReadConns)
	reader.SetMaxIdleConns(opts.ReadConns)
	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("sqlite: open reader: %w", err)
	}

	c := &core{writer: writer, reader: reader, rq: New(reader), opts: opts}
	c.notify.init()
	return &DB{session: session{c: c}}, nil
}

// Close closes the reader pool and the writer connection.
func (db *DB) Close() error {
	return errors.Join(db.c.reader.Close(), db.c.writer.Close())
}

// IncrementalVacuum returns up to pages free pages to the filesystem
// (PRAGMA incremental_vacuum). pages <= 0 frees the whole freelist. It is a
// SQLite-only maintenance hook meant to be called periodically by the caller,
// e.g. after PurgeOlderThan. The retention loop passes a bounded page count
// (retention.DefaultVacuumPages) so a large freelist cannot stall the writer.
func (db *DB) IncrementalVacuum(ctx context.Context, pages int) error {
	q := "PRAGMA incremental_vacuum"
	if pages > 0 {
		q += "(" + strconv.Itoa(pages) + ")"
	}
	// The pragma frees one page per step; drain the rows so it runs to completion.
	rows, err := db.c.writer.QueryContext(ctx, q)
	if err != nil {
		return fmt.Errorf("sqlite: incremental vacuum: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: incremental vacuum: %w", err)
	}
	return nil
}

// session is the method set behind store.Store. The root session (tx == nil)
// reads from the read pool and runs each write in its own BEGIN IMMEDIATE
// transaction; a transaction scope (tx != nil) runs everything on tx and defers
// wake-ups until commit.
type session struct {
	c    *core
	tx   *sql.Tx
	q    *Queries // bound to tx when tx != nil
	wake *bool    // set by writes in a tx scope; broadcast after commit
}

func (s *session) now() time.Time { return s.c.opts.Now().UTC() }

// read returns the query set for reads: the open transaction (read-your-writes)
// or the read pool.
func (s *session) read() *Queries {
	if s.tx != nil {
		return s.q
	}
	return s.c.rq
}

// write runs fn in a write transaction. fn sets *wake when committed changes
// should wake claim loops.
func (s *session) write(ctx context.Context, fn func(q *Queries, wake *bool) error) error {
	if s.tx != nil {
		return fn(s.q, s.wake)
	}
	var wake bool
	err := s.c.inTx(ctx, func(tx *sql.Tx) error { return fn(New(tx), &wake) })
	if err == nil && wake {
		s.c.notify.broadcast()
	}
	return err
}

// inTx runs fn in a BEGIN IMMEDIATE transaction on the writer, rolling back on
// error or panic.
func (c *core) inTx(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := c.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit: %w", err)
	}
	committed = true
	return nil
}

// WithTx runs fn in one BEGIN IMMEDIATE transaction. The Store passed to fn is
// scoped to it; reads see its uncommitted writes. Nested WithTx calls reuse the
// open transaction. Wake-ups (Notify, enqueue, resume, rescue) are delivered
// only after a successful commit. fn must not retain the scoped Store.
func (s *session) WithTx(ctx context.Context, fn func(store.Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	var wake bool
	err := s.c.inTx(ctx, func(tx *sql.Tx) error {
		return fn(&session{c: s.c, tx: tx, q: New(tx), wake: &wake})
	})
	if err == nil && wake {
		s.c.notify.broadcast()
	}
	return err
}

// WithReadTx runs fn in a read-only transaction on the WAL reader pool.
// Unlike WithTx, it does not take the writer lock, so ingest, claim and
// finalize can proceed while the snapshot is held. Reads see a consistent
// snapshot; fn must not write. Nested WithReadTx or WithTx calls on the
// Store passed to fn reuse the open transaction. fn must not retain it.
func (s *session) WithReadTx(ctx context.Context, fn func(store.Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	tx, err := s.c.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("sqlite: begin read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&session{c: s.c, tx: tx, q: New(tx)}); err != nil {
		return err
	}
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("sqlite: end read: %w", err)
	}
	return nil
}

func listLimit(n int) int64 {
	switch {
	case n <= 0:
		return defaultListLimit
	case n > maxListLimit:
		return maxListLimit
	}
	return int64(n)
}

// listBound applies defaultN when n is non-positive, then caps at maxListLimit.
func listBound(n, defaultN int) int64 {
	if n <= 0 {
		n = defaultN
	}
	if n > maxListLimit {
		return maxListLimit
	}
	return int64(n)
}

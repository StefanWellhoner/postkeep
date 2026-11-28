---
status: accepted
date: 2026-11-28
decision-makers: Parker, Eli
consulted: Stefan
informed: Paige
---

# Expose a top-level SQLite store constructor

## Context and Problem Statement

The embeddable API lives in the root `postkeep` package: `New` builds a `Client` over a `store.Store`, and `Start` / `Stop` run the claim loop. Opening the only shipping driver, however, requires a second import. The constructor is `sqlite.OpenDB` in `store/sqlite` (there is no `store.OpenDB`):

```go
func Open(ctx context.Context, path string, opts Options) (store.Store, error)
func OpenDB(ctx context.Context, path string, opts Options) (*DB, error)
```

`Open` is a thin wrapper around `OpenDB`. Both create the file if needed, apply SQLite pragmas, and apply pending schema migrations through `internal/migrate`. `Options` is a struct (`MaxBodyBytes`, `MaxHeaderBytes`, `BusyTimeout`, `ReadConns`, `Now`) whose zero value is valid; defaults are filled in by `withDefaults`. A file path is required: empty paths, `:memory:`, and `mode=memory` are rejected because the writer connection and the read pool cannot share an in-memory database; paths may not contain `?`.

`store.Store` has no `Close`. Close, `IncrementalVacuum`, and `Ready` live on the concrete `*sqlite.DB`. That is why, before this change, `doc.go`, `examples/embed`, `example_test.go`, and `cmd/postkeepd` all called `sqlite.OpenDB`, `defer db.Close()`, and `postkeep.New(db, ...)`. `Client` does not take ownership of the connections: `New` does not open a store, and `Stop` does not close one.

`store` and `store/sqlite` are both public packages (not under `internal/`). `store` is the dialect-neutral contract the library core already depends on; `Client` methods already return `store.Job` / `store.Event`, and `Client.Store()` returns `store.Store`. `store/sqlite` is the driver: it owns migrations and sqlc-generated types, and its package docs say the library core must not import it — only `cmd/postkeepd` or other wiring. Embedders following the quickstart still have to reach into that driver package just to get a store.

`store/doc.go` already anticipates a Postgres driver. Adding a top-level constructor is public API that is hard to take back once people use it.

How should the root `postkeep` package expose opening a SQLite store so library consumers can stay on one import for the common path, without leaking driver or sqlc types, and without breaking the existing `New` / `OpenDB` APIs?

## Decision Drivers

* Consumer ergonomics: the common embed path should be a single `postkeep` import, matching the README / `docs/embedding.md` promise of an embeddable library
* Keep the public API small: do not export sqlc types, `*sqlite.DB`, or `sqlite.Options` from the root package
* A later `NewPostgres` (or equivalent) should fit the same constructor pattern
* No breaking changes to `postkeep.New`, `sqlite.Open`, `sqlite.OpenDB`, or the existing `store` contracts
* The return type must be owned by `postkeep`, so internal driver types do not become part of the root API
* Context and options must be in the signature from the start, so they are not a breaking add later

## Considered Options

* Status quo: consumers keep importing `store/sqlite` and calling `OpenDB`
* Thin proxy returning the driver or `store.Store` type
* `NewSQLite` returning a `postkeep`-owned opaque handle

## Decision Outcome

Chosen option: "`NewSQLite` returning a `postkeep`-owned opaque handle", because it gives embedders a one-import constructor, keeps driver and sqlc types out of the root API, preserves `Close` (which `store.Store` lacks), and leaves a clear, additive shape for a later `NewPostgres`.

The constructor is a proxy over `sqlite.OpenDB`. It is additive. `postkeep.New(store.Store, Options)`, `sqlite.Open`, `sqlite.OpenDB`, and the `store` contracts stay as they are. `postkeepd` keeps using `sqlite.OpenDB` because it needs the driver's `Ready` hook, which is not on the handle.

Signature, consistent with the current driver:

```go
// SQLite is an opaque handle to a SQLite-backed store. It can be passed
// to New. The caller must Close it. It does not export store/sqlite or
// sqlc types.
type SQLite struct { /* unexported */ }

var _ store.Store = (*SQLite)(nil)

// NewSQLite opens (creating if needed) the SQLite database at path,
// applies pragmas and pending migrations, and returns a handle that
// implements store.Store. It is a proxy for sqlite.OpenDB.
func NewSQLite(ctx context.Context, path string, opts ...SQLiteOption) (*SQLite, error)

func (s *SQLite) Close() error

// IncrementalVacuum is SQLite-specific and pairs with retention purges.
func (s *SQLite) IncrementalVacuum(ctx context.Context, pages int) error

// SQLiteOption configures NewSQLite. Omitted options keep the same
// defaults as sqlite.OpenDB (DefaultMaxBodyBytes 1 MiB,
// DefaultMaxHeaderBytes 64 KiB, DefaultBusyTimeout 5s, DefaultReadConns 4).
type SQLiteOption func(*sqliteConfig) // sqliteConfig is unexported

// All options carry the WithSQLite prefix. There are no shared options
// until a second backend exists (see Resolved).
func WithSQLiteMaxBodyBytes(n int64) SQLiteOption
func WithSQLiteMaxHeaderBytes(n int64) SQLiteOption
func WithSQLiteBusyTimeout(d time.Duration) SQLiteOption
func WithSQLiteReadConns(n int) SQLiteOption
```

`*SQLite` implements `store.Store` by wrapping the `*sqlite.DB` from `OpenDB` (unexported field). Callers pass it to the existing `postkeep.New` without a type change:

```go
db, err := postkeep.NewSQLite(ctx, "postkeep.db")
if err != nil {
    return err
}
defer db.Close()

client, err := postkeep.New(db, postkeep.Options{Logger: log})
```

A later Postgres constructor should follow the same pattern: `NewPostgres(ctx, dsn string, opts ...PostgresOption) (*Postgres, error)`, with `*Postgres` also implementing `store.Store` and `Close`. It gets its own `PostgresOption` type and `WithPostgres…` options. Shared options (one option value accepted by both constructors) are deferred until a second backend exists; see "Option names" under Resolved.

We do not introduce a root `postkeep.Store` interface in this change. It would collide with `Client.Store()` and with `store.Store`, and would either duplicate the storage contract or embed `store.Store` (which would still put a `store` type on the root surface). An opaque handle plus the existing `postkeep.New(store.Store, …)` parameter is enough.

Path validation, migration-on-open, and the rejection of in-memory URLs stay identical to `sqlite.OpenDB`.

### Consequences

* Good, because the common embed path is one import and does not mention `store/sqlite`
* Good, because the returned type is owned by `postkeep`, so sqlc and `*sqlite.DB` do not become root API
* Good, because `Close` is part of the handle; a proxy that returned only `store.Store` would drop it
* Good, because `ctx` and functional options are in the signature now, so `NewPostgres` can match without a break
* Good, because `postkeep.New`, `sqlite.OpenDB`, and current callers keep compiling
* Neutral, because domain types such as `store.NewEvent` / `store.Job` remain in package `store`; this decision only covers opening the driver
* Bad, because the root package gains four SQLite-prefixed options (`WithSQLiteMaxBodyBytes`, `WithSQLiteMaxHeaderBytes`, `WithSQLiteBusyTimeout`, `WithSQLiteReadConns`); a future Postgres constructor will need its own prefixed set, so the body and header caps are repeated rather than shared
* Neutral, because `IncrementalVacuum` is on the handle as a thin pass-through (disk reclaim after retention purges matters to embedders), while `Ready` stays on `*sqlite.DB`
* Bad, because two ways to open SQLite exist (`NewSQLite` and `sqlite.OpenDB`); the examples and `doc.go` now prefer `NewSQLite`

### Confirmation

Package-level examples (`example_test.go`, `examples/embed`, `doc.go`) and `docs/embedding.md` use `NewSQLite` and a single `postkeep` import for the open path. A test opens a file-backed database with `NewSQLite`, passes the handle to `New`, and `Close`s it; the same path-validation and migration-on-open behaviour as `sqlite.OpenDB` is covered (empty / in-memory / `?` paths fail; a fresh file is migrated), the options map to the driver options, `Close` releases the connections, `IncrementalVacuum` runs, and the handle satisfies `store.Store` at compile time. `go test` / `go test -race` and Parker's PR review confirm the API is additive: existing `sqlite.OpenDB` and `postkeep.New` signatures are unchanged.

## Pros and Cons of the Options

### Status quo: consumers keep importing `store/sqlite` and calling `OpenDB`

Leave the public surface as it is. Embedders copy the current `doc.go` / `examples/embed` pattern: import `store/sqlite`, call `OpenDB`, close the `*DB`, pass it to `postkeep.New`.

* Good, because no new public API to design or support
* Good, because postkeepd and other wiring already need `store/sqlite` for `Ready`
* Bad, because the promised embeddable API still requires a driver import, including a package that also holds sqlc-generated code
* Bad, because a later Postgres driver would teach consumers a third import rather than a second constructor on `postkeep`

### Thin proxy returning the driver or `store.Store` type

Add `postkeep.NewSQLite` as a one-liner over `sqlite.OpenDB`, but return either `*sqlite.DB` or `store.Store` (or both, matching `Open` / `OpenDB`).

* Good, because it is a small change and still shortens the common call site
* Bad, because returning `*sqlite.DB` or `sqlite.Options` puts driver types into the root API, which this decision is meant to avoid
* Bad, because returning only `store.Store` hides `Close`, so callers cannot release connections without a type assertion or a second constructor that returns the concrete driver
* Bad, because a struct `Options` parameter, rather than functional options, is harder to grow cleanly when `NewPostgres` arrives

### `NewSQLite` returning a `postkeep`-owned opaque handle

Add `postkeep.NewSQLite(ctx, path, opts...)` returning `*SQLite` (Close plus the `store.Store` method set) as specified under Decision Outcome.

* Good, because the common path is one import and a `postkeep`-owned type
* Good, because `Close` is explicit and the caller keeps ownership, matching `Client` today
* Good, because functional options and `ctx` give `NewPostgres` the same shape (with its own option type)
* Neutral, because `store` remains the dialect-neutral contract used by `New` and by domain types
* Bad, because SQLite-only options and `IncrementalVacuum` appear on the root package, and `Ready` stays on the driver unless we later promote it

## More Information

Stefan asked for a top-level constructor along the lines of `NewSQLite` as a proxy for opening the SQLite store, and asked Parker and Eli to settle the shape; he gives feedback in review (Jira PK-97). The decision is this option: `postkeep.NewSQLite(ctx, path, opts...)` returning a `postkeep`-owned type, not `store` / `store/sqlite` types, with `ctx` and functional options from the start.

### Resolved

* Close ownership: the caller closes the handle (`defer db.Close()`), after `Stop`. `Client` never takes ownership, as today.
* Migrations: `NewSQLite` always migrates on open with no opt-out, the same as `sqlite.OpenDB`.
* SQLite-only maintenance: `*SQLite` exposes `IncrementalVacuum(ctx, pages)` as a thin pass-through, because reclaiming disk after retention purges matters to embedders. `Ready` stays off the handle.
* Option names: all four options carry the `WithSQLite` prefix (`WithSQLiteMaxBodyBytes`, `WithSQLiteMaxHeaderBytes`, `WithSQLiteBusyTimeout`, `WithSQLiteReadConns`) and return `SQLiteOption`. Unprefixed "shared" names were considered and dropped in review: Go has no overloading, so an option returning `SQLiteOption` cannot be passed to `NewPostgres(..., ...PostgresOption)`. Shared options are deferred until a second backend exists. They can then be added without breaking callers, for example as a `StoreOption` interface that both `SQLiteOption` and `PostgresOption` embed, with unexported apply methods. There is no `WithNow`; the clock override is test-only.
* In-memory databases: still rejected, as in `sqlite.OpenDB`, with no test helper in this change.
* postkeepd: keeps `sqlite.OpenDB` because of `db.Ready`.

Revisit when a Postgres driver is designed, or if we later want a root `Store` interface that includes `Close` without colliding with `Client.Store()`.

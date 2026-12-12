---
status: accepted
date: 2026-12-01
decision-date: 2026-12-01 (decided by Stefan Wellhoner)
decision-makers: Parker, Stefan (one-way doors)
amended-by: ADR-0008 (postkeepd on Postgres in v0.3, configurable schema, migration lock, minimum Postgres version)
consulted: Eli, Percy
informed: Paige, Dana
---

# Postgres storage driver and transactional enqueue (v0.2)

## Context and Problem Statement

Stefan settled the PK-10 kickoff on 2026-12-01 ([PK-10 comment 10329](https://pulse-engine.atlassian.net/browse/PK-10?focusedCommentId=10329), ranking in [PK-8 comment 10330](https://pulse-engine.atlassian.net/browse/PK-8?focusedCommentId=10330)). v0.2 is a thin Go library on Postgres, built in this order: [PK-50](https://pulse-engine.atlassian.net/browse/PK-50) (Postgres behind the same storage interfaces, plus transactional enqueue), then [PK-57](https://pulse-engine.atlassian.net/browse/PK-57) (dead letter queue), then [PK-53](https://pulse-engine.atlassian.net/browse/PK-53) (duplicate event detection). This ADR is the first slice of PK-50. It contains no implementation.

What exists today:

* `store` is the dialect-neutral contract: `Store` embeds `EventStore`, `JobStore`, `QueueStore` and `Notifier`, plus `WithTx(ctx, func(Store) error)`. The root package and `retention` depend only on it. `WithReadTx` and `IncrementalVacuum` are optional capabilities found by type assertion (`timeline.go`, `cmd/postkeepd/api.go`, `retention.Vacuumer`).
* `store/sqlite` is the only driver: modernc (pure Go, `CGO_ENABLED=0`), sqlc with `sql_package: database/sql`, one writer connection running `BEGIN IMMEDIATE` plus a read pool in WAL mode, and an in-process `sync.Cond` notifier that defers wake-ups inside `WithTx` until commit. The schema is at v6 (`0006_events_endpoint_idx.sql`). Timestamps are INTEGER Unix nanoseconds, headers are JSON in TEXT, and bodies, args and attempt output are BLOBs. Purge deletes in batches of 500 and `retention` then runs `IncrementalVacuum` capped at 1000 pages.
* `internal/migrate` is a forward-only migrator over `*sql.DB`. It runs one transaction per migration and already has `WithDollarPlaceholders` for Postgres.
* `store/drivertest` is the conformance suite (Events, Purge, Queues, Jobs, Lease, Notifier, WithTx). It reaches the driver only through `store.Store`, opens a fresh migrated store for every leaf case, and uses a second-aligned `base` time so that microsecond (Postgres) and nanosecond (SQLite) drivers agree.
* ADR-0005 added `postkeep.NewSQLite` returning an opaque `*SQLite` handle, and expected `NewPostgres(ctx, dsn, opts ...PostgresOption) (*Postgres, error)` to follow the same pattern.
* CI is one `go` job (required check `CI / Go checks (pull_request)`) on a single act_runner on a Pi 5 (arm64), with `GOFLAGS=-p=2` to cap RAM.

PK-50 is done when a Postgres driver passes the same conformance suite and an application can enqueue a job inside its own Postgres transaction. The ticket is clean room: our own schema, and no API compatibility with any other job library.

How should Postkeep add Postgres so that it passes the existing suite unchanged, gives embedders a transactional enqueue they can rely on, keeps SQLite-only builds lean, runs well on a Pi 5 with about 3 GB of RAM free, and leaves clean extension points for PK-57 and PK-53?

## Decision Drivers

* **Same contract.** Postgres implements `store.Store` and passes `drivertest` with no Postgres-only skips. The suite may gain cases, but none may be weakened.
* **Transactional enqueue is the reason for v0.2.** The job row and its wake-up must commit or roll back with the caller's own transaction.
* **Public API is hard to take back.** Anything exported from `postkeep` or `store/postgres` is supported for the life of v0.x.
* **Single static binary.** `CGO_ENABLED=0` stays. SQLite-only users and `postkeepd` should not pay much for Postgres.
* **Pi 5 footprint.** Few connections, small pools, no busy polling, and bounded purge work.
* **Small dependency surface.** Every new module is a supply-chain and `govulncheck` cost.
* **CI stays one required check** and stays inside the Pi runner's time and RAM budget.
* **Clean room.** Our own schema, names and wording.

## Considered Options

The decision has six parts. Each part lists its own options.

* **D1 Driver:** (a) pgx v5 native (`pgx`, `pgxpool`); (b) `database/sql` with the `pgx/v5/stdlib` adapter; (c) `database/sql` with `lib/pq`
* **D2 Schema shape:** (a) Postgres-native types with the same logical model; (b) a portable mirror of the SQLite column types
* **D3 Where the tables live:** (a) a dedicated `postkeep` Postgres schema; (b) prefixed tables (`postkeep_jobs`, …) in the caller's `search_path`
* **D4 Transactional enqueue API:** (a) accept the caller's `pgx.Tx`; (b) accept a `*sql.Tx`
* **D5 Claiming and wake-up:** (a) `FOR UPDATE SKIP LOCKED` claims, with LISTEN/NOTIFY wake-ups and the existing poll interval as a fallback; (b) `SKIP LOCKED` claims with polling only
* **D6 Conformance in CI:** (a) a Postgres service container in the existing `go` job; (b) a separate `postgres` job

## Decision Outcome

Chosen: **D1a, D2a, D3a, D4a, D5a, D6a.** Together they make the only combination where the job row and its wake-up share the caller's transaction, the suite runs unchanged, and SQLite-only builds stay essentially the same size. D2, D3 and D4 are one-way doors and need Stefan's call (see below). D1 follows from D4.

### D1: pgx v5, used natively

* `store/postgres` uses `pgxpool` for its own pool and pgx types internally. sqlc generates with `sql_package: pgx/v5`.
* `internal/migrate` stays on `*sql.DB`. Postgres reaches it through `stdlib.OpenDBFromPool`, which is part of the same pgx module, so there is no extra dependency.
* Measured on 2026-12-01 with stripped `linux/arm64` builds of `postkeepd`: the base is 16.5 MB. Linking pgx and actually using it adds about 3.9 MB, and linking `lib/pq` instead adds about 0.65 MB. In a quick test, a pgx import that is linked but never called added about 0.3 MB. The implementation PR re-measures this and records it in `docs/development.md`.
* `postkeepd` does not gain Postgres in v0.2. The release is the library, so the daemon binary is unchanged.
* New modules: `github.com/jackc/pgx/v5`, `github.com/jackc/puddle/v2`, `github.com/jackc/pgpassfile` and `github.com/jackc/pgservicefile`. `golang.org/x/text` and `x/sync` are already in the build graph.

### D2: Postgres-native types, same logical model

The tables, columns, nullability, foreign keys and indexes match SQLite v6 one for one, so both drivers can share wrapper logic and the suite. Only the physical types are native:

| Concern | SQLite v6 | Postgres v1 |
| --- | --- | --- |
| IDs | `INTEGER PRIMARY KEY` | `bigint GENERATED ALWAYS AS IDENTITY` |
| Timestamps | INTEGER Unix ns | `timestamptz` (µs). The driver truncates its clock to µs before writing, so returned values and keyset cursors round-trip exactly |
| Headers | TEXT JSON | `jsonb` (the value is a `map[string]string`, so key order does not matter). The header-size cap is still measured on the Go-encoded JSON, as in SQLite |
| Body, args, output | BLOB | `bytea`. Args stay as bytes, not jsonb, because the contract is `[]byte` and jsonb would rewrite whitespace and key order |
| Booleans | INTEGER 0/1 with CHECK | `boolean` |
| Job state | TEXT with CHECK | `text` with a CHECK constraint, not an `ENUM`, so states can be added or removed with one constraint swap (see PK-57) |
| Partial indexes | `WHERE state = 'pending'`, … | the same predicates |

* **Migrations per dialect.** Postgres has its own `store/postgres/migrations/`. Its `0001_init.sql` is the logical equivalent of SQLite v6, and from there each dialect's version numbers advance independently. A logical change, such as PK-57's, lands as one migration in each dialect in the same PR, and the suite proves the two agree.
* **Migrator changes (small, Postgres-only):** take a `pg_advisory_lock` around `Apply`, because several processes may start at once, and run on a connection whose `search_path` is `postkeep`, because `WithTable` rejects dotted names. Postgres DDL is transactional, so the existing one-transaction-per-migration rule holds. `CREATE INDEX CONCURRENTLY` cannot run inside it, which matters for later index additions on large tables. *As built (PK-50):* the version table is schema-qualified as `postkeep.schema_migrations` through `migrate.WithSchema` instead of a `search_path` change, so the migration connection's session state is never altered.
* **sqlc per dialect.** `store/postgres/sqlc.yaml` uses `engine: postgresql`, has its own `queries/` with schema-qualified names, and commits its generated Go. `make generate` and `make generate-check` cover both drivers, so the existing drift step catches either one.

### D3: A dedicated `postkeep` schema

With transactional enqueue, Postkeep's tables live in the application's own database, so names like `events`, `jobs` and `queues` would collide. All objects live in a schema named `postkeep`, including its `schema_migrations` table. Migration 0001 creates the schema. Every query is schema-qualified, because the caller's transaction runs with the caller's `search_path`. The name is fixed in v0.2. Making it configurable would mean rewriting the SQL that sqlc generates, and that can be added later without breaking anyone. Postkeep needs `CREATE` on the database the first time it runs, or a DBA can create the schema up front and grant ownership.

### D4: Transactional enqueue takes the caller's `pgx.Tx`

This is the public shape. Names are final once the PR is accepted, and the implementation PR may only adjust option names.

```go
// package postkeep (root), extending ADR-0005's pattern
func NewPostgres(ctx context.Context, dsn string, opts ...PostgresOption) (*Postgres, error)
func WithPostgresPool(pool *pgxpool.Pool) PostgresOption // share the app's pool; dsn may be ""
func WithPostgresMaxConns(n int32) PostgresOption       // own pool only; default 4
func (p *Postgres) Close() error                          // closes only a pool it opened

// Enqueue inside the caller's transaction. The job, and its wake-up,
// become visible only if tx commits. It returns ErrTxUnsupported when the
// Client's store is not Postgres.
func (c *Client) EnqueueTx(ctx context.Context, tx pgx.Tx, kind string, args any, opts EnqueueOpts) (store.Job, error)

// package store/postgres (driver), for callers wiring the store directly
func (db *DB) BindTx(tx pgx.Tx) store.Store // store scoped to the caller's tx
```

* `EnqueueTx` reuses `Enqueue`'s JSON encoding, default queue, and queue registration, so the two cannot drift. The driver's bound store never commits or rolls back. The caller owns `tx`. A `BindTx` store that is used after the caller's transaction ends returns the pgx error, wrapped.
* `pgx.Tx` is an interface that both `pgx.Conn.Begin` and `pgxpool.Pool.Begin` satisfy. Accepting the caller's own type does not break ADR-0005's rule, which is about not exporting Postkeep's driver or sqlc types.
* `store.Store.WithTx` on Postgres opens a driver-owned transaction (READ COMMITTED). Nested calls become savepoints. `WithReadTx` uses `REPEATABLE READ READ ONLY`, so timeline reads see one snapshot, matching SQLite.
* SQLite gets no `EnqueueTx` in v0.2. Its single-writer design cannot share a caller's `*sql.Tx` safely.

### D5: `SKIP LOCKED` claims, LISTEN/NOTIFY wake-ups, and polling as a fallback

* **Claim.** `ClaimJobs` runs one short transaction. It reads the queue row and returns `ErrQueuePaused` if the queue is paused. Then a single `UPDATE … WHERE id IN (SELECT id … WHERE state = 'pending' AND scheduled_at <= $now ORDER BY scheduled_at, id LIMIT $n FOR UPDATE SKIP LOCKED) RETURNING …` sets the lease and bumps the attempt counter, the same field changes SQLite makes. Concurrent claimers in different processes never block each other or claim the same job. Ordering is strict per claimer, not globally across claimers.
* **Claim query shape (PK-106).** The `WHERE id IN (SELECT … LIMIT $n FOR UPDATE SKIP LOCKED)` form above can over-claim: if the planner runs it as a nested-loop semi join, the subquery is re-run for each row of the outer scan and each run picks the next pending job. The implementation therefore picks the ids in a `MATERIALIZED` CTE and runs `UPDATE … FROM picked WHERE jobs.id = picked.id RETURNING …`. Ordering, locking and result are as described.
* **Finalize and rescue.** These keep their conditional `WHERE state = 'running' AND lease_owner = … AND attempt = …` guards, which already make stale finalizers fail with `ErrConflict`. `RescueExpired` also uses `SKIP LOCKED`, so several processes can run it safely.
* **Clock.** Leases and timestamps use the driver's Go clock (`Options.Now`, as in SQLite) rather than `now()`, for test parity. Across several hosts, the allowed clock skew must stay well under the lease length. We document this.
* **Wake-up.** `Notify` runs `pg_notify('postkeep_jobs', <queue>)` in the current transaction. Postgres delivers it only on commit and drops it on rollback, so wake-ups follow the caller's transaction with no extra code. That is a key reason for D4a plus D5a. The driver holds one dedicated listening connection. `Wait` returns on any notification, or when `ctx` ends. If that connection drops, `Wait` falls back to the Client's existing `PollInterval` (1 s by default) and reconnects with backoff. We notify only for work that is due now. Future `scheduled_at` values are found by the poll.
* **Poolers.** PgBouncer in transaction mode breaks LISTEN. We document this, and `WithPostgresListen(false)` makes the driver poll only.
* **Retention parity.** `PurgeOlderThan` keeps the same rule: events strictly before the cutoff, unless they have pending or running jobs. It also keeps batches of 500, one transaction per batch, selected with `ORDER BY created_at, id LIMIT 500 FOR UPDATE SKIP LOCKED`. Jobs and attempts go with their event by `ON DELETE CASCADE`, which the `event_id` index supports. Postgres reclaims space through autovacuum. The `*Postgres` handle does not implement `retention.Vacuumer`, and `retention` already skips stores that lack it.

### D6: A service container in the existing `go` job

* The `go` job gains `services: postgres` running the official multi-arch `postgres` image, pinned by digest at the current stable major. The image runs with its data on tmpfs, `fsync=off`, `synchronous_commit=off`, `full_page_writes=off`, `shared_buffers=64MB` and `max_connections=40` (CI only), plus a `pg_isready` health check.
* `store/postgres`'s `TestDriverSuite` reads `POSTKEEP_TEST_POSTGRES_URL`. Locally it skips when that is unset. CI sets `POSTKEEP_REQUIRE_POSTGRES=1`, which turns a missing or unreachable database into a failure, so the required check cannot go green by skipping.
* **Fresh store per leaf case.** We migrate one template database once per test binary, then run `CREATE DATABASE … TEMPLATE` for each case and drop it in cleanup. A separate case migrates from an empty database to keep the "migrations apply from scratch" check honest.
* The check name stays `CI / Go checks (pull_request)`, so branch protection needs no settings change. Because the suite runs in the same job, a Postgres failure blocks merge. Expected cost: one image pull, which the runner then caches, plus about 30–90 s of tests on the Pi. The implementation PR records the real numbers with `scripts/ci-time.sh`.
* **Risk.** The runner already cannot reach its cache server (172.25.0.2), so service-container networking on this runner is unproven. **Percy spikes a throwaway workflow with just the service and `pg_isready` before the implementation PR.**

### Forward hooks (not designed here)

* **PK-57 dead letter queue.** Jobs enter terminal failure in exactly two places: `FailJob` with `MaxAttempt` or no `RetryAt`, and `RescueExpired` at `MaxAttempts`. PK-57 hooks both, in both drivers. Lean: an additive nullable column, for example a dead-lettered timestamp, rather than a new state value. On SQLite a new state means rebuilding the jobs table (the ADR-0003 pain), while Postgres's CHECK constraint (D2) handles either approach. PK-57 must also decide whether dead letters outlive the 7-day event retention, because today failed jobs are purged along with their event.
* **PK-53 duplicate detection.** The Postgres baseline mirrors SQLite's non-unique partial index on `(source, endpoint, dedupe_key) WHERE dedupe_key <> ''`, so a lookup is already cheap. PK-53 decides whether to switch to a unique partial index with `INSERT … ON CONFLICT`, which both dialects support. That needs a cleanup of existing duplicates and an index build outside the migrator's transaction on large tables. Because transactional enqueue puts the event and its jobs in one transaction, a duplicate can roll both back together. The dedupe window is naturally bounded by retention.

### Pi 5 performance and footprint

* **Postkeep side.** It uses its own pool of 4 connections by default (`WithPostgresMaxConns`), plus 1 listening connection, or 1 extra slot when it shares the app's pool. Each Postgres backend costs about 5–10 MB, so Postkeep adds roughly 25–50 MB on the server.
* **Server.** We document a Pi profile for a Postgres that only Postkeep uses: `shared_buffers=128MB`, `work_mem=4MB`, `maintenance_work_mem=64MB`, `max_connections=20` and autovacuum left on. Expect about 200–350 MB RSS under light load, well inside the 3 GB free. Bodies are capped at 1 MiB, so large payloads move to TOAST storage and listing queries never read them, because `ListEvents` already omits `Body`.
* **Idle cost.** One listening connection, the 1 s poll that only runs when idle, the hourly retention run, and the existing lease rescue loop. There is no busy polling.
* **Binary.** About +3.9 MB only for programs that call `NewPostgres` (see D1). SQLite-only programs, which includes `postkeepd`, pay about 0.3 MB or less.

### Consequences

* Good, because the job row and its wake-up commit or roll back with the caller's transaction, with no outbox.
* Good, because the existing conformance suite becomes the acceptance test, and CI runs it on every PR under the current required check.
* Good, because native types and partial indexes give Postgres correct time semantics and cheap claim and purge scans, without changing the logical model both drivers share.
* Good, because multiple processes can claim from one database safely, which SQLite could not do.
* Neutral, because PK-57 and PK-53 now need one migration per dialect for each logical change.
* Bad, because pgx v5 types (`pgx.Tx`, `*pgxpool.Pool`) become public API. A future pgx v6 would need a parallel method or a breaking change.
* Bad, because binaries that use Postgres grow by about 3.9 MB, and four new modules enter `go.sum` and `govulncheck`'s scope.
* Bad, because microsecond timestamps differ from SQLite's nanoseconds. The suite tolerates this, but anything that compares raw timestamps across drivers must truncate.
* Bad, because CI gains a service container on a runner whose networking is already flaky.

### Confirmation

* The `store/postgres` `TestDriverSuite` passes the unchanged `drivertest` in the required check, with `POSTKEEP_REQUIRE_POSTGRES=1`.
* New conformance or driver tests cover: `EnqueueTx` commit, where the job is claimable and a waiter wakes; rollback, where there is no job and no wake; two claimers on one queue never sharing a job; and migrations running concurrently from two processes.
* `make generate-check` covers both sqlc configs.
* A stripped arm64 `postkeepd` grows by no more than 0.5 MB, recorded in the PR.
* Parker reviews the implementation PR against this ADR.

## Pros and Cons of the Options

### D1a: pgx v5 native

* Good, because it gives direct access to `pgx.Tx`, LISTEN through `WaitForNotification`, a typed binary protocol for `bytea`, `jsonb` and `timestamptz`, and a well-tuned pool
* Good, because sqlc has first-class `pgx/v5` output, and the `stdlib` adapter in the same module covers `internal/migrate`
* Bad, because it is the heaviest option (about +3.9 MB when used) and puts pgx types in the public API

### D1b: `database/sql` with the pgx stdlib adapter

* Good, because the driver surface would match SQLite's `database/sql` code
* Bad, because it is the same size as D1a, and LISTEN and the caller's native `pgx.Tx` still need pgx types through `Conn.Raw`, so nothing is saved

### D1c: `database/sql` with `lib/pq`

* Good, because it is the lightest (about +0.65 MB)
* Bad, because LISTEN needs pq's separate listener type, the transactional API is limited to `*sql.Tx`, and pgx is the more actively developed driver (lib/pq's README has historically pointed new projects to it), which is a long-term maintenance risk

### D2a: Postgres-native types

* Good, because timestamps are real time values, so SQL tooling, `psql` and app joins read naturally
* Good, because it gives cheaper indexes and correct comparisons, and avoids storing JSON in `bytea`
* Bad, because of µs precision and a second set of type conversions in the driver

### D2b: Portable mirror (bigint ns, text, bytea)

* Good, because conversions would be identical across drivers, and so would precision
* Bad, because it is opaque to anyone querying their own database, which is the point of putting jobs next to app data
* Bad, because the shape would be hard to change later without rewriting users' tables

### D3a: A dedicated `postkeep` schema

* Good, because it cannot collide with app tables, permissions can be granted per schema, and `DROP SCHEMA postkeep CASCADE` removes everything cleanly
* Bad, because it needs `CREATE` on the database (or a pre-created schema), and every query must be schema-qualified

### D3b: Prefixed tables in `search_path`

* Good, because it needs no schema privilege
* Bad, because the tables depend on whatever `search_path` the caller's transaction has, mix with app tables, and cannot be revoked as a group

### D4a: The caller's `pgx.Tx`

* Good, because it matches how most Go Postgres apps hold transactions (pgx or pgxpool), costs no adapter, and is type-checked at compile time
* Bad, because it ties the public API to pgx v5, and `database/sql` users must switch to pgx for that transaction

### D4b: `*sql.Tx`

* Good, because it is standard library and works with any `database/sql` driver
* Bad, because pgx and pgxpool users, the majority, cannot pass their transaction without starting a second one, and the driver would have to run its queries through `database/sql` on a connection it does not own

### D5a: `SKIP LOCKED` with LISTEN/NOTIFY and polling as a fallback

* Good, because wake-ups have low latency and are transactional, and idle cost stays low
* Bad, because it needs one long-lived connection, does not work behind transaction-mode poolers (hence the opt-out), and NOTIFY serializes committing transactions that notified, which matters only far above Pi-scale throughput

### D5b: `SKIP LOCKED` with polling only

* Good, because it is simplest and works with any pooler
* Bad, because wake-up latency is up to `PollInterval`, and each idle Client queries once per second

### D6a: A service in the `go` job

* Good, because the required check is unchanged and no settings change is needed
* Bad, because the `go` job gets longer and a Postgres problem blocks every PR

### D6b: A separate `postgres` job

* Good, because it isolates failures and runs in parallel
* Bad, because it is a new check that Stefan would have to add to branch protection (a settings change). Until then it is not required, and two jobs at once raise peak RAM on the Pi

## More Information

### One-way doors (need Stefan)

1. **What type does the public transactional enqueue API accept?** (a) the caller's `pgx.Tx` (pgx v5 becomes public API); (b) `*sql.Tx`. **Lean: (a). Decided: (a).**
2. **Which column types does the Postgres schema use?** (a) native (`timestamptz`, `bytea`, `jsonb` headers, identity IDs, CHECK rather than ENUM); (b) a portable mirror of SQLite (bigint ns, text). **Lean: (a). Decided: (a).**
3. **Where do Postkeep's tables live in the app's database?** (a) a dedicated, fixed `postkeep` schema; (b) `postkeep_`-prefixed tables in the caller's `search_path`. **Lean: (a). Decided: (a).**

Reversible and decided here: the driver library (follows door 1), the `NewPostgres` and `WithPostgres…` option names (pre-1.0, additive), polling versus LISTEN (an option), the CI layout, and the minimum Postgres version. We start at 16+. Lowering the minimum later is non-breaking, but raising it would be.

### Rollout

PK-50 is split into tasks after this ADR is accepted:

1. Percy's CI service spike
2. Schema, migrations and sqlc for `store/postgres`
3. The driver passing `drivertest`
4. `NewPostgres` and `EnqueueTx` with their tests, plus docs and the Pi profile

PK-57 and PK-53 follow and use the hooks above.

### Clean room

This ADR was written from Postkeep's own code, its tickets, and the Postgres and pgx documentation. No other job library's code, schema or documentation was consulted.

Revisit if pgx v6 ships, if the binary-size budget in Confirmation is exceeded, or if a later release needs SQLite transactional enqueue.

### Amendments

[ADR-0008](0008-postgres-packaging-and-operations.md) (PK-101) amends this ADR. The text above is left as it was accepted. Where they differ, ADR-0008 wins:

* `postkeepd` gains Postgres in v0.3, behind a `postgres` build tag. The library is unchanged. (D1)
* D3's fixed `postkeep` schema name becomes a setting, with `postkeep` as the default.
* The migration lock becomes a transaction-level advisory lock instead of a session-level one. The key for the default schema is unchanged.
* The minimum Postgres version moves from 16 to 15, and from then on follows upstream support.

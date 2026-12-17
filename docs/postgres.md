# Using Postgres from the library

Postkeep's library can store events, jobs and queues in Postgres 15 or newer instead of SQLite ([ADR-0006](adr/0006-postgres-storage-driver.md), PK-50). [What Postkeep supports](support.md) lists the supported Postgres majors (every major upstream supports), poolers and platforms, and how CI tests each. Use it when several processes share one queue, or when you want to enqueue jobs inside your application's own transactions.

`postkeepd`, the standalone server, also runs on Postgres ([ADR-0008](adr/0008-postgres-packaging-and-operations.md)): set `database.url` (or `POSTKEEP_DATABASE_URL`) to a `postgres://` URL. This needs a binary built with `-tags postgres`, as the official image and release binaries are; `postkeepd -version` lists the compiled-in drivers.

## Open a store

```go
import (
	"context"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
)

func run(ctx context.Context) error {
	db, err := postkeep.NewPostgres(ctx, "postgres://app:secret@db:5432/app?sslmode=require")
	if err != nil {
		return err
	}
	defer db.Close() // after client.Stop

	client, err := postkeep.New(db, postkeep.Options{})
	if err != nil {
		return err
	}
	// Register workers, then client.Start(ctx) as with SQLite.
	_ = client
	return nil
}
```

`NewPostgres` applies pending migrations on every start, under an advisory lock, so several processes can start at once. All tables, including the migration table `postkeep.schema_migrations`, live in a schema named `postkeep`. Every query is schema-qualified, so your connections' `search_path` doesn't matter and is never changed.

Options:

| Option | Default | Meaning |
|---|---|---|
| `WithPostgresPool(pool)` | none | Share your `*pgxpool.Pool`. Pass an empty DSN. `Close` leaves the pool open. |
| `WithPostgresMaxConns(n)` | 4 | Size of the pool `NewPostgres` opens from the DSN. Ignored with `WithPostgresPool`. |
| `WithPostgresListen(on)` | `true` | Turn the LISTEN connection on or off (see [Poolers](#poolers-and-listen)). |

Postkeep uses one connection more than its pool: a dedicated LISTEN connection, opened on the first `Wait` and never taken from the pool. With its own pool that is 4 + 1 connections. Errors on that connection are logged as warnings through the global zerolog logger (`github.com/rs/zerolog/log`), and the driver reconnects with backoff.

## Transactional enqueue

`Client.EnqueueTx` enqueues inside your transaction. The job and its wake-up become visible only if you commit. A rollback leaves no job and wakes no worker.

```go
tx, err := pool.Begin(ctx) // your *pgxpool.Pool or *pgx.Conn
if err != nil {
	return err
}
defer tx.Rollback(ctx) // no-op after Commit

if _, err := tx.Exec(ctx, `INSERT INTO orders (id, total) VALUES ($1, $2)`, id, total); err != nil {
	return err
}
if _, err := client.EnqueueTx(ctx, tx, "order.created", OrderArgs{ID: id}, postkeep.EnqueueOpts{}); err != nil {
	return err
}
return tx.Commit(ctx)
```

* `EnqueueTx` takes any `pgx.Tx`. It never commits or rolls back. Your code owns the transaction.
* It uses the same JSON encoding, default queue and queue registration as `Enqueue`.
* On a Client whose store is not Postgres, it returns `postkeep.ErrTxUnsupported`.
* Workers in other processes wake on commit through LISTEN. With `WithPostgresListen(false)` they find the job on their next poll.
* If you wire `store/postgres` yourself, `(*postgres.DB).BindTx(tx)` returns a `store.Store` scoped to your transaction, with the same rules. Once the transaction has ended, it returns the pgx error, wrapped.

## Poolers and LISTEN

Wake-ups use `pg_notify` inside the transaction, received on one LISTEN connection per process. Session-mode pooling and direct connections support LISTEN and need no changes.

PgBouncer in **transaction mode** works with two settings ([ADR-0008](adr/0008-postgres-packaging-and-operations.md) D5):

1. **LISTEN off.** A transaction pooler can't hold LISTEN. Use `WithPostgresListen(false)` in the library, or `database.listen: false` (`POSTKEEP_DATABASE_LISTEN=false`) in `postkeepd`. Wake-ups then stay within the process, and the Client's `PollInterval` (1 s by default) finds work from other processes. An app calling `EnqueueTx` and `postkeepd` are separate processes, so this costs up to one poll interval of latency, not correctness.
2. **`default_query_exec_mode=cache_describe` in the URL**, for example `postgres://postkeep@pgbouncer:6432/app?sslmode=verify-full&default_query_exec_mode=cache_describe`. pgx's default mode keeps named prepared statements on the server connection, which a transaction pooler may hand to another client. `cache_describe` uses unnamed statements and caches only their parameter types on the client. Postkeep passes the parameter through to pgx and adds no setting of its own. Don't use `exec` or `simple_protocol`: in those modes pgx sends byte-slice parameters as `bytea` text, which Postkeep's `jsonb` headers column rejects. If you share your own `*pgxpool.Pool` with `Options.Pool`, set the mode on that pool's config.

This recipe is tested: CI runs the shared store conformance suite through PgBouncer 1.26 in transaction mode, with `max_prepared_statements = 0`, in front of the newest supported Postgres, weekly and as part of the release gate, and the release gate also runs the release `postkeepd` binary through it. Other transaction-mode poolers, such as the pooled endpoints of Neon or Supabase, should work with the same recipe but are not yet verified.

Run migrations on a direct connection, not through the pooler: point `database.migrate_url` (or `postkeepd migrate`) at the server itself, and run the daemon with `database.migrate: false` when only the pooled URL is in `database.url`.

The Client always bounds its waits with `PollInterval`. If you call `Store.Wait` yourself, always give it a deadline: notifications can be missed while the LISTEN connection is reconnecting, and jobs scheduled for later send none.

## Clocks

Leases, schedules and timestamps come from each process's Go clock, not from the database's `now()`. With workers on several hosts, keep their clocks in sync (NTP), with skew well under the job lease (`Options.Lease`, 5 minutes by default). Otherwise a host whose clock runs ahead can rescue another host's live job as expired.

## Without CREATE on the database: DBA recipe

The first start creates the `postkeep` schema, which needs `CREATE` on the database. If your application's role doesn't have it, `NewPostgres` fails with an error saying to ask a DBA. A DBA can create the schema once, owned by that role:

```sql
-- as a superuser or the database owner
CREATE SCHEMA postkeep AUTHORIZATION app_role;
```

After that, `app_role` needs no database-level `CREATE`. It owns everything inside `postkeep`, and migrations run as before.

## A Postgres on a Raspberry Pi

For a Postgres that only Postkeep uses on a Pi-class host (4 GB RAM), a starting profile is:

```ini
shared_buffers = 128MB
work_mem = 4MB
maintenance_work_mem = 64MB
max_connections = 20
# autovacuum: leave on (the default)
```

Expect about 200–350 MB RSS under light load. Each Postkeep process adds about 5 connections (pool of 4 plus LISTEN), at roughly 5–10 MB per backend. Bodies are capped at 1 MiB and listing queries never read them, so large payloads stay in TOAST storage.

## Tests

To run the Postgres tests, see [Development: Postgres driver tests](development.md#postgres-driver-tests).

## `postkeepd migrate`

`postkeepd migrate [-config path] [up|status]` applies or reports the Postgres migrations of a `postkeepd` database ([ADR-0008](adr/0008-postgres-packaging-and-operations.md) D6). It needs a binary built with `-tags postgres`, as the official image and release binaries are.

* `up` (the default) applies pending migrations and prints each version it applied. It is safe to repeat and to run from several pods at once, so it works as an init container or a pre-deploy job.
* `status` prints the applied version, the newest version this binary knows and the pending migrations, without running any DDL. It exits 0 when the schema is current and 3 when migrations are pending.

The connection is `database.migrate_url` (`POSTKEEP_DATABASE_MIGRATE_URL`, or `POSTKEEP_DATABASE_MIGRATE_URL_FILE`), falling back to `database.url`. A config file is optional: `-config` is read only when given, and otherwise `POSTKEEP_CONFIG` is used if set.

Exit codes:

| Situation | `up` | `status` |
|---|---|---|
| Schema is current | 0 | 0 |
| Migrations are pending | 0 (it applies them) | 3 |
| The database schema is newer than this binary knows | 1 | 1 |
| Any other error | 1 | 1 |

When the database records a migration version newer than this binary knows, both actions change nothing, print `postkeepd: migrate <up|status>: the database schema is newer than this postkeepd knows; run a newer postkeepd` and exit 1. This differs from the daemon with `database.migrate=false`, which logs a warning and keeps running when the schema is ahead.

With SQLite the command exits 1 and says that SQLite migrates on start.

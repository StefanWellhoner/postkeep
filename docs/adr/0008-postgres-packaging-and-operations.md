---
status: proposed
date: 2026-12-07
decision-date: 2026-12-07 (packaging and target user decided by Stefan Wellhoner; the rest is Parker's, with the items under "Needs Stefan" open for his nod)
decision-makers: Parker, Stefan (one-way doors)
consulted: Stefan (packaging and target user, PK-10 comment 10362)
informed: Paige, Eli, Percy, Dana
amends: ADR-0006 (postkeepd on Postgres, configurable schema, migration lock, minimum Postgres version)
---

# Postgres packaging and operations for postkeepd (amends ADR-0006)

## Context and Problem Statement

[ADR-0006](0006-postgres-storage-driver.md) added Postgres to the library and kept it out of `postkeepd` for v0.2, because linking pgx and using it costs several MB and the daemon had a growth budget of 0.5 MB. PK-50 shipped on that basis. For v0.3, Stefan's kickoff ([PK-10 comment 10362](https://pulse-engine.atlassian.net/browse/PK-10?focusedCommentId=10362)) makes `postkeepd` on Postgres the headline: a new user points it at the Postgres they already run, with one setting, and is running from the docs in under 10 minutes. [PK-101](https://pulse-engine.atlassian.net/browse/PK-101) carries the Done-when, and its first slice is this amendment. It contains no implementation.

The target user is a self-hoster who runs `postkeepd` next to an existing app on a Postgres they already have: their own server, a managed service (RDS, Cloud SQL, Neon, Supabase), a shared database, or a Kubernetes operator such as CloudNativePG (CNPG). Stefan's own instance is the acceptance test, not the design target. That shapes every decision here: other people's databases have DBAs, least-privilege roles, poolers, TLS requirements and shared schemas, and a Raspberry Pi with its own Postgres has none of them.

What exists today (checked against `main` at f7b4c85):

* `postkeepd` is SQLite-only. Its config file is required (`-config` or `POSTKEEP_CONFIG`). Scalar keys are overridable by `POSTKEEP_*` env vars, with `.` mapped to `_` for nested keys. The store is `db` / `POSTKEEP_DB`, a file path. The only flags are `-config` and `-version`, and there are no subcommands. Endpoint secrets can come from a `secret_file` (PK-95).
* `store/postgres` is built and passes the shared conformance suite. `postkeep.NewPostgres` and `EnqueueTx` are public library API. Every statement is schema-qualified with a literal `postkeep.`, the migrations too, and the schema name is a constant (ADR-0006 D3 fixed the name for v0.2 and said configurability "can be added later without breaking anyone").
* Migrations run on every `OpenDB`, under a session-level `pg_advisory_lock`, after a `CREATE SCHEMA IF NOT EXISTS` that is skipped when the schema already exists (so a DBA can pre-create it). There is no way to turn them off and no separate command.
* Wake-ups use `pg_notify('postkeep_jobs', …)` and one LISTEN connection, with `WithPostgresListen(false)` as the opt-out for transaction poolers.
* CI's required `go` job runs `store/postgres` against two service containers, Postgres 19 and 16. The Dockerfile packages a prebuilt static binary on `distroless/static`. GoReleaser builds linux only, and there is no binary-size check in CI.
* Postgres's support policy ([versioning page](https://www.postgresql.org/support/versioning/), read 2026-12-07): 19 (released 2026-11-19), 18, 17, 16 and 15 are supported. 14 reached end of life on 2026-11-12, and 15 follows on 2027-11-11. So ADR-0006's "start at 16+" no longer covers every supported major, and PK-101 asks for all of them.

How should `postkeepd` ship Postgres without taxing SQLite-only installs, connect to, share, and migrate someone else's database safely, run as a role that can do the least it needs to, and be tested against the Postgres versions people really run?

## Decision Drivers

* **Aim at other people's setups.** Managed services, shared databases, CNPG, poolers, strict TLS, DBA-controlled DDL.
* **One setting to start.** One env var gets a new user running. Everything else has a safe default.
* **Lean default install.** `go install` stays SQLite-only and inside the ADR-0006 size budget.
* **Safe in a shared database.** No surprises in other people's schemas, no long locks on their tables, and no leaked session state or locks.
* **Least privilege.** The runtime role needs DML on Postkeep's tables and nothing else.
* **No product compromise for CI.** CI and infra limits may only shape testing and delivery (the [decision principles](README.md#decision-principles)).
* **Clean room.** Our own design, names and wording.

## Constraints considered

* **Pi 5 runner, RAM and time:** testing only. The required `go` job keeps exactly two Postgres service containers (oldest and newest). Middle majors and a pooler run in a scheduled workflow instead, one container at a time. Nothing in the product changes because of this.
* **No darwin runner:** delivery only. darwin binaries are cross-compiled (`CGO_ENABLED=0`) and smoke-checked without being executed. This is a testing gap, not a product limit, and the docs say the darwin binaries are not exercised by CI.
* **Pooler container in CI (PgBouncer):** testing only. The pooler test runs on a schedule and as a release gate, not in the required check. The pooled-mode claim in D5 is only made once that test is green.
* **Binary-size budget (ADR-0006):** this is Stefan's guardrail for `go install` users, not an infra limit. Measured today it leaves less room than the number implies (see D1 and "Needs Stefan"). No compromise is forced yet.
* **Required checks are `CI / Go checks (pull_request)` and `CI / DCO (pull_request)`:** delivery only. Nothing here adds a required check. The new tests join the existing `go` job or the scheduled workflow, so no settings change is needed.
* **Gitea registry, one image repo:** delivery only. There is one image (Postgres-enabled), not two flavours.

None of these forces a product or API change.

## Considered Options

The decision has eight parts. D1 and the target user were decided by Stefan. Each of the other parts lists its options.

* **D1 Packaging (decided):** (a) a Go build tag; (b) a second binary; (c) a runtime plugin or helper process; (d) always include Postgres
* **D2 Connection setting:** (a) one URL setting whose scheme picks the driver, plus a `_file` variant; (b) a separate Postgres setting next to `db`; (c) libpq-style key/value DSNs and `PG*` variables only
* **D3 Postgres DSN in a binary without the tag:** (a) fail at startup with a message that says where to get a Postgres build; (b) silently fall back to SQLite; (c) a generic "unknown scheme" error
* **D4 Configurable schema:** (a) keep every statement schema-qualified and substitute the configured name at the driver seam; (b) unqualified SQL plus `search_path`; (c) generate SQL from templates at build time; (d) a table prefix
* **D5 Poolers and session state:** (a) hold no session state in the runtime path, and pass exec-mode through the DSN; (b) auto-detect poolers; (c) require direct connections
* **D6 Migrations:** (a) on by default, switchable off, plus `postkeepd migrate`, serialised by a transaction-level advisory lock; (b) a session-level lock; (c) external migration tool only
* **D7 Database roles:** (a) a documented owner/runtime split, with a single-role path; (b) one role; (c) superuser only
* **D8 Postgres versions and CI:** (a) support every upstream-supported major, test the oldest and the newest on each PR and the rest on a schedule; (b) test the newest only; (c) a fixed floor not tied to upstream

## Decision Outcome

Chosen: **D1a, D2a, D3a, D4a, D5a, D6a, D7a, D8a.** Together they give a lean `go install`, an official image and release binaries that run on Postgres with one setting, a design that does not assume it owns the database, and CI that tests what users run. D1 and the target user are Stefan's. The rest are reversible and pre-1.0, except the items listed under "Needs Stefan".

### D1: A `postgres` build tag (decided by Stefan)

* `postkeepd` links Postgres only when built with `-tags postgres`. Two small files in `cmd/postkeepd` (`//go:build postgres` and `//go:build !postgres`) provide the same internal function that opens a store from the configured database. Nothing else in `postkeepd` knows about the tag.
* Plain `go install gitea.wellhoner.com/stefan.wellhoner/postkeep/cmd/postkeepd@latest` is SQLite-only. `go install -tags postgres …` gives the same binary as the release assets, and is a supported way to build one yourself.
* **Official artifacts all include Postgres:** the Docker image (linux/amd64, linux/arm64) and the release binaries for linux and darwin on amd64 and arm64. There is one image and one archive per OS and architecture, not a lean and a full flavour. SQLite still works in all of them.
* **The library is not gated.** `postkeep.NewPostgres`, `EnqueueTx` and `store/postgres` stay available to every Go program without a tag, as in v0.2. The tag decides only what `postkeepd` links. This keeps the public API stable (ADR-0006 D4 is a one-way door).
* `postkeepd -version` lists the compiled-in drivers, for example `drivers: sqlite, postgres`, so people and support can tell the two builds apart.
* **Size, measured 2026-12-07** (stripped, `-trimpath`, `CGO_ENABLED=0`, go1.27.4, `main` at f7b4c85): `linux/arm64` is 16,842,912 bytes without Postgres in `postkeepd` and 20,512,928 with it (+3.67 MB). `linux/amd64` is 17,887,392 and 21,602,464 (+3.71 MB). ADR-0006's estimate was +3.9 MB, so it still holds.
* **Budget, restated as a number so CI can check it.** The budget is a ceiling on the default (no tag) stripped `linux/arm64` binary: 17.0 MB, which is ADR-0006's 16.5 MB base plus its 0.5 MB growth allowance. A Postgres-tagged build has a second ceiling of 21.0 MB (the default plus about 4 MB of measured Postgres cost, with a little headroom), which only guards against creep. Both live in one committed file that CI reads, so raising either is a reviewed change. The default binary is already at 16.84 MB, which leaves 0.16 MB; that is flagged under "Needs Stefan".
* **CI builds both variants.** `go vet`, golangci-lint (with `build-tags: [postgres]` on a second pass) and `go test ./cmd/postkeepd` run with and without the tag, so tagged code cannot rot. The size check builds the default arm64 binary and the tagged one.

### D2: One URL setting; the scheme picks the driver

* **Name:** config key `database.url`, env `POSTKEEP_DATABASE_URL`. It matches how nested keys already map to env (`auth.username` is `POSTKEEP_AUTH_USERNAME`). `db` / `POSTKEEP_DB` stays as the SQLite file shorthand and is not deprecated. The image keeps `ENV POSTKEEP_DB=/data/postkeep.db`.
* **Selection.** If `database.url` is set it wins and `db` is ignored (one info log line says so, without printing the URL). Otherwise `db` selects SQLite exactly as today. A URL with the scheme `postgres` or `postgresql` selects Postgres. `sqlite:<path>` and `sqlite:///abs/path` select SQLite, so one variable can carry either. Any other scheme, or a string that is not a URL (this includes libpq key/value DSNs, to keep redaction and scheme selection simple), is an error that lists the accepted schemes and never echoes the value.
* **Secrets.** A DSN holds a password, so `database.url_file` / `POSTKEEP_DATABASE_URL_FILE` reads it from a file with the same rules as PK-95's `secret_file` (one trailing newline is trimmed, empty is an error, and setting both is an error). Errors and logs never contain the DSN or password. The startup log shows only the driver, host, port, database, schema and `sslmode`.
* **Passthrough.** The URL goes to `pgxpool.ParseConfig` unchanged. That means TLS (`sslmode`, `sslrootcert`, `sslcert`, `sslkey`, `sslpassword`), `connect_timeout`, `target_session_attrs` and pgx's `pool_*` and `default_query_exec_mode` parameters all work as pgx documents them. libpq environment variables, `PGPASSFILE` and the service file are honoured as pgx does. Postkeep never rewrites the URL, with two exceptions: it sets `application_name` to `postkeepd` (`postkeepd-migrate` for the migrate command) when the URL does not set one, so a DBA can recognise it in `pg_stat_activity`; and a `search_path` parameter in the URL has no effect on Postkeep (see D4).
* **TLS defaults.** pgx's default, `sslmode=prefer`, is kept. When the effective mode is `disable`, `allow` or `prefer` and the host is not loopback or a Unix socket, `postkeepd` logs one warning at startup that traffic may be unencrypted. The docs recommend `verify-full`, and say how to supply the CA for managed services whose certificates are not in the public store (RDS). The official image's distroless base already carries the public CA bundle.
* **Pool size.** `database.max_conns` / `POSTKEEP_DATABASE_MAX_CONNS`, 0 by default, means "use `pool_max_conns` from the URL, else 4" (ADR-0006's default). One extra connection is the LISTEN connection, so the default footprint is 5 connections. The docs state this number because shared and managed databases have small `max_connections`.
* **LISTEN.** `database.listen` / `POSTKEEP_DATABASE_LISTEN`, default `true`, maps to `WithPostgresListen`.
* **Startup connect.** If Postgres is not reachable yet (container ordering, a CNPG failover), `postkeepd` retries the first connection with backoff for up to 60 seconds, logging each attempt as a warning, then exits non-zero. The window is fixed for now.

### D3: The error without the tag

When the resolved scheme is `postgres` or `postgresql` and the binary has no Postgres, `postkeepd` and `postkeepd migrate` stop before opening anything, listening or logging the URL, and exit with status 1:

```text
postkeepd: database.url uses Postgres, but this build of postkeepd does not include Postgres support.
Use the official Docker image (gitea.wellhoner.com/stefan.wellhoner/postkeep) or a release binary
(https://gitea.wellhoner.com/stefan.wellhoner/postkeep/releases), or build with:
  go install -tags postgres gitea.wellhoner.com/stefan.wellhoner/postkeep/cmd/postkeepd@latest
```

It never falls back to SQLite, because that would silently start an empty second database.

### D4: A configurable schema, qualified at the driver seam

* **Setting.** `database.schema` / `POSTKEEP_DATABASE_SCHEMA`, default `postkeep`. The library gets the matching additive option `WithPostgresSchema(name)` (and `Options.Schema` on `store/postgres`), so `EnqueueTx` and `postkeepd` agree on where the tables are. Option names are final in the implementation PR, as in ADR-0006 D4.
* **Name rules.** Lower-case `[a-z_][a-z0-9_]*`, at most 48 bytes, and not `public`, `information_schema` or a name starting `pg_`. Rejecting `public` keeps Postkeep out of the app's own namespace (ADR-0006 D3's reason for a dedicated schema) and keeps `DROP SCHEMA … CASCADE` safe. Relaxing a rule later is additive.
* **Mechanism.** SQL stays written and generated with the literal `postkeep.` qualifier, so sqlc, `make generate-check` and `TestSchemaMatchesSQLite` are untouched. The driver puts a small wrapper in front of the `DBTX` seam that sqlc generates, and applies the same rewrite to migration files as they are loaded. When the schema is `postkeep`, which is every existing install, nothing is rewritten and the code path is the one that ships today. For any other name the wrapper replaces the qualifier with the quoted, validated schema name and caches the result per statement text. The rewrite only touches a `postkeep.` that starts an identifier, outside string literals and comments. A unit test rewrites every query and migration to a sentinel name and fails if any `postkeep.` is left or a literal is altered. The conformance suite also runs under a non-default schema in CI.
* **`search_path`.** Postkeep never sets, reads or depends on `search_path`: no `SET`, no per-connection setup. Every statement is qualified, so `EnqueueTx` is correct under the caller's `search_path` and a role's own `search_path` is irrelevant. A `search_path` in the URL is passed to the server as pgx sends any parameter and is otherwise ignored. It is not recommended, and a pooler may reject it as an unsupported startup parameter.
* **Version table and notify channel.** The migration table is `<schema>.schema_migrations`. The `pg_notify` channel is `<schema>_jobs`, which is `postkeep_jobs` by default. LISTEN channels are per database, not per schema, so two Postkeep instances in different schemas of one database no longer wake each other.
* **No extensions.** Postkeep needs no Postgres extension, so a locked-down managed database works.
* **Not multi-tenant.** One `postkeepd` uses one schema. Several schemas in one database are fine and independent, but a UI over several databases or schemas is out of scope.

### D5: Poolers: no session state, exec-mode through the DSN

* The runtime path holds no session state: no `SET`, no session-level advisory locks, no `search_path`, and transaction-scoped locks only. That is what lets it run behind PgBouncer-style poolers in transaction mode, which is the shape of the pooled endpoints Neon and Supabase offer and of many self-run setups.
* **LISTEN** cannot work through a transaction pooler. Behind one, set `database.listen: false`. Workers then find another process's jobs on the Client's `PollInterval` (1 s by default). In-process wake-ups are unaffected. The docs also note that `postkeepd` and an app calling `EnqueueTx` are separate processes, so the opt-out is a latency cost of up to one poll interval, not a correctness one.
* **Prepared statements.** pgx caches named prepared statements by default, which a transaction pooler may not carry between server connections (PgBouncer before 1.21 has no support, and newer versions need `max_prepared_statements`). The documented pooled recipe is the URL parameter `default_query_exec_mode=exec`, a pgx parameter that Postkeep passes through. No new Postkeep setting is added.
* **Not auto-detected.** Detecting a pooler from the server is unreliable, and a wrong guess is worse than a documented switch.
* **Migrations and the migrate command** should use a direct connection (D6), even though the lock is transaction-scoped and works through a pooler.
* **Claim made only when tested.** The docs say "works with PgBouncer in transaction mode" only after the scheduled pooler test (PgBouncer in front of the newest Postgres, `drivertest` with `database.listen=false` and `default_query_exec_mode=exec`) is green. Until then they say "should work, not yet verified".
* **Note, 2026-12-17 (PK-105).** The documented pooled recipe is now `default_query_exec_mode=cache_describe`, not `exec`. When the pooler test was written it showed that `exec`, like `simple_protocol`, fails: pgx sends `[]byte` parameters as bytea text, which the `jsonb` headers column rejects, and this happens on a direct connection too. `cache_describe` uses unnamed statements and passes the conformance suite through PgBouncer in transaction mode with `max_prepared_statements=0`, including with `-race`; `describe_exec` passes too. The docs and the pooler test use `cache_describe`. This note is pending Parker's sign-off on the PR.

### D6: Migrations: on by default, switchable, a separate command, one lock

* **On start.** `database.migrate` / `POSTKEEP_DATABASE_MIGRATE`, default `true`, matches today's behaviour. It is a config key and env var, which is how every other postkeepd setting is overridden. There is no second command-line flag for the same thing. A user who sets it to `false` gets a runtime that issues no DDL at all. With SQLite, which migrates on start and has no separate command, setting it to `false` logs a warning and has no effect.
* **Check on start.** With migrations off, `postkeepd` reads the schema version (a `SELECT` on `<schema>.schema_migrations`) before serving. If it is lower than the highest embedded migration, it exits with: `database schema is at version N, this postkeepd needs M; run "postkeepd migrate up" or set database.migrate=true`. A missing schema says the same. When the schema is newer than the binary, `database.migrate` decides: with `database.migrate=false`, it logs a warning and continues, so an older replica keeps running during an expand/contract rolling deploy; with `database.migrate=true` (the default), the migrator still returns ADR-0006's `ErrUnknownVersion` (`postgres.ErrSchemaTooNew`) and refuses to start when the schema is ahead.
* **`postkeepd migrate [up|status]`.** `up` is the default.
  * `up` applies pending migrations and prints each version it applied. It is idempotent, so it is safe as an init container or a pre-deploy job.
  * `status` prints the applied version, the newest version this binary knows, and any pending names. It exits 0 when current, 3 when migrations are pending (usable as a gate), and 1 on error.
  * Neither needs the full config. `postkeepd migrate` reads the connection from the environment and uses `-config` only when given. The command exists only for Postgres: with SQLite it exits 1 and says that SQLite migrates on start.
  * **Which credentials.** `database.migrate_url` / `POSTKEEP_DATABASE_MIGRATE_URL` (and a `_FILE` variant) is the connection `migrate` uses, falling back to `database.url`. That is how the owner role in D7 runs migrations while the daemon connects as the runtime role. With `database.migrate: true` on start, the daemon migrates with its own `database.url` (single-role setups), and `migrate_url` is ignored there.
  * **Library.** The matching additive library option is `WithPostgresMigrate(false)` (and `Options.SkipMigrate` on `store/postgres`), plus exported migrate and status helpers that `postkeepd migrate` uses, so embedders get the same controls.
  * **No `down`.** Migrations are forward-only (ADR-0006, ADR-0007 D8). Rollback stays the hand-run `*.down.sql` files and a backup taken before upgrading, and the docs say so.
* **Lock.** Concurrent starters, replicas and `migrate` runs are serialised by `pg_advisory_xact_lock`, taken inside each migration's own transaction (and in one bootstrap transaction that creates the schema and `schema_migrations` if missing), with the applied versions read again after the lock is held. This replaces ADR-0006's session-level `pg_advisory_lock`. A transaction-level lock cannot leak when a connection drops or goes back into a pool, and it works through a transaction pooler. The key stays `0x706b6d6967726174` for the default schema, so during a rolling upgrade an old binary's session lock and a new binary's transaction lock still exclude each other. For other schemas the key is that constant XOR the FNV-1a 64-bit hash of the schema name, so unrelated schemas do not wait on each other. The bootstrap step must sit under the lock: concurrent `CREATE SCHEMA IF NOT EXISTS` races on the catalog's unique index and fails with a duplicate key error (reproduced on 17.12: 11 errors across 20 rounds of 8 concurrent sessions).
* **Shared-database etiquette.** Each migration transaction runs `SET LOCAL lock_timeout = '30s'`, so DDL blocked behind another team's long transaction fails with a clear error and can be retried, rather than queueing and blocking everyone behind it. This is fixed for now. `CREATE INDEX CONCURRENTLY` still cannot run in the migrator's transaction (ADR-0006 D2), so a future large-table index needs its own step.
* **CNPG and init containers.** The same image runs `postkeepd migrate up` as an init container (or a Helm hook or Job) with `POSTKEEP_DATABASE_MIGRATE_URL` from the owner role's secret, while the main container has `POSTKEEP_DATABASE_MIGRATE=false` and the runtime role's URL from its own secret. Because of the lock, running the command from several pods is safe. With CNPG, the roles can be declared on the Cluster, the database and schema created by the operator, and the app's connection URL taken from the cluster's generated secret. The k8s example (slice 7) is written against a real CNPG cluster before it is documented.

### D7: Roles: an owner for DDL, a runtime role for DML

* **Owner role** (for example `postkeep_owner`): owns the schema and everything migrations create in it. The DBA creates the schema once, `CREATE SCHEMA postkeep AUTHORIZATION postkeep_owner`, and then the owner needs no database-level `CREATE`. Without that step the owner needs `CREATE` on the database for the first run, which is today's behaviour and today's error message.
* **Runtime role** (for example `postkeep_app`): `CONNECT` on the database, `USAGE` on the schema, and `SELECT, INSERT, UPDATE, DELETE` on the tables. It has no `CREATE`, no `TRUNCATE`, no ownership and no superuser attributes.
* **Identity columns need no sequence grants.** The runtime role needs no sequence privileges, because inserting into an identity column does not check them. `pg_notify` is executable by everyone by default. LISTEN needs no grant. The foreign keys run as the table owner. The startup version check needs only `SELECT` on `schema_migrations`.
* **Future tables.** `ALTER DEFAULT PRIVILEGES FOR ROLE postkeep_owner IN SCHEMA postkeep GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO postkeep_app` makes tables that later migrations create usable by the runtime role without another DBA step.
* **The runtime role works without `CREATE` anywhere,** provided migrations are off (or already applied) and the schema exists. This is a tested requirement, not an assumption: CI runs the runtime paths as a role granted exactly the statements below.

```sql
-- Run once, as a superuser or the database owner (database "app" here).
CREATE ROLE postkeep_owner LOGIN PASSWORD '…';
CREATE ROLE postkeep_app   LOGIN PASSWORD '…';

-- The owner needs no CREATE on the database when the schema exists already.
CREATE SCHEMA postkeep AUTHORIZATION postkeep_owner;

-- Runtime role: DML on the schema and nothing else.
GRANT USAGE ON SCHEMA postkeep TO postkeep_app;
ALTER DEFAULT PRIVILEGES FOR ROLE postkeep_owner IN SCHEMA postkeep
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO postkeep_app;

-- If your server revokes CONNECT from PUBLIC:
GRANT CONNECT ON DATABASE app TO postkeep_owner, postkeep_app;

-- After the first "postkeepd migrate up" (as postkeep_owner), tables exist and the
-- default privileges above have already covered them. For tables that existed
-- before the ALTER DEFAULT PRIVILEGES, run once as postkeep_owner:
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA postkeep TO postkeep_app;
```

* A different schema name replaces `postkeep` throughout.
* **Single-role setups** (a hobby database, or Stefan's own) work as today: one role that owns the schema, `database.migrate` left on, and no `migrate_url`.
* On Postgres 15 and later, the `public` schema no longer grants `CREATE` to ordinary roles, so the runtime role is read- and write-only by default even without a `REVOKE`. This is one more reason the floor in D8 is 15.

### D8: Postgres versions and CI

* **Support policy.** Postkeep supports every Postgres major version that upstream supports, and no version beyond its end-of-life date. As of 2026-12-07 that is **15 through 19**. This lowers ADR-0006's "16+" floor to 15, which is non-breaking, as ADR-0006 said lowering would be.
* **Every PR (the required `go` job):** the oldest and the newest supported major, as two service containers. Today that is **15 and 19**. The change from today's CI is replacing the Postgres 16 container with 15, so peak runner RAM does not grow. Images are pinned by digest as now. On those two, the job runs the `store/postgres` suite in the default schema and again in a non-default schema, plus the least-privilege role test from D7.
* **Scheduled workflow (weekly, on demand, and as a gate for `v*` tags), not a required check:** the same `store/postgres` suite on the middle majors (16, 17, 18), one container at a time, and the pooler test from D5. It reuses the same service definitions, so it only adds minutes at off-peak times.
* **Rolling forward.**
  * **New major.** When upstream releases a major, the newest CI slot moves to it within 30 days, or before the next Postkeep release if that comes first. The previous newest joins the scheduled set.
  * **Oldest reaches end of life.** The CI oldest slot moves up in the first PR after the end-of-life date on the versioning page. The first Postkeep release after that date may drop the support, as a CHANGELOG Breaking note. Dropping it earlier than the end-of-life date is not allowed. The next such date is 2027-11-11 (15).
  * The versioning page is the single source. The CI file and `docs/postgres.md` carry the date they were last checked.
* **Compatibility of the shipped schema with 15.** No migration uses a feature newer than 15 (identity columns, partial and unique partial indexes, `jsonb`, `ON CONFLICT … DO UPDATE`, `FOR UPDATE SKIP LOCKED`, CHECK constraints). The required-job run on 15 is what proves it for the queries, and the implementation slice reports any failure rather than working around it.

### Consequences

* Good, because a new user needs one env var, and `go install` users keep today's small SQLite-only binary.
* Good, because the same migrations and the same `drivertest` run unchanged on the daemon's Postgres path.
* Good, because DBAs can keep DDL under their control (migrations off, owner/runtime split, a separate command) and Postkeep stays out of the app's namespace.
* Good, because concurrent starters and replicas cannot race on migrations or leak a session lock into a pooler.
* Good, because the support policy follows upstream, so "which Postgres do you support?" has a one-line answer.
* Neutral, because the library API and the default (`postkeep`) schema path do not change; the schema option and `WithPostgresMigrate` are additive.
* Bad, because every release download and the image grow by about 3.7 MB for people who only use SQLite. This is what Stefan chose, and `go install` is the lean path.
* Bad, because the schema rewrite adds a string-substitution layer in front of generated SQL. It is a no-op for the default schema and guarded by tests, but it is new code in a hot path.
* Bad, because the default binary has about 0.16 MB of budget left, so ordinary feature work will reach the ceiling soon.
* Bad, because dropping a Postgres major at its end of life is a breaking change for anyone still on it. The policy makes the date predictable.
* Bad, because darwin binaries are not executed by CI.
* Bad, because `postkeepd migrate` is new surface (the only subcommand) and `database.*` adds eight keys to the config.

### Confirmation

* **Build and size.** CI builds `postkeepd` with and without `-tags postgres`, runs vet, lint and `go test ./cmd/postkeepd` on both, and fails when the stripped `linux/arm64` binary exceeds its ceiling in the committed budget file (17.0 MB default, 21.0 MB tagged).
* **Selection and error.** Tests for scheme selection (`postgres`, `postgresql`, `sqlite:`, no scheme, key/value DSN, both `url` and `url_file`), redaction (the password never appears in any error or log line, checked with a distinctive value as in PK-95's tests), and the D3 message from a binary built without the tag.
* **Schema.** The rewrite test, and the conformance suite plus the migration tests under a non-default schema on 15 and 19. A test that `EnqueueTx` through the caller's pool lands in the configured schema. A test that two schemas in one database do not wake each other.
* **Migrations.** Two to eight concurrent `migrate up` runs on an empty database all succeed and apply each migration once, including the schema bootstrap. `database.migrate=false` against an empty or older database refuses to start with the D6 message. `migrate status` exit codes (0, 3, 1). A held conflicting lock makes DDL fail at the lock timeout rather than hang.
* **Roles.** Create the two roles with exactly the D7 SQL, run `migrate up` as the owner, then run the full runtime suite as the runtime role with no `CREATE` anywhere.
* **Poolers (scheduled).** The suite through PgBouncer in transaction mode, with `database.listen=false` and `default_query_exec_mode=exec`.
* **Versions.** The required job's two containers are asserted to be the oldest and the newest supported major in the support file (a one-line check that fails when the file's date is stale by more than 60 days).
* Parker reviews the implementation PRs against this ADR.

## Pros and Cons of the Options

### D1a: A build tag (decided)

* Good, because one source tree and one config produce a lean `go install` binary and a full release binary
* Good, because `go install -tags postgres` lets anyone build the full one
* Bad, because there are two build variants to keep compiling, vetting and linting

### D1b: A second binary

A separate `postkeepd-pg` command.

* Good, because the default binary is physically unchanged
* Bad, because there are two names to document, install and support, and the config surface would split or be duplicated
* Bad, because the Docker image and the releases would need two of everything

### D1c: A runtime plugin or helper process

Go's `plugin` package, or a separate storage process.

* Good, because the core stays small
* Bad, because `plugin` needs cgo and an identical toolchain, which ends the single static `CGO_ENABLED=0` binary and does not work on every target
* Bad, because a helper process adds a network or IPC boundary, a lifecycle and a second thing to deploy, for a storage layer that is one pgx import

### D1d: Always include Postgres

* Good, because there is one build and nothing to explain
* Bad, because every `go install` user pays about 3.7 MB, which overrides the size budget (ADR-0006) and Stefan's decision

### D2a: One URL setting, scheme picks the driver

* Good, because it is one variable, familiar from other tools, and a `_file` variant fits Kubernetes secrets
* Good, because it passes TLS and tuning through without Postkeep re-implementing any of it
* Bad, because a URL cannot carry every pgx option, so key/value DSNs are not accepted

### D2b: A Postgres setting next to `db`

* Good, because `db` keeps its exact meaning
* Bad, because two settings can conflict, and the user has to learn that `db` means SQLite only

### D2c: Key/value DSNs and `PG*` variables only

* Good, because it matches psql
* Bad, because there is nothing to select a driver on and nothing safe to redact

### D3a: Fail at startup with guidance

* Good, because the message names the fix and nothing runs half-configured
* Bad, because it is one more message to keep correct when URLs or names change

### D3b: Fall back to SQLite

* Bad, because it silently starts a new empty database, and the operator may not notice until data is missing

### D3c: A generic "unknown scheme" error

* Neutral, because it is correct but does not tell the user how to get a Postgres build

### D4a: Qualify in place, substitute at the driver seam

* Good, because sqlc, the generated code, the schema tests and every existing install are unchanged
* Good, because `EnqueueTx` is correct whatever the caller's `search_path` is
* Bad, because there is a rewrite step, which needs its own tests

### D4b: Unqualified SQL plus `search_path`

* Good, because the SQL would be plain
* Bad, because `EnqueueTx` runs in the caller's transaction and session, where Postkeep must not change `search_path`
* Bad, because session `SET` does not survive transaction pooling

### D4c: Template the SQL at build time

* Good, because there is no runtime rewrite
* Bad, because the generated Go would need a template per schema, which is incompatible with a runtime setting

### D4d: A table prefix

* Bad, because ADR-0006 D3 already rejected it: it mixes with app tables and cannot be revoked as a group

### D5a: No session state, exec-mode through the DSN

* Good, because it needs no detection and no new setting
* Bad, because the pooled setup needs two documented switches (`listen` off and an exec-mode parameter)

### D5b: Auto-detect poolers

* Bad, because it is unreliable, and a wrong guess breaks LISTEN or statements

### D5c: Require direct connections

* Bad, because it excludes the pooled endpoints that managed services push people towards

### D6a: Transaction-level lock, switchable on-start migration, and a command

* Good, because it works for single-role setups and DBA-controlled ones, and under poolers
* Good, because the lock cannot leak
* Bad, because a transaction-level lock is re-taken for each migration, so another process can slip in between two of them (the re-read under the lock covers that)

### D6b: A session-level lock

* Good, because it is what ADR-0006 built and it holds across all migrations
* Bad, because it can leak into a pool, and it is unsafe behind transaction poolers

### D6c: An external migration tool only

* Good, because DBAs already have tools
* Bad, because it breaks the one-setting quick start, and the docs would have to explain a second tool

### D7a: An owner/runtime split with a single-role path

* Good, because DDL and DML are separated and a compromised runtime credential cannot change the schema
* Bad, because it takes two roles and some SQL to set up, which is why the single-role path stays the quick start

### D7b: One role

* Neutral, because it is the simplest, but the runtime role could then drop Postkeep's tables

### D7c: Superuser only

* Bad, because it is not available on managed services and is unsafe on shared ones

### D8a: Every supported major, oldest and newest on PRs

* Good, because the two ends catch most compatibility breaks, and the required job's RAM does not grow
* Bad, because middle majors are caught on a schedule, not on the PR that breaks them

### D8b: The newest only

* Bad, because it would claim support for versions nobody tests

### D8c: A fixed floor not tied to upstream

* Bad, because users on a supported Postgres could be told they are unsupported, or Postkeep would keep testing a version its own users have left

## More Information

### Needs Stefan

Nothing here is a one-way door in the sense of ADR-0006's D4, but four items are commitments that users will build on, so each has a lean and waits for a nod. None of them blocks starting the library-side implementation slices.

1. **Setting names.** `database.url` / `POSTKEEP_DATABASE_URL` and the other `database.*` keys, `postkeepd migrate`, and the `postgres` build tag all appear in other people's manifests and CI. Pre-1.0 renames are allowed with a CHANGELOG note, but they are expensive for users. **Lean: as written.**
2. **The support floor follows upstream end of life.** Lowering to 15 is free. The commitment is to drop a major in the first release after its end-of-life date (15 on 2027-11-11). **Lean: follow upstream.** The alternative is a longer tail, at the cost of testing versions upstream no longer patches.
3. **Binary-size ceiling.** The default binary is 16.84 MB against a 17.0 MB ceiling, which leaves 0.16 MB. Either ordinary features hit the ceiling within a release or two, or the ceiling moves. **Lean: keep 17.0 MB as the guard for now and have the CI check fail loudly, so raising it is a visible decision.** If it would force dropping a feature, that is a product trade-off and it comes back to Stefan.
4. **`public` is not allowed as the Postkeep schema.** **Lean: reject it.** Allowing it later is additive.

### Rollout

PK-101 is split into slices after this ADR is accepted. The order matters: no Postgres code lands in `postkeepd` before this ADR is merged.

1. **This ADR.**
2. **Library schema and migrator.** `WithPostgresSchema` and `Options.Schema`, the substitution wrapper and its tests, the per-schema notify channel, the transaction-level lock with a bootstrap transaction and `lock_timeout`, `WithPostgresMigrate(false)`, and exported migrate and status helpers. Tests: a non-default schema, concurrent migrators, and the runtime role without `CREATE`.
3. **`postkeepd` wiring.** The two tag files, the `database.*` config, DSN selection and redaction, the D3 error, the startup version check, the connect retry, the TLS warning, and driver listing in `-version`.
4. **`postkeepd migrate up|status`.**
5. **Build and release.** `-tags postgres` in the Makefile, GoReleaser (with darwin amd64 and arm64) and the image build. Both variants in CI, and the size check with its budget file. The Dockerfile itself does not change.
6. **CI.** Replace the Postgres 16 container with 15, add the schema and role tests, and add the scheduled workflow (16–18, plus PgBouncer) and the release gate.
7. **Docs.** The quickstart (under 10 minutes on an existing Postgres), the role and grants page, a poolers section, a CNPG and init-container example, the k8s manifest example that uses an existing Postgres, updates to `docs/postgres.md` (Postgres 15 or newer) and `docs/configuration.md`, and the first release notes.

Out of scope, as in PK-101 and the kickoff: a SQLite-to-Postgres migration, several databases in one UI, multi-replica or HA `postkeepd` (the lock protects migrations only, and nothing here claims several daemons can share one database), and Postgres-specific UI changes.

### Evidence gathered for this ADR

* Sizes in D1 are builds of `main` at f7b4c85 with and without a reference that links the Postgres driver into `postkeepd`.
* On a local PostgreSQL 17.12, a database with the D7 SQL applied: the owner applied migrations 0001 and 0002; the runtime role then ran select, insert (identity columns, no sequence grant), update, delete, `pg_notify` and a read of the version table, and was refused `CREATE` in the schema, in `public` and on the database, plus `TRUNCATE` and `DROP`. Running `CREATE SCHEMA IF NOT EXISTS` from 8 concurrent sessions, 20 rounds, produced 11 duplicate key errors. Versions 15 and 19 are covered by the required CI job once slice 6 lands.
* The Postgres version facts are from the versioning page on 2026-12-07.

### Clean room

This ADR was written from Postkeep's own code, its tickets, and the Postgres, pgx and PgBouncer documentation. No other job library's code, schema or documentation was consulted.

Revisit if a supported Postgres major changes the claim queries or the notify behaviour, if pgx changes how it handles poolers, if the size ceiling moves, or when multi-replica `postkeepd` is considered.

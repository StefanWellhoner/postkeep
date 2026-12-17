# What Postkeep supports

This page lists the Postgres versions, poolers and platforms Postkeep supports and how CI tests each of them. The policy behind it is [ADR-0008](adr/0008-postgres-packaging-and-operations.md) D5 and D8. `scripts/check-postgres-support.sh` reads this file in CI, so keep the table format and the "Last checked" line as they are.

## Postgres

Postkeep supports every Postgres major version that upstream supports, and none past its end-of-life date. When a major reaches end of life, the first Postkeep release after that date may drop it, with a Breaking note in the CHANGELOG. A new major replaces the newest CI slot within 30 days of its release, or before the next Postkeep release if that comes first.

Last checked: 2026-12-17 against https://www.postgresql.org/support/versioning/

| Postgres major | Upstream end of life | Tested in CI |
|---|---|---|
| 19 | 2031-11-19 | every PR (required `Go checks` job), plus PgBouncer weekly and at release |
| 18 | 2030-11-14 | weekly and at release |
| 17 | 2029-11-08 | weekly and at release |
| 16 | 2028-11-09 | weekly and at release |
| 15 | 2027-11-11 | every PR (required `Go checks` job) |

Postgres 14 and older are not supported.

"Weekly and at release" is the `Postgres versions` workflow (`.gitea/workflows/postgres-versions.yml`). The release workflow (`.gitea/workflows/publish.yml`) runs the same matrix on every `v*` tag and publishes nothing unless it passes. On every PR, CI checks that the required job's two Postgres containers are the oldest and the newest major in this table, that the weekly and release matrices cover the majors in between, and that the "Last checked" date is no more than 60 days old.

## Poolers

| Setup | LISTEN wake-ups | Status |
|---|---|---|
| Direct connection | yes | supported, tested on every PR |
| PgBouncer, session mode | yes | supported (behaves like a direct connection), not tested separately |
| PgBouncer, transaction mode | no: set `database.listen: false` | **supported and tested**, with `default_query_exec_mode=cache_describe` in the URL |
| Other transaction-mode poolers (for example the pooled endpoints of Neon or Supabase) | no | should work with the same recipe, not yet verified |

The PgBouncer test runs the shared store conformance suite through PgBouncer in transaction mode with `max_prepared_statements = 0`, so it does not rely on PgBouncer's prepared-statement support. The release gate also runs the release `postkeepd` binary through it. See [Poolers and LISTEN](postgres.md#poolers-and-listen) for the recipe. Run migrations (`postkeepd migrate` or `database.migrate_url`) on a direct connection.

Running several `postkeepd` replicas against one database is not supported (ADR-0008, out of scope for v0.3).

## Platforms

| Artifact | Platforms | Databases | Tested |
|---|---|---|---|
| Release binaries (GoReleaser archives) | linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 | SQLite and Postgres (`-tags postgres`) | linux binaries run in CI; darwin binaries are built on every PR and their build settings are checked at release, but CI does not run them |
| Container image | linux/amd64, linux/arm64 | SQLite and Postgres | the native-arch image runs at release; both are built on every PR |
| `go install …/cmd/postkeepd@latest` | any platform Go and modernc.org/sqlite support | SQLite only; add `-tags postgres` for Postgres | linux in CI |
| Go library (`postkeep`, `store/postgres`) | Go 1.27 or newer | SQLite and Postgres, no build tag needed | linux in CI |

All official binaries are static (`CGO_ENABLED=0`). There are no Windows builds. The darwin binaries are not signed; see [macOS downloads](development.md) if macOS refuses to run one. CI runs on a single arm64 runner (Raspberry Pi 5).

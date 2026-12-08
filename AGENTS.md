# Postkeep

Hybrid Go SDK/daemon (`postkeepd`) + embedded React/TypeScript web UI (`ui/web`).

## Toolchain

- **Backend:** `go` only (`make build`, `make test`, `make lint`, `make check`).
- **Frontend:** `pnpm --dir ui/web` exclusively — never `npm` or `yarn`. After UI changes, run `make ui` and commit the rebuilt `ui/web/dist`.
- **SQL (`store/sqlite/queries/` or `store/postgres/queries/`):** Run `make generate` before testing and committing (verified by `make generate-check`).

## Package Boundaries

- **Public API:** Root package (`client.go`, `routing.go`, `sources.go`, `worker.go`, `attempt.go`, `timeline.go`, `metrics.go`, `doc.go`), plus opaque driver constructors `sqlite.go` (`NewSQLite`) and `postgres.go` (`NewPostgres`).
- **Private helpers:** `internal/` (external modules must not import).
- **Driver isolation:** Domain pipelines (`forward/`, `retention/`, `source/`) depend only on `store` interfaces (`Store`, `EventStore`, `JobStore`, `QueueStore`, `Notifier`), enforced mechanically by `depguard` in `.golangci.yml`. Wire concrete drivers only in `cmd/postkeepd`, root constructors (`sqlite.go`, `postgres.go`), or `examples/`.

## Errors & Safety

- Exported sentinels use `Err` prefix (`store/errors.go`, `store/deadletter.go`); custom error types end in `Error`.
- Never ignore errors with `_`; never `panic` in library/worker paths. (`%w` wrapping and `errors.Is`/`errors.As` are enforced by `errorlint` in `.golangci.yml`.)

## Clean Room

Independent clean-room project: do not copy, translate, or paraphrase code, schema, UI, or docs from River, River Pro, or River UI; do not read River Pro source.

## Config & Commits

- Keep daemon/config changes aligned with `postkeepd.example.yaml`.
- Never commit built binaries; build into `bin/` (gitignored) and stage files by path.
- Every commit must carry a DCO `Signed-off-by` line (`git commit -s`).

## Verify

`make lint && make test` (or `make check` before opening a PR).

## Scoped Rules

| Scope | Canonical Rule |
| :--- | :--- |
| Root SDK & daemon | `.cursor/rules/backend/sdk-daemon.mdc` |
| Domain pipelines (`forward/`, `retention/`, `source/`) | `.cursor/rules/backend/pipelines.mdc` |
| Storage contracts & `drivertest` | `.cursor/rules/backend/store/contracts.mdc` |
| SQLite driver | `.cursor/rules/backend/store/sqlite.mdc` |
| Postgres driver | `.cursor/rules/backend/store/postgres.mdc` |
| React / TypeScript UI | `.cursor/rules/frontend/react-ts.mdc` |
| Embedded SPA bridge (`ui/`) | `.cursor/rules/frontend/embed-bridge.mdc` |
| CI, Make & tooling governance | `.cursor/rules/ci/governance.mdc` |

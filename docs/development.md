# Development, build and CI

`postkeepd` is a single `CGO_ENABLED=0` static binary (modernc SQLite) that embeds the web UI, so `go build` / `go get` need no C compiler or Node. The same binary is built for linux/amd64 (laptops and servers) and linux/arm64 (Raspberry Pi):

```sh
make build                 # host arch, into bin/postkeepd (SQLite only, like `go install`)
make build-postgres        # host arch with -tags postgres, into bin/postkeepd-postgres
make build-linux           # linux/amd64 and linux/arm64, with -tags postgres (the image input)
make size-check            # binary-size budget (see below)
make image                 # docker buildx for linux/arm64 and linux/amd64 (no push)
make release-snapshot      # GoReleaser snapshot archives in dist/ (needs goreleaser)
./bin/postkeepd -version   # stamped by the Makefile or GoReleaser
```

`TestLinuxStaticBinaries` cross-compiles those two Linux binaries and checks they are statically linked. It is skipped unless `POSTKEEP_STATIC_BINARY_TEST=1` is set, so a normal `go test` stays fast. CI enables it on pushes to `main` and on `v*` releases; run it locally with `POSTKEEP_STATIC_BINARY_TEST=1 go test ./cmd/postkeepd -run TestLinuxStaticBinaries`.

**Build tag.** `postkeepd` links the Postgres driver only when built with `-tags postgres` ([ADR-0008](adr/0008-postgres-packaging-and-operations.md) D1). Plain `go install` and `make build` are SQLite-only. The official artifacts (the image, `make build-linux`, and every GoReleaser archive) are built with the tag; `./bin/postkeepd -version` prints `drivers: sqlite, postgres` for them. `make vet` and `make lint` run once without and once with the tag, and CI also runs `go test -tags postgres ./cmd/postkeepd`.

**Size budget.** `make size-check` (and a CI step) builds the stripped, `-trimpath` linux/arm64 binary with and without the tag and fails if either is over its ceiling in [`scripts/size-budget.env`](../scripts/size-budget.env): 17,000,000 bytes for the default build (ADR-0006's 16.5 MB plus 0.5 MB) and 21,000,000 for the Postgres build. It also checks that the default binary links no pgx symbols. Raising a ceiling is a reviewed change to that file.

[`.goreleaser.yml`](../.goreleaser.yml) produces the Linux and macOS (darwin) archives for amd64 and arm64, all with `-tags postgres`, plus checksums, and builds the [runtime image](container.md) with `skip_push: true`. Pushes to `main` publish the multi-arch image to the Gitea registry as `gitea.wellhoner.com/stefan.wellhoner/postkeep:<commit SHA>` (and `:main`), and `v*` tags run GoReleaser to publish a release and the versioned image ([`.gitea/workflows/publish.yml`](../.gitea/workflows/publish.yml), PK-46). The workflow needs the `REGISTRY_USERNAME` and `REGISTRY_TOKEN` Actions secrets.

**macOS downloads.** The darwin binaries in the release archives are not signed or notarised, so macOS may quarantine a downloaded `postkeepd` and refuse to run it. Remove the quarantine attribute after unpacking the archive:

```sh
xattr -d com.apple.quarantine ./postkeepd
```

Module path: `gitea.wellhoner.com/stefan.wellhoner/postkeep` (Go 1.27+). Local builds can set `GOTOOLCHAIN=go1.27.5` or rely on the `toolchain go1.27.5` line in `go.mod`.

`go get` / `go build ./...` need no Node — the built-in web UI is prebuilt and committed, then embedded in `postkeepd`.

See [CONTRIBUTING.md](../CONTRIBUTING.md) for DCO sign-off and clean-room rules.

## Continuous integration

Workflows live in [`.gitea/workflows`](../.gitea/workflows): [`ci.yml`](../.gitea/workflows/ci.yml) runs the Go checks (gofmt, vet, golangci-lint, tests) and the DCO check on every pull request, [`ui.yml`](../.gitea/workflows/ui.yml) covers the web UI, and [`publish.yml`](../.gitea/workflows/publish.yml) publishes images and releases. See [CONTRIBUTING.md](../CONTRIBUTING.md) for DCO sign-off.

## Postgres driver tests

`store/postgres` (PK-50, [ADR-0006](adr/0006-postgres-storage-driver.md)) is tested against a real Postgres 15 or newer. Point `POSTKEEP_TEST_POSTGRES_URL` at a `postgres://` URL for a role that can create and drop databases. The tests migrate one template database per run, give every test its own copy (`CREATE DATABASE … TEMPLATE`), and drop it afterwards, so a shared development server is left as it was:

```sh
POSTKEEP_TEST_POSTGRES_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  go test -race ./store/postgres/
```

Without the URL the Postgres tests skip, so `make test` works with no database. CI runs `postgres` (Postgres 19, the newest supported major) and `postgres15` (the oldest) service containers in the `Go checks` job ([ADR-0008](adr/0008-postgres-packaging-and-operations.md) D8), runs the whole module against the first and `./store/postgres/` and the `-tags postgres` `./cmd/postkeepd` tests again against the second, and sets `POSTKEEP_REQUIRE_POSTGRES=1`, which turns a missing or unreachable database into a failure, so the required check cannot pass by skipping. The service's user and password are throwaway CI-only values. The majors in between (16 to 18) run the same two packages in the weekly, non-required [`postgres-versions.yml`](../.gitea/workflows/postgres-versions.yml), one container at a time.

`make generate` runs sqlc for both drivers, and `make generate-check` (the CI drift step) fails if either driver's committed generated Go is out of date.

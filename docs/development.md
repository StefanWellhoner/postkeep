# Development, build and CI

`postkeepd` is a single `CGO_ENABLED=0` static binary (modernc SQLite) that embeds the web UI, so `go build` / `go get` need no C compiler or Node. The same binary is built for linux/amd64 (laptops and servers) and linux/arm64 (Raspberry Pi):

```sh
make build                 # host arch, into bin/postkeepd
make build-linux           # linux/amd64 and linux/arm64
make image                 # docker buildx for linux/arm64 and linux/amd64 (no push)
make release-snapshot      # GoReleaser snapshot archives in dist/ (needs goreleaser)
./bin/postkeepd -version   # stamped by the Makefile or GoReleaser
```

`TestLinuxStaticBinaries` cross-compiles those two Linux binaries and checks they are statically linked. It is skipped unless `POSTKEEP_STATIC_BINARY_TEST=1` is set, so a normal `go test` stays fast. CI enables it on pushes to `main` and on `v*` releases; run it locally with `POSTKEEP_STATIC_BINARY_TEST=1 go test ./cmd/postkeepd -run TestLinuxStaticBinaries`.

[`.goreleaser.yml`](../.goreleaser.yml) produces the two Linux archives plus checksums, and builds the [runtime image](container.md) with `skip_push: true`. Pushes to `main` publish the multi-arch image to the Gitea registry as `gitea.wellhoner.com/stefan.wellhoner/postkeep:<commit SHA>` (and `:main`), and `v*` tags run GoReleaser to publish a release and the versioned image ([`.gitea/workflows/publish.yml`](../.gitea/workflows/publish.yml), PK-46). The workflow needs the `REGISTRY_USERNAME` and `REGISTRY_TOKEN` Actions secrets.

Module path: `gitea.wellhoner.com/stefan.wellhoner/postkeep` (Go 1.27+). Local builds can set `GOTOOLCHAIN=go1.27.4` or rely on the `toolchain go1.27.4` line in `go.mod`.

`go get` / `go build ./...` need no Node — the built-in web UI is prebuilt and committed, then embedded in `postkeepd`.

See [CONTRIBUTING.md](../CONTRIBUTING.md) for DCO sign-off and clean-room rules.

## Continuous integration

Workflows live in [`.gitea/workflows`](../.gitea/workflows): [`ci.yml`](../.gitea/workflows/ci.yml) runs the Go checks (gofmt, vet, golangci-lint, tests) and the DCO check on every pull request, [`ui.yml`](../.gitea/workflows/ui.yml) covers the web UI, and [`publish.yml`](../.gitea/workflows/publish.yml) publishes images and releases. See [CONTRIBUTING.md](../CONTRIBUTING.md) for DCO sign-off.

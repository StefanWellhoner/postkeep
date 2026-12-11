# Contributing to Postkeep

Thanks for your interest in Postkeep. This guide covers DCO sign-off, the clean-room rule, and a few local build notes.

## Developer Certificate of Origin (DCO)

Postkeep uses the [Developer Certificate of Origin](https://developercertificate.org/) instead of a contributor licence agreement. By signing off a commit, you certify that you wrote the change, or otherwise have the right to submit it under the project's [MIT licence](LICENSE).

Every commit must carry a `Signed-off-by` line with your real name and an email address you can be reached at:

```
Signed-off-by: Jane Developer <jane@example.com>
```

Git adds it for you when you commit with `-s`:

```sh
git commit -s -m "Describe your change"
```

Forgot to sign off? Fix the last commit with `git commit --amend -s --no-edit`, or several commits with `git rebase --signoff <base>`, then push your branch again.

Pull requests with unsigned commits can't be merged. The DCO job in `.gitea/workflows/ci.yml` enforces this on every pull request.

## Clean room

Postkeep is an independent, clean-room project. When contributing:

- Don't copy, translate or paraphrase source code, database schema, UI layout or documentation from River, River Pro or River UI, even where their licence would allow it.
- Don't install, subscribe to or read the code of River Pro.
- Work from public, high-level descriptions and general patterns, and write everything in your own words.
- If a design was influenced by a public source, mention it (with a link) in your pull request description.

## Local build notes

Useful targets live in the root `Makefile` (`make help`).

### Go

```sh
make build
make test
make build-linux           # CGO_ENABLED=0 linux/amd64 and linux/arm64, with -tags postgres
```

`go get` / `go build ./...` need no Node or C compiler — the built web UI is prebuilt under `ui/web/dist` and embedded in `postkeepd`, and SQLite is the pure-Go modernc driver. `make build-linux` cross-compiles the two Linux binaries; `make image` then runs `docker buildx build --platform linux/arm64,linux/amd64` (no registry push). `make release-snapshot` runs GoReleaser locally into `dist/` and builds the same images with `skip_push: true` (pushing happens only in CI: `.gitea/workflows/publish.yml` on `main` and `v*` tags, using the `REGISTRY_USERNAME` / `REGISTRY_TOKEN` Actions secrets; PR builds never push).

The k3s manifests are [`deploy/k3s`](deploy/k3s). `go test ./deploy/k3s` checks the single replica, the Recreate strategy, the `local-path` claim, and the probe paths. Render them with `kubectl kustomize deploy/k3s` (or `kubectl apply -k deploy/k3s` against a cluster). Flux image automation lives in [`deploy/flux`](deploy/flux); `go test ./deploy/flux` checks the registry, the semver policy, and that automation writes `./deploy/k3s`. Render those CRs with `kubectl kustomize deploy/flux` (or `kubectl apply -k deploy/flux` against a cluster that already runs Flux).

### sqlc

When you change SQL under `store/sqlite/queries/` or `store/postgres/queries/`, regenerate before testing and committing:

```sh
make generate
```

That runs `sqlc generate` in `store/sqlite` and `store/postgres`. CI fails if generated Go under either driver drifts (`make generate-check`).

### UI (`make ui`)

Node/pnpm is only needed if you change the React UI under `ui/web`:

```sh
make ui
```

That runs `pnpm install --frozen-lockfile` and `pnpm run build` in `ui/web`, writing to `ui/web/dist`. Commit the rebuilt dist with your UI change. The UI workflow (`.gitea/workflows/ui.yml`) runs only when `ui/web/**` changes and checks that the committed dist matches a fresh build.

### CI checks locally

To run the same Go hygiene checks as Gitea Actions (PK-70):

```sh
make check   # or: make ci
```

That runs `fmt-check`, `vet`, `lint` (needs `golangci-lint` v2.15+ on your PATH), `test` (`go test -race ./...`), `vuln` (needs `govulncheck`), and `generate-check`. On the Pi act_runner, CI probes race first and falls back to `make test-norace` when ThreadSanitizer rejects the host VMA range (common with 47-bit ARM64 Docker). `TestLinuxStaticBinaries` is skipped unless `POSTKEEP_STATIC_BINARY_TEST=1` is set (it cross-compiles linux/amd64 and linux/arm64). CI sets that on pushes to `main` and in the `v*` release job; pull-request Go checks leave it unset. To run it locally: `POSTKEEP_STATIC_BINARY_TEST=1 go test ./cmd/postkeepd -run TestLinuxStaticBinaries`. Each Go checks step runs through `scripts/ci-time.sh`, which logs `TIMING <step>: <n>s` and prints a summary table (slowest first) in the last step, "Timing summary" (PK-94).

Install helpers:

```sh
# golangci-lint (pick the asset for your OS/arch)
# https://github.com/golangci/golangci-lint/releases/tag/v2.15.0
# CI verifies the linux tarball sha256 against that release's checksums.txt
# before extracting (see .gitea/workflows/ci.yml).
go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
```

## Pull requests

- Keep pull requests small and focused, ideally one ticket per branch.
- Include tests for behaviour changes.
- Run `make check` (or at least `go vet` and `go test -race ./...`) before opening the pull request.
- Every commit must be DCO-signed (`git commit -s`).

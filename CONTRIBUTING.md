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

That runs `fmt-check`, `vet`, `lint` (needs `golangci-lint` v2.15+ on your PATH), `test` (`go test -race ./...`), `vuln` (needs `govulncheck`), and `generate-check`. CI always runs the tests with `-race`; on the arm64 runner it first installs a patched race runtime if needed (see [Race detector on the arm64 runner](#race-detector-on-the-arm64-runner)). `TestLinuxStaticBinaries` is skipped unless `POSTKEEP_STATIC_BINARY_TEST=1` is set (it cross-compiles linux/amd64 and linux/arm64). CI sets that on pushes to `main` and in the `v*` release job; pull-request Go checks leave it unset. To run it locally: `POSTKEEP_STATIC_BINARY_TEST=1 go test ./cmd/postkeepd -run TestLinuxStaticBinaries`. Each Go checks step runs through `scripts/ci-time.sh`, which logs `TIMING <step>: <n>s` and prints a summary table (slowest first) in the last step, "Timing summary" (PK-94).

Install helpers:

```sh
# golangci-lint (pick the asset for your OS/arch)
# https://github.com/golangci/golangci-lint/releases/tag/v2.15.0
# CI verifies the linux tarball sha256 against that release's checksums.txt
# before extracting (see .gitea/workflows/ci.yml).
go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
```

### Race detector on the arm64 runner

The Pi runner's arm64 kernel gives user space a 47-bit address space. The linux/arm64 race runtime shipped with Go 1.27.5 only accepts 48-bit and aborts with `FATAL: ThreadSanitizer: unsupported VMA range / Found 47 - Supported 48`, so CI used to fall back to running tests without `-race`.

[PK-104](https://pulse-engine.atlassian.net/browse/PK-104) removes that fallback. Every job that runs `-race` tests (`ci.yml` Go checks, `postgres-versions.yml`, and the release-gate jobs in `publish.yml`) first runs `scripts/ci-race-runtime.sh`, which:

1. Builds a race-instrumented test binary and starts it. If the stock race detector starts, nothing changes.
2. Only on linux/arm64, and only when the stock runtime fails with the VMA error above, downloads LLVM compiler-rt at the pinned revision [`51bfeff0e4b0757ff773da6882f4d538996c9b04`](https://github.com/llvm/llvm-project/commit/51bfeff0e4b0757ff773da6882f4d538996c9b04) (archive sha256 `50392d766c93ad7193197ae13288b26c19ef9b5d5ec66b3b8263a693696585a3`), applies Go's own `src/runtime/race/race_linux_arm64.patch` and `scripts/race-runtime/llvm-220040-arm64-vma47.patch` (LLVM [#220040](https://github.com/llvm/llvm-project/pull/220040), which makes the runtime accept 47-bit as well), and rebuilds `race_linux_arm64.syso` with the same flags Go's racebuild uses.
3. Installs the rebuilt syso into the GOROOT that `go env GOROOT` reports. The workflows set `GOTOOLCHAIN: go1.27.5`, so that is the toolchain Go actually uses, which can be the downloaded one in the module cache.
4. Probes again and fails the job if the race detector still cannot start. Any other probe failure also fails the job; `-race` is never skipped.

This needs no runner or kernel change. The rebuilt runtime stays inside the job's toolchain.

To remove the workaround once a Go release ships a linux/arm64 race runtime that accepts 47-bit VMA: bump the pinned toolchain, and if the script then logs `stock linux/arm64 race detector starts`, delete `scripts/ci-race-runtime.sh`, `scripts/race-runtime/` and the "Race runtime (linux/arm64 47-bit VMA)" steps from the three workflows.

## Pull requests

- Keep pull requests small and focused, ideally one ticket per branch.
- Include tests for behaviour changes.
- Run `make check` (or at least `go vet` and `go test -race ./...`) before opening the pull request.
- Every commit must be DCO-signed (`git commit -s`).

# Developer targets for Postkeep. CI (PK-9) should reuse these.

GO ?= go
CGO_ENABLED ?= 0
BIN_DIR := bin
BINARY := $(BIN_DIR)/postkeepd
VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# Build tags for the official artifacts (ADR-0008 D1). `make build` stays
# SQLite-only like a plain `go install`; the build-linux* targets (image input)
# and `build-postgres` include Postgres.
PG_TAGS ?= postgres
LDFLAGS ?= -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

.PHONY: all build build-postgres test run generate ui lint lint-postgres \
	support-check fmt-check vet vet-postgres test-postgres-cmd size-check \
	vuln generate-check check ci test-norace \
	build-linux build-linux-amd64 build-linux-arm64 \
	image release-snapshot clean help

all: build

build:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/postkeepd

# Same binary as the release assets and the image (ADR-0008 D1).
build-postgres:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -tags $(PG_TAGS) -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/postkeepd-postgres ./cmd/postkeepd

test:
	$(GO) test -race ./...

test-norace:
	$(GO) test ./...

run: build
	./$(BINARY) -config postkeepd.example.yaml

# sqlc output for every driver (store/sqlite, store/postgres).
SQLC_DRIVERS := store/sqlite store/postgres

generate:
	@for d in $(SQLC_DRIVERS); do \
		echo "sqlc generate: $$d"; \
		(cd $$d && $(GO) tool sqlc generate) || exit 1; \
	done

ui:
	@test -f ui/web/package.json || { echo "make ui: ui/web not set up yet (Node only needed for UI contributors)"; exit 1; }
	cd ui/web && pnpm install --frozen-lockfile && pnpm run build

# Runs both tag sets: the default pass, then a second pass with -tags postgres
# so the tagged postkeepd files cannot rot (ADR-0008 D1).
lint:
	@command -v golangci-lint >/dev/null || { echo "golangci-lint not found"; exit 1; }
	golangci-lint run ./...
	golangci-lint run --build-tags $(PG_TAGS) ./...

lint-postgres:
	@command -v golangci-lint >/dev/null || { echo "golangci-lint not found"; exit 1; }
	golangci-lint run --build-tags $(PG_TAGS) ./...

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...
	$(GO) vet -tags $(PG_TAGS) ./...

vet-postgres:
	$(GO) vet -tags $(PG_TAGS) ./...

# postkeepd tests with the Postgres driver linked. Without
# POSTKEEP_TEST_POSTGRES_URL the database-backed tests skip.
test-postgres-cmd:
	$(GO) test -tags $(PG_TAGS) ./cmd/postkeepd

# Fail if CI Postgres versions drift from docs/support.md or the table is stale.
support-check:
	bash scripts/check-postgres-support.sh

# Fail if the default or Postgres-tagged postkeepd outgrows scripts/size-budget.env.
size-check:
	bash scripts/check-size.sh

vuln:
	@command -v govulncheck >/dev/null || { echo "govulncheck not found; install: go install golang.org/x/vuln/cmd/govulncheck@v1.9.0"; exit 1; }
	govulncheck ./...

# Fail if sqlc output drifts from committed generated Go (PK-70).
generate-check: generate
	@git diff --exit-code -- $(SQLC_DRIVERS)
	@out=$$(git ls-files --others --exclude-standard -- $(SQLC_DRIVERS)); \
		if [ -n "$$out" ]; then echo "untracked sqlc output:"; echo "$$out"; exit 1; fi

# Local equivalent of the Gitea Actions Go job (PK-70).
check: support-check fmt-check vet lint test test-postgres-cmd size-check vuln generate-check
ci: check

build-linux: build-linux-amd64 build-linux-arm64

build-linux-amd64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -tags $(PG_TAGS) -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/postkeepd-linux-amd64 ./cmd/postkeepd

build-linux-arm64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -tags $(PG_TAGS) -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/postkeepd-linux-arm64 ./cmd/postkeepd

# Multi-arch runtime image from the pre-built linux binaries (PK-48).
# Does not load into the local daemon (multi-platform) and does not push
# (CI publishes via .gitea/workflows/publish.yml, PK-46). Requires docker buildx.
image: build-linux
	bash scripts/build-image.sh postkeep:local

# Local GoReleaser snapshot (linux/amd64 + linux/arm64 archives in dist/,
# plus per-arch images tagged postkeep:<version>-<arch> with skip_push).
# Registry publishing stays in PK-46.
release-snapshot:
	@command -v goreleaser >/dev/null || { echo "release-snapshot: goreleaser not found"; exit 1; }
	goreleaser release --snapshot --clean

clean:
	rm -rf $(BIN_DIR) dist/

help:
	@printf '%s\n' \
		'build              build bin/postkeepd (CGO_ENABLED=0 static, SQLite only, stamped -version)' \
		'build-postgres     build bin/postkeepd-postgres with -tags postgres (the release/image variant)' \
		'test               go test -race ./...' \
		'test-norace         go test ./... (no race detector)' \
		'run                build and run postkeepd' \
		'generate           go tool sqlc generate for store/sqlite and store/postgres' \
		'ui                 pnpm install && build in ui/web → ui/web/dist' \
		'lint               golangci-lint run ./... without and with -tags postgres' \
		'lint-postgres      golangci-lint run --build-tags postgres ./...' \
		'support-check      verify CI Postgres versions match docs/support.md and freshness' \
		'fmt-check          fail if gofmt -l is non-empty' \
		'vet                go vet ./... without and with -tags postgres' \
		'vet-postgres       go vet -tags postgres ./...' \
		'test-postgres-cmd  go test -tags postgres ./cmd/postkeepd' \
		'size-check         check the default and postgres linux/arm64 binary sizes against scripts/size-budget.env' \
		'vuln               govulncheck ./...' \
		'generate-check     make generate and fail on store/sqlite or store/postgres drift' \
		'check / ci         support-check fmt-check vet lint test test-postgres-cmd size-check vuln generate-check' \
		'build-linux        cross-build linux/amd64 and linux/arm64 with -tags postgres (image input)' \
		'build-linux-amd64  cross-build linux/amd64' \
		'build-linux-arm64  cross-build linux/arm64' \
		'image              build-linux + docker buildx for linux/arm64,linux/amd64 (no push)' \
		'release-snapshot   goreleaser --snapshot into dist/ (images with skip_push)' \
		'clean              remove bin/ and dist/'

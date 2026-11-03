# Developer targets for Postkeep. CI (PK-9) should reuse these.

GO ?= go
CGO_ENABLED ?= 0
BIN_DIR := bin
BINARY := $(BIN_DIR)/postkeepd

.PHONY: all build test run generate ui lint \
	build-linux-amd64 build-linux-arm64 release-snapshot clean help

all: build

build:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -o $(BINARY) ./cmd/postkeepd

test:
	$(GO) test -race ./...

run: build
	./$(BINARY)

generate:
	@command -v sqlc >/dev/null || { echo "sqlc not found; install with: go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest"; exit 1; }
	@if ls store/sqlite/queries/*.sql >/dev/null 2>&1; then \
		cd store/sqlite && sqlc generate; \
	else \
		echo "make generate: no store/sqlite/queries/*.sql yet; skipping"; \
	fi

ui:
	@test -f ui/web/package.json || { echo "make ui: ui/web not set up yet (Node only needed for UI contributors)"; exit 1; }
	cd ui/web && pnpm install --frozen-lockfile && pnpm run build

lint:
	@command -v golangci-lint >/dev/null || { echo "golangci-lint not found"; exit 1; }
	golangci-lint run ./...

build-linux-amd64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -o $(BIN_DIR)/postkeepd-linux-amd64 ./cmd/postkeepd

build-linux-arm64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -o $(BIN_DIR)/postkeepd-linux-arm64 ./cmd/postkeepd

# Local release smoke check once .goreleaser.yml exists (PK-9 / PK-45).
release-snapshot:
	@test -f .goreleaser.yml || { echo "release-snapshot: add .goreleaser.yml in the release/CI tickets"; exit 1; }
	goreleaser release --snapshot --clean

clean:
	rm -rf $(BIN_DIR)

help:
	@printf '%s\n' \
		'build              build bin/postkeepd (CGO_ENABLED=0 by default)' \
		'test               go test -race ./...' \
		'run                build and run postkeepd' \
		'generate           sqlc generate (skips until queries exist)' \
		'ui                 pnpm install && build in ui/web → ui/web/dist' \
		'lint               golangci-lint run ./...' \
		'build-linux-amd64  cross-build linux/amd64' \
		'build-linux-arm64  cross-build linux/arm64' \
		'release-snapshot   goreleaser --snapshot (needs config)' \
		'clean              remove bin/'

#!/usr/bin/env bash
# Postkeep Cloud Agent install: Go 1.27.4, Node 22, pnpm 10, linters, module cache, UI deps, binary.
set -euo pipefail

GO_VERSION=1.27.4
NODE_VERSION=22.23.4
PNPM_VERSION=10.33.4
GOLANGCI_LINT_VERSION=2.15.0
GOVULNCHECK_VERSION=v1.9.0

arch_name() {
  case "$(uname -m)" in
    x86_64|amd64) echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
  esac
}

if ! /usr/local/go/bin/go version 2>/dev/null | grep -q "go${GO_VERSION} "; then
  goarch="$(arch_name)"
  tmp="$(mktemp)"
  curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${goarch}.tar.gz" -o "$tmp"
  sudo rm -rf /usr/local/go
  sudo tar -C /usr/local -xzf "$tmp"
  rm -f "$tmp"
fi
sudo ln -sfn /usr/local/go/bin/go /usr/local/bin/go
sudo ln -sfn /usr/local/go/bin/gofmt /usr/local/bin/gofmt

export PATH="/usr/local/bin:${PATH}"
export GOTOOLCHAIN=local

NODE_HOME="${HOME}/.nvm/versions/node/v${NODE_VERSION}"
if [[ -x "${NODE_HOME}/bin/node" ]]; then
  sudo ln -sfn "${NODE_HOME}/bin/node" /usr/local/bin/node
  sudo ln -sfn "${NODE_HOME}/bin/npm" /usr/local/bin/npm
  sudo ln -sfn "${NODE_HOME}/bin/npx" /usr/local/bin/npx
  sudo ln -sfn "${NODE_HOME}/bin/corepack" /usr/local/bin/corepack
  if [[ -x "${NODE_HOME}/bin/pnpm" ]]; then
    sudo ln -sfn "${NODE_HOME}/bin/pnpm" /usr/local/bin/pnpm
  fi
elif ! /usr/local/bin/node -v 2>/dev/null | grep -q "v${NODE_VERSION}"; then
  goarch="$(arch_name)"
  case "$goarch" in
    amd64) nodearch=x64 ;;
    arm64) nodearch=arm64 ;;
  esac
  tmp="$(mktemp)"
  curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${nodearch}.tar.xz" -o "$tmp"
  sudo tar -C /usr/local --strip-components=1 -xJf "$tmp"
  rm -f "$tmp"
fi

if ! command -v pnpm >/dev/null 2>&1 || ! pnpm -v | grep -q '^10\.'; then
  corepack enable
  corepack prepare "pnpm@${PNPM_VERSION}" --activate
  if [[ -x "${NODE_HOME}/bin/pnpm" ]]; then
    sudo ln -sfn "${NODE_HOME}/bin/pnpm" /usr/local/bin/pnpm
  fi
fi
if [[ ! -e /usr/local/bin/pnpm ]]; then
  pnpm_path="$(command -v pnpm)"
  sudo ln -sfn "$pnpm_path" /usr/local/bin/pnpm
fi

if ! command -v golangci-lint >/dev/null 2>&1 || ! golangci-lint version 2>/dev/null | grep -q "${GOLANGCI_LINT_VERSION}"; then
  asset_arch="$(arch_name)"
  tmp="$(mktemp -d)"
  curl -fsSL "https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}/golangci-lint-${GOLANGCI_LINT_VERSION}-linux-${asset_arch}.tar.gz" | tar -xz -C "$tmp"
  sudo install -m 755 "$tmp/golangci-lint-${GOLANGCI_LINT_VERSION}-linux-${asset_arch}/golangci-lint" /usr/local/bin/golangci-lint
  rm -rf "$tmp"
fi

if ! command -v govulncheck >/dev/null 2>&1 || ! govulncheck -version 2>&1 | grep -q 'v1.9.0'; then
  sudo env PATH="/usr/local/bin:${PATH}" GOBIN=/usr/local/bin GOTOOLCHAIN=local \
    go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}"
fi

if [[ -f go.mod ]]; then
  repo=.
elif [[ -f repos/postkeep/go.mod ]]; then
  repo=repos/postkeep
else
  echo "postkeep checkout not found from $(pwd)" >&2
  exit 1
fi
cd "$repo"

go mod download
( cd store/sqlite && go tool sqlc version )
pnpm install --frozen-lockfile --dir ui/web
make build

echo "postkeep install ok: $(go version); node $(node -v); pnpm $(pnpm -v); $(golangci-lint version)"

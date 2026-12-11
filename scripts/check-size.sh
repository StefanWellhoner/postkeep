#!/usr/bin/env bash
# Fail if postkeepd outgrows the ceilings in scripts/size-budget.env
# (ADR-0008 D1, PK-101). Builds the stripped linux/arm64 binary twice, without
# and with -tags postgres, into a temporary directory (nothing is written to
# the repository), prints both sizes and the headroom, and checks that only
# the tagged build links the Postgres driver.
#
# Usage: check-size.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

# shellcheck source=size-budget.env
source scripts/size-budget.env
: "${POSTKEEPD_MAX_BYTES_DEFAULT:?missing in scripts/size-budget.env}"
: "${POSTKEEPD_MAX_BYTES_POSTGRES:?missing in scripts/size-budget.env}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail=0

check() {
	local name="$1" max="$2"
	shift 2
	local out="$tmp/postkeepd-$name"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '-s -w' "$@" -o "$out" ./cmd/postkeepd
	local size
	size="$(wc -c <"$out" | tr -d '[:space:]')"
	local headroom=$((max - size))
	if ((size > max)); then
		printf 'FAIL %-8s %d bytes > budget %d (over by %d)\n' "$name" "$size" "$max" "$((-headroom))" >&2
		fail=1
	else
		printf 'ok   %-8s %d bytes <= budget %d (headroom %d)\n' "$name" "$size" "$max" "$headroom"
	fi
}

# The size builds are stripped, so build an unstripped copy to read symbols.
# The library imports pgx even without the tag, so the package graph cannot
# tell the variants apart; the linker drops unused code, so symbols can.
nm_syms() {
	local out="$tmp/nm-$1"
	shift
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath "$@" -o "$out" ./cmd/postkeepd
	go tool nm "$out" | grep -c pgxpool || true
}
if [[ "$(nm_syms default)" != 0 ]]; then
	echo "FAIL default  the SQLite-only binary links pgx (pgxpool symbols found)" >&2
	fail=1
fi
if [[ "$(nm_syms postgres -tags postgres)" == 0 ]]; then
	echo "FAIL postgres the -tags postgres binary does not link pgx" >&2
	fail=1
fi

check default "$POSTKEEPD_MAX_BYTES_DEFAULT"
check postgres "$POSTKEEPD_MAX_BYTES_POSTGRES" -tags postgres

if ((fail)); then
	echo "Binary size check failed. If the growth is intended, raise the ceiling in scripts/size-budget.env in a reviewed change (ADR-0008 D1)." >&2
	exit 1
fi

#!/usr/bin/env bash
# Release gate smoke test for the GoReleaser output (PK-105, ADR-0008 D1, D5,
# D8). publish.yml runs it on a v* tag after "goreleaser release
# --skip=publish" and before the real release, so nothing is published unless
# the Postgres-tagged binaries and images work.
#
#   scripts/release-smoke.sh [dist-dir]     (default: dist)
#
# Checks:
#   1. Every postkeepd binary in dist/ (linux and darwin, amd64 and arm64) was
#      built with -tags postgres and CGO_ENABLED=0 (read with go version -m,
#      so non-native binaries are checked without running them).
#   2. The native linux binary lists "drivers: sqlite, postgres".
#   3. With POSTKEEP_SMOKE_DATABASE_URL (a direct connection to an empty
#      database): "migrate status" exits 3, "migrate up" exits 0, and "migrate
#      status" then exits 0. The server then starts with migrations off and
#      LISTEN off, on POSTKEEP_SMOKE_PGBOUNCER_URL if set (PgBouncer in
#      transaction mode) or else on the direct URL, reports ready, accepts a
#      webhook and lists the stored event.
#   4. With docker available (required when POSTKEEP_SMOKE_REQUIRE_DOCKER=1):
#      the native-arch image lists both drivers, and the other image exists
#      for its architecture.
#
# URLs are never printed: they carry the CI password.
set -euo pipefail

dist="${1:-dist}"
fail() { echo "release-smoke: FAIL: $*" >&2; exit 1; }
say() { echo "release-smoke: $*"; }

[ -d "$dist" ] || fail "no $dist directory; run goreleaser first"

# 1. Build settings of every binary.
mapfile -t bins < <(find "$dist" -type f -name postkeepd | sort)
for platform in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64; do
	found=""
	for b in "${bins[@]}"; do
		case "$b" in *"_${platform}"*) found="$b" ;; esac
	done
	[ -n "$found" ] || fail "no postkeepd binary for $platform in $dist"
	info="$(go version -m "$found")"
	grep -qE $'^\tbuild\t-tags=postgres$' <<<"$info" || fail "$found was not built with -tags postgres"
	grep -qE $'^\tbuild\tCGO_ENABLED=0$' <<<"$info" || fail "$found was not built with CGO_ENABLED=0"
	grep -qE $'^\tbuild\tGOOS='"${platform%_*}"'$' <<<"$info" || fail "$found has the wrong GOOS"
	grep -qE $'^\tbuild\tGOARCH='"${platform#*_}"'$' <<<"$info" || fail "$found has the wrong GOARCH"
	say "ok   $platform build settings ($found)"
done

# 2. The native binary runs and lists both drivers.
arch="$(go env GOARCH)"
native=""
for b in "${bins[@]}"; do
	case "$b" in *"_linux_${arch}"*) native="$b" ;; esac
done
[ -n "$native" ] || fail "no native linux/$arch binary"
"$native" -version >/tmp/release-smoke-version.txt 2>&1 || fail "$native -version exited non-zero"
grep -qx 'drivers: sqlite, postgres' /tmp/release-smoke-version.txt || fail "$native -version does not list both drivers"
say "ok   native binary lists sqlite and postgres"

# 3. Against Postgres: migrate, then serve (optionally through PgBouncer).
if [ -n "${POSTKEEP_SMOKE_DATABASE_URL:-}" ]; then
	tmp="$(mktemp -d)"
	pid=""
	cleanup() {
		if [ -n "$pid" ]; then
			kill "$pid" 2>/dev/null || true
			wait "$pid" 2>/dev/null || true
		fi
		rm -rf "$tmp"
	}
	trap cleanup EXIT

	migrate() {
		local rc=0
		env -u POSTKEEP_CONFIG POSTKEEP_DATABASE_URL="$POSTKEEP_SMOKE_DATABASE_URL" \
			"$native" migrate "$1" >"$tmp/migrate-$1.log" 2>&1 || rc=$?
		echo "$rc"
	}
	expect_migrate() {
		local cmd="$1" want="$2" rc
		rc="$(migrate "$cmd")"
		if [ "$rc" != "$want" ]; then
			cat "$tmp/migrate-$cmd.log" >&2
			fail "migrate $cmd exited $rc, want $want"
		fi
	}
	expect_migrate status 3
	expect_migrate up 0
	expect_migrate status 0
	say "ok   migrate status/up/status exit 3/0/0"

	runtime_url="${POSTKEEP_SMOKE_PGBOUNCER_URL:-$POSTKEEP_SMOKE_DATABASE_URL}"
	via="direct"
	if [ -n "${POSTKEEP_SMOKE_PGBOUNCER_URL:-}" ]; then via="PgBouncer"; fi
	port="${POSTKEEP_SMOKE_PORT:-18080}"
	cat >"$tmp/postkeepd.yaml" <<YAML
listen: "127.0.0.1:${port}"
log_level: "info"
auth:
  username: "smoke"
  password: "release-smoke-only"
webhook:
  endpoints:
    - name: smoke
YAML
	POSTKEEP_DATABASE_URL="$runtime_url" POSTKEEP_DATABASE_LISTEN=false POSTKEEP_DATABASE_MIGRATE=false \
		"$native" -config "$tmp/postkeepd.yaml" >"$tmp/server.log" 2>&1 &
	pid=$!
	base="http://127.0.0.1:${port}"
	server_fail() {
		cat "$tmp/server.log" >&2
		fail "$1"
	}
	ready=""
	for _ in $(seq 1 60); do
		if curl -fsS -o /dev/null "$base/readyz" 2>/dev/null; then
			ready=1
			break
		fi
		kill -0 "$pid" 2>/dev/null || break
		sleep 1
	done
	[ -n "$ready" ] || server_fail "postkeepd ($via) never reported ready"
	code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
		--data '{"smoke":true}' "$base/in/smoke")"
	case "$code" in
		2??) ;;
		*) server_fail "POST /in/smoke returned $code" ;;
	esac
	curl -fsS -u smoke:release-smoke-only "$base/api/events" >"$tmp/events.json" \
		|| server_fail "GET /api/events failed"
	grep -q '"endpoint":"smoke"' "$tmp/events.json" || server_fail "the webhook was not stored"
	say "ok   postkeepd on Postgres ($via, listen off, migrate off): ready, ingest, list"
else
	say "skip Postgres checks (POSTKEEP_SMOKE_DATABASE_URL not set)"
fi

# 4. Images.
if command -v docker >/dev/null 2>&1; then
	version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' "$dist/metadata.json")"
	[ -n "$version" ] || fail "no version in $dist/metadata.json"
	repo="${POSTKEEP_SMOKE_IMAGE:-gitea.wellhoner.com/stefan.wellhoner/postkeep}"
	for a in amd64 arm64; do
		img="${repo}:${version}-${a}"
		got="$(docker image inspect --format '{{.Architecture}}' "$img" 2>/dev/null)" || fail "image $img was not built"
		[ "$got" = "$a" ] || fail "image $img is $got, want $a"
		if [ "$a" = "$arch" ]; then
			docker run --rm "$img" -version >/tmp/release-smoke-image.txt 2>&1 || fail "$img -version exited non-zero"
			grep -qx 'drivers: sqlite, postgres' /tmp/release-smoke-image.txt || fail "$img does not list both drivers"
			say "ok   image $img runs and lists sqlite and postgres"
		else
			say "ok   image $img exists ($got)"
		fi
	done
elif [ "${POSTKEEP_SMOKE_REQUIRE_DOCKER:-}" = 1 ]; then
	fail "docker is required (POSTKEEP_SMOKE_REQUIRE_DOCKER=1) but not found"
else
	say "skip image checks (no docker)"
fi

say "all checks passed"

#!/usr/bin/env bash
# Build the postkeepd runtime image for linux/arm64 and linux/amd64 (PK-48).
# Does not push by default. With PUSH=1 it pushes (PK-46); registry login
# is the caller's job (see .gitea/workflows/publish.yml).
#
# Usage: build-image.sh TAG [EXTRA_TAG...]
#
# Tries the current buildx builder first. If that builder is the plain
# docker driver (the Pi act_runner job image cannot do a multi-platform
# build with it), fall back to a docker-container builder, still without
# pushing.
set -euo pipefail

tags=("${@:-postkeep:local}")
tag_args=()
for t in "${tags[@]}"; do tag_args+=(-t "$t"); done
push_args=()
if [[ "${PUSH:-0}" == "1" ]]; then push_args=(--push); fi

if ! command -v docker >/dev/null; then
	echo "build-image: docker not found" >&2
	exit 1
fi
docker buildx version

run_build() {
	docker buildx build --platform linux/arm64,linux/amd64 "${tag_args[@]}" "${push_args[@]}" .
}

log=$(mktemp)
trap 'rm -f "$log"' EXIT

if run_build 2>&1 | tee "$log"; then
	exit 0
fi

if ! grep -q 'Multi-platform build is not supported for the docker driver' "$log"; then
	exit 1
fi

echo "build-image: default docker driver cannot do multi-platform; using docker-container" >&2
if ! docker buildx inspect postkeep >/dev/null 2>&1; then
	docker buildx create --name postkeep --driver docker-container
fi
docker buildx use postkeep
docker buildx inspect --bootstrap
run_build

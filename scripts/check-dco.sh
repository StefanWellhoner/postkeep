#!/usr/bin/env bash
# Fail if any commit in a PR (base..head) lacks a Signed-off-by trailer.
set -euo pipefail

if [[ "${GITHUB_EVENT_NAME:-}" != "pull_request" ]]; then
  echo "DCO check is for pull_request events only; skipping."
  exit 0
fi

base_ref="${GITHUB_BASE_REF:-main}"
# Prefer the merge-base against origin/<base> so we cover the PR range.
git fetch --no-tags --prune origin "$base_ref"
base="$(git merge-base "origin/${base_ref}" HEAD)"
head_sha="$(git rev-parse HEAD)"

echo "Checking Signed-off-by on ${base}..${head_sha}"

missing=0
while IFS= read -r sha; do
  [[ -z "$sha" ]] && continue
  subject="$(git log -1 --format='%s' "$sha")"
  body="$(git log -1 --format='%B' "$sha")"
  if ! grep -qiE '^Signed-off-by: .+ <.+>$' <<<"$body"; then
    echo "MISSING Signed-off-by: $sha $subject"
    missing=$((missing + 1))
  else
    echo "OK $sha $subject"
  fi
done < <(git rev-list --no-merges "${base}..${head_sha}")

if [[ "$missing" -gt 0 ]]; then
  echo
  echo "$missing commit(s) missing a Signed-off-by trailer."
  echo "See CONTRIBUTING.md (git commit -s)."
  exit 1
fi

echo "All commits are signed off."

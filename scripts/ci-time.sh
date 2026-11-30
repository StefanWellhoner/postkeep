#!/usr/bin/env bash
# Time CI steps (PK-94). Prints one "TIMING" line per step and a summary table.
#
#   scripts/ci-time.sh start             record the job start (after checkout)
#   scripts/ci-time.sh run LABEL CMD...  run CMD, log its wall time, keep its exit code
#   scripts/ci-time.sh summary           print all timings, largest first
#
# "other (actions/cache/setup)" in the summary is the time since `start` that no
# `run` step accounts for, i.e. the setup-go and cache steps.
set -uo pipefail

dir="${CI_TIMING_DIR:-${RUNNER_TEMP:-/tmp}/postkeep-ci-timing}"
mkdir -p "$dir"
log="$dir/steps.tsv"

case "${1:-}" in
  start)
    date +%s >"$dir/start"
    : >"$log"
    ;;
  run)
    label="${2:?label required}"
    shift 2
    t0=$(date +%s)
    "$@"
    rc=$?
    secs=$(( $(date +%s) - t0 ))
    printf '%s\t%s\n' "$secs" "$label" >>"$log"
    echo "TIMING ${label}: ${secs}s (exit ${rc})"
    exit "$rc"
    ;;
  summary)
    [[ -s "$log" ]] || { echo "no timings recorded"; exit 0; }
    total=$(( $(date +%s) - $(cat "$dir/start") ))
    sum=$(awk -F'\t' '{s+=$1} END {print s+0}' "$log")
    other=$(( total - sum ))
    echo "Go checks timing (seconds, since start; checkout excluded)"
    { cat "$log"; printf '%s\t%s\n' "$other" "other (actions/cache/setup)"; } |
      sort -rn -k1,1 |
      awk -F'\t' -v t="$total" '{printf "%6ds  %3d%%  %s\n", $1, (t ? $1*100/t : 0), $2}'
    printf '%6ds  100%%  total\n' "$total"
    ;;
  *)
    echo "usage: $0 start | run LABEL CMD... | summary" >&2
    exit 2
    ;;
esac

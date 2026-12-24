#!/usr/bin/env bash
# Check that CI tests the Postgres majors docs/support.md lists (PK-105,
# ADR-0008 D8 "Versions"):
#   - the required Go checks job (ci.yml) runs exactly the oldest and the
#     newest supported major;
#   - postgres-versions.yml (weekly) and publish.yml (release gate) both cover
#     every major in between, and no file tests an unsupported major;
#   - the "Last checked" date in docs/support.md is at most 60 days old.
#
# Usage: check-postgres-support.sh   (POSTKEEP_SUPPORT_TODAY=YYYY-MM-DD for tests)
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

support=docs/support.md
max_age_days=60
fail=0
err() {
	echo "check-postgres-support: $*" >&2
	fail=1
}

# Supported majors: the first column of the Postgres table rows.
mapfile -t majors < <(sed -nE 's/^\| ([0-9]{2,}) \| [0-9]{4}-[0-9]{2}-[0-9]{2} \|.*/\1/p' "$support" | sort -n)
if [ "${#majors[@]}" -lt 2 ]; then
	echo "check-postgres-support: found fewer than two Postgres majors in $support" >&2
	exit 1
fi
oldest="${majors[0]}"
newest="${majors[${#majors[@]}-1]}"
middle=("${majors[@]:1:${#majors[@]}-2}")

checked="$(sed -nE 's/^Last checked: ([0-9]{4}-[0-9]{2}-[0-9]{2}) .*/\1/p' "$support")"
if [ -z "$checked" ]; then
	err "no 'Last checked: YYYY-MM-DD' line in $support"
else
	parse_epoch() {
		date -u -d "$1" +%s 2>/dev/null || date -u -j -f '%Y-%m-%d' "$1" +%s
	}
	today="${POSTKEEP_SUPPORT_TODAY:-$(date -u +%Y-%m-%d)}"
	age=$((($(parse_epoch "$today") - $(parse_epoch "$checked")) / 86400))
	if [ "$age" -gt "$max_age_days" ]; then
		err "$support was last checked $checked, $age days ago (limit $max_age_days): re-check https://www.postgresql.org/support/versioning/ and update the table and the date"
	fi
fi

# Majors of the postgres:NN images a workflow file uses.
images() {
	sed -nE 's/^[[:space:]]*(- )?image: postgres:([0-9]+)[.-].*/\2/p' "$1" | sort -nu
}
contains() {
	local want="$1" x
	shift
	for x in "$@"; do [ "$x" = "$want" ] && return 0; done
	return 1
}

mapfile -t required < <(images .gitea/workflows/ci.yml)
if [ "${required[*]}" != "$oldest $newest" ]; then
	err "ci.yml tests Postgres '${required[*]}', want the oldest and newest supported '$oldest $newest'"
fi

for wf in .gitea/workflows/postgres-versions.yml .gitea/workflows/publish.yml; do
	mapfile -t got < <(images "$wf")
	for m in "${middle[@]}"; do
		contains "$m" "${got[@]}" || err "$wf does not test Postgres $m"
	done
	for m in "${got[@]}"; do
		contains "$m" "${majors[@]}" || err "$wf tests Postgres $m, which $support does not list as supported"
	done
done

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "ok   Postgres $oldest and $newest on every PR; ${middle[*]} weekly and at release; $support checked $checked"

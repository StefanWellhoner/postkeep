#!/usr/bin/env bash
# PK-104: make the Go race detector usable on the arm64 CI runner.
#
# The Pi runner's arm64 kernel gives user space a 47-bit address space (16K
# pages). The linux/arm64 race runtime that Go ships (Go 1.27.5, and Go master
# as of 2026-12) only accepts 48-bit and aborts with
# "FATAL: ThreadSanitizer: unsupported VMA range / Found 47 - Supported 48".
# LLVM change https://github.com/llvm/llvm-project/pull/220040 makes the
# runtime accept 47-bit as well, but no Go release ships it yet.
#
# This script probes the stock runtime. Only on linux/arm64, and only when the
# stock runtime fails with that VMA error, it rebuilds the race runtime from
# the pinned LLVM revision with Go's own race_linux_arm64.patch plus #220040,
# and installs it over race_linux_arm64.syso in the GOROOT that "go env GOROOT"
# reports (with go.mod's toolchain line that is the downloaded toolchain in the
# module cache, not the Go that setup-go installed). Everywhere else it leaves
# the toolchain alone.
#
# It never skips -race: any other probe failure, or a patched runtime that
# still cannot start, exits non-zero so the job fails.
#
# Drop this script, scripts/race-runtime/ and the "Race runtime" CI steps once
# the pinned Go ships a race_linux_arm64.syso built with #220040. See
# CONTRIBUTING.md, "Race detector on the arm64 runner".
set -euo pipefail

LLVM_REV=51bfeff0e4b0757ff773da6882f4d538996c9b04
LLVM_SHA256=50392d766c93ad7193197ae13288b26c19ef9b5d5ec66b3b8263a693696585a3
LLVM_URL="https://github.com/llvm/llvm-project/archive/${LLVM_REV}.zip"

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
vma_patch="${here}/race-runtime/llvm-220040-arm64-vma47.patch"
probe_bin="${RUNNER_TEMP:-/tmp}/postkeep-race-probe"
build_log="${RUNNER_TEMP:-/tmp}/postkeep-race-build.log"
run_log="${RUNNER_TEMP:-/tmp}/postkeep-race-run.log"

# probe builds a race-instrumented test binary and starts it without running
# any test. Returns 0 when the race detector starts, 1 when it builds but
# cannot start, and 2 when the build itself fails.
probe() {
	rm -f "$probe_bin"
	if ! go test -race -c -o "$probe_bin" ./internal/migrate >"$build_log" 2>&1; then
		return 2
	fi
	if ! "$probe_bin" -test.run='^$' >"$run_log" 2>&1; then
		return 1
	fi
	return 0
}

show_logs() {
	echo "--- race probe build log ---" >&2
	tail -n 30 "$build_log" >&2 || true
	echo "--- race probe run log ---" >&2
	tail -n 30 "$run_log" >&2 || true
}

goos="$(go env GOOS)"
goarch="$(go env GOARCH)"

rc=0
probe || rc=$?
if [ "$rc" -eq 0 ]; then
	echo "race runtime: stock ${goos}/${goarch} race detector starts; toolchain unchanged"
	exit 0
fi
if [ "$rc" -eq 2 ]; then
	echo "race runtime: building the race probe failed" >&2
	show_logs
	exit 1
fi
if [ "${goos}/${goarch}" != "linux/arm64" ] || ! grep -q 'unsupported VMA range' "$run_log"; then
	echo "race runtime: stock ${goos}/${goarch} race detector does not start, and this is not the known arm64 47-bit VMA problem" >&2
	show_logs
	exit 1
fi

echo "race runtime: stock linux/arm64 race detector rejects this host:"
sed 's/^/  /' "$run_log" || true

goroot="$(go env GOROOT)"
go_patch="${goroot}/src/runtime/race/race_linux_arm64.patch"
syso="${goroot}/src/runtime/race/race_linux_arm64.syso"
for f in "$go_patch" "$syso" "$vma_patch"; do
	if [ ! -f "$f" ]; then
		echo "race runtime: missing $f" >&2
		exit 1
	fi
done

need_pkgs=()
command -v curl >/dev/null || need_pkgs+=(curl)
command -v unzip >/dev/null || need_pkgs+=(unzip)
command -v patch >/dev/null || need_pkgs+=(patch)
command -v g++ >/dev/null || need_pkgs+=(g++)
if [ "${#need_pkgs[@]}" -gt 0 ]; then
	echo "race runtime: installing ${need_pkgs[*]}"
	sudo_cmd=()
	if [ "$(id -u)" -ne 0 ]; then sudo_cmd=(sudo); fi
	"${sudo_cmd[@]}" apt-get update -qq
	"${sudo_cmd[@]}" env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends "${need_pkgs[@]}"
fi

work="$(mktemp -d "${RUNNER_TEMP:-/tmp}/postkeep-race-runtime.XXXXXX")"
trap 'rm -rf "$work"' EXIT

echo "race runtime: downloading LLVM ${LLVM_REV}"
curl -sSfL --retry 3 -o "${work}/llvm.zip" "$LLVM_URL"
got_sha="$(sha256sum "${work}/llvm.zip" | awk '{print $1}')"
if [ "$got_sha" != "$LLVM_SHA256" ]; then
	echo "race runtime: LLVM archive checksum mismatch" >&2
	echo "expected: ${LLVM_SHA256}" >&2
	echo "got:      ${got_sha}" >&2
	exit 1
fi
unzip -q "${work}/llvm.zip" "llvm-project-${LLVM_REV}/compiler-rt/*" -d "$work"

src="${work}/llvm-project-${LLVM_REV}"
# Go's own patch for this syso (recorded in src/runtime/race/README), then the
# 47-bit VMA fix.
(cd "$src" && patch -p1 --no-backup-if-mismatch <"$go_patch")
(cd "$src" && patch -p1 --no-backup-if-mismatch <"$vma_patch")

echo "race runtime: building race_linux_arm64.syso with $(g++ --version | head -n 1)"
# Same flags as golang.org/x/build/cmd/racebuild for linux/arm64 (CC=gcc,
# EXTRA_CFLAGS=-mno-outline-atomics). buildgo.sh also links and runs its C
# smoke test.
(cd "${src}/compiler-rt/lib/tsan/go" && CC=gcc EXTRA_CFLAGS=-mno-outline-atomics ./buildgo.sh >"${work}/buildgo.log" 2>&1) || {
	echo "race runtime: buildgo.sh failed" >&2
	tail -n 40 "${work}/buildgo.log" >&2 || true
	exit 1
}
built="${src}/compiler-rt/lib/tsan/go/race_linux_arm64.syso"
if ! grep -aq 'Supported 47 and 48' "$built"; then
	echo "race runtime: built syso does not accept 47-bit VMA" >&2
	exit 1
fi

echo "race runtime: stock   $(sha256sum "$syso" | awk '{print $1}')  $syso"
# Module-cache toolchains are read-only; the job user owns them.
chmod u+w "$(dirname "$syso")" "$syso"
cp "$built" "$syso"
echo "race runtime: patched $(sha256sum "$syso" | awk '{print $1}')  $syso"

# Rebuild the probe so it links the patched runtime, then require it to start.
rc=0
probe || rc=$?
if [ "$rc" -ne 0 ]; then
	echo "race runtime: race detector still does not start with the patched runtime" >&2
	show_logs
	exit 1
fi
echo "race runtime: patched linux/arm64 race detector starts; -race is enabled"

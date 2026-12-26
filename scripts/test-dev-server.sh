#!/usr/bin/env bash
# Verifies scripts/dev-server.sh against a throwaway fixture program, so the working tree is never modified and no
# database, browser or port is needed: it restarts the service when a source file changes, keeps the running service
# when a change does not build, and ignores changes that cannot alter the binary. It runs a small fixture program in
# place of the service.
# Run from anywhere: scripts/test-dev-server.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
watcher_pid=""
trap '[[ -z "$watcher_pid" ]] || kill "$watcher_pid" 2>/dev/null || true; rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# check NAME CMD...: passes when the command succeeds.
check() {
	local name="$1"; shift
	if "$@" >/dev/null 2>&1; then pass "$name"; else fail "$name"; fi
}

fixture="${work}/fixture"
mkdir -p "${fixture}/scripts" "${fixture}/cmd/tonesmith" "${fixture}/internal/generation"
cp "${repo}/scripts/dev-server.sh" "${fixture}/scripts/" 2>/dev/null || true
cat >"${fixture}/go.mod" <<'GOMOD'
module example.com/fixture

go 1.27
GOMOD
cat >"${fixture}/internal/generation/generation.go" <<'GO'
package generation

const Number = 1
GO
cat >"${fixture}/cmd/tonesmith/main.go" <<'GO'
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"example.com/fixture/internal/generation"
)

func main() {
	fmt.Printf("started generation %d with %v\n", generation.Number, os.Args[1:])
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	fmt.Printf("stopped generation %d\n", generation.Number)
}
GO

log="${work}/watcher.log"
count() { grep -c -- "$1" "$log" 2>/dev/null || true; }
# wait_for PATTERN [COUNT]: waits up to 30 seconds until the log holds COUNT lines containing PATTERN.
wait_for() {
	local want="${2:-1}" i
	for ((i = 0; i < 150; i++)); do
		if (( $(count "$1") >= want )); then return 0; fi
		sleep 0.2
	done
	return 1
}
# settle gives the watcher time to notice a change it should ignore.
settle() { sleep 1.5; }

mkdir "${work}/tmp"
: >"$log"
(cd "$fixture" && TMPDIR="${work}/tmp" DEV_WATCH_INTERVAL=0.2 exec scripts/dev-server.sh serve >"$log" 2>&1) &
watcher_pid=$!

if wait_for 'started generation 1 with \[serve\]'; then pass "the service is built and started with the given arguments"; else fail "the service is built and started with the given arguments"; cat "$log"; fi

sed -i 's/Number = 1/Number = 2/' "${fixture}/internal/generation/generation.go"
if wait_for 'started generation 2'; then pass "a changed Go file restarts the service"; else fail "a changed Go file restarts the service"; cat "$log"; fi
check "the previous service is stopped gracefully" grep -q 'stopped generation 1' "$log"

starts="$(count 'started generation')"
printf 'package generation\n' >"${fixture}/internal/generation/generation_test.go"
settle
if [[ "$(count 'started generation')" == "$starts" ]]; then pass "a changed test file does not restart the service"; else fail "a changed test file does not restart the service"; fi

printf 'not go code\n' >"${fixture}/cmd/tonesmith/broken.go"
if wait_for 'build failed'; then pass "a change that does not build is reported"; else fail "a change that does not build is reported"; cat "$log"; fi
if [[ "$(count 'stopped generation 2')" == 0 ]]; then pass "the running service is kept when a change does not build"; else fail "the running service is kept when a change does not build"; fi
rm "${fixture}/cmd/tonesmith/broken.go"
sed -i 's/Number = 2/Number = 3/' "${fixture}/internal/generation/generation.go"
if wait_for 'started generation 3'; then pass "the service restarts once the change builds again"; else fail "the service restarts once the change builds again"; cat "$log"; fi
check "the development binary stays out of bin/" test ! -e "${fixture}/bin"
check "the development binary is built in the temporary directory" bash -c 'compgen -G "$1/tmp.*/tonesmith" >/dev/null' _ "${work}/tmp"

mkdir -p "${fixture}/internal/store/migrations"
printf 'SELECT 1;\n' >"${fixture}/internal/store/migrations/0002_added.sql"
starts="$(count 'started generation')"
for _ in $(seq 150); do (( $(count 'started generation') > starts )) && break; sleep 0.2; done
if (( $(count 'started generation') > starts )); then pass "a changed embedded file restarts the service"; else fail "a changed embedded file restarts the service"; fi

kill -TERM "$watcher_pid"
for _ in $(seq 50); do kill -0 "$watcher_pid" 2>/dev/null || break; sleep 0.2; done
if kill -0 "$watcher_pid" 2>/dev/null; then fail "stopping the script ends it"; else pass "stopping the script ends it"; fi
watcher_pid=""
if wait_for 'stopped generation' 3; then pass "stopping the script stops the service"; else fail "stopping the script stops the service"; cat "$log"; fi
check "stopping the script removes the development binary" bash -c '[[ -z "$(ls -A "$1")" ]]' _ "${work}/tmp"

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all dev-server checks passed\n'

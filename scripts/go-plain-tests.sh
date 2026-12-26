#!/usr/bin/env bash
# Runs the Go tests that skip themselves when the race detector is on (testutil.SkipWithRaceDetector), without it.
# `task test` and `task cover` run it after the tests with the detector, so that every test runs once. With --list it
# prints the package and the name of each instead. The tests of the database need TONESMITH_TEST_DATABASE_URL.
# Usage: scripts/go-plain-tests.sh [--list] [ROOT]
set -euo pipefail

list=false
if [[ "${1:-}" == --list ]]; then list=true; shift; fi
cd "${1:-"$(dirname "${BASH_SOURCE[0]}")/.."}"

# The call is the first statement of the test function, so the line before it names the test.
calls="$(grep -rn --include='*_test.go' -B1 -E '^	testutil\.SkipWithRaceDetector\(' internal cmd || true)"
tests="$(sed -nE 's#^(.*)/[^/]+_test\.go-[0-9]+-func (Test[A-Za-z0-9_]*)\(.*#./\1 \2#p' <<<"$calls" | sort)"

# No test needs it at the moment, which is fine: then there is nothing to run and nothing to list.
called="$( (grep -rn --include='*_test.go' -E 'testutil\.SkipWithRaceDetector\(' internal cmd || true) | wc -l)"
if ((called == 0)); then exit 0; fi
if [[ -z "$tests" ]] || (($(wc -l <<<"$tests") != called)); then
	echo "go-plain-tests: SkipWithRaceDetector must be the first statement of a test function; $called call(s), found:" >&2
	echo "$tests" >&2
	exit 1
fi

if $list; then printf '%s\n' "$tests"; exit 0; fi

names="$(cut -d' ' -f2 <<<"$tests" | paste -sd'|')"
mapfile -t packages < <(cut -d' ' -f1 <<<"$tests" | sort -u)
go test -run "^($names)\$" "${packages[@]}"

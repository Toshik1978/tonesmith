#!/usr/bin/env bash
# Verifies that scripts/go-plain-tests.sh finds the tests that skip the race detector, and refuses a call that it cannot
# tell the test of. Runs no Go test.
# Run from anywhere: scripts/test-go-plain-tests.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/go-plain-tests.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

mkdir -p "$work/internal/a" "$work/internal/b/c" "$work/cmd"
printf 'func TestSmall(t *testing.T) {\n\tt.Parallel()\n}\n\nfunc TestLarge(t *testing.T) {\n\ttestutil.SkipWithRaceDetector(t)\n\tt.Parallel()\n}\n' >"$work/internal/a/a_test.go"
printf 'func TestDeep(t *testing.T) {\n\ttestutil.SkipWithRaceDetector(t)\n}\n' >"$work/internal/b/c/c_test.go"

if [[ "$("$script" --list "$work")" == $'./internal/a TestLarge\n./internal/b/c TestDeep' ]]; then pass "the tests that skip the detector are found, and no other"; else fail "the tests that skip the detector are found, and no other"; fi

printf 'func TestLate(t *testing.T) {\n\tt.Parallel()\n\ttestutil.SkipWithRaceDetector(t)\n}\n' >"$work/internal/a/late_test.go"
if "$script" --list "$work" >/dev/null 2>&1; then fail "a call that is not the first statement is refused"; else pass "a call that is not the first statement is refused"; fi

if "$script" --list >/dev/null; then pass "every call in this repository is found"; else fail "every call in this repository is found"; fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all go-plain-tests checks passed\n'

#!/usr/bin/env bash
# Verifies scripts/coverage.mjs against small reports: what counts as a statement and as a test, the four lines it
# prints, the floors, what it writes for GitHub Actions and the messages for a missing report and for one without its
# number. Runs no Go and no web test. Needs node.
# Run from anywhere: scripts/test-coverage.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/coverage.mjs"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# In CI these name the real files of the step, which the fixtures must not reach.
unset GITHUB_OUTPUT GITHUB_STEP_SUMMARY

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

if [[ ! -x "$script" ]]; then
	fail "scripts/coverage.mjs exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/coverage.mjs exists and is executable"

# 10 statements count, 8 of them are covered; the generated code and the test support code are not covered at all.
cat >"$work/go.out" <<'PROFILE'
mode: set
m/internal/a/a.go:1.1,2.2 8 1
m/internal/a/a.go:3.1,4.2 2 0
m/internal/store/dbq/x.go:1.1,2.2 90 0
m/internal/httpapi/gen/api.gen.go:1.1,2.2 90 0
m/internal/httpapi/httpapimock/httpapi.go:1.1,2.2 90 0
m/internal/secrets/secretsmock/secrets.go:1.1,2.2 90 0
m/internal/testutil/testdb.go:1.1,2.2 90 0
PROFILE
# Three tests passed: TestB only groups its subtests, TestC was skipped and the last event is that of the package.
cat >"$work/go-tests.json" <<'EVENTS'
{"Action":"pass","Package":"m/a","Test":"TestA"}
{"Action":"pass","Package":"m/a","Test":"TestB/one"}
{"Action":"pass","Package":"m/a","Test":"TestB/two"}
{"Action":"pass","Package":"m/a","Test":"TestB"}
{"Action":"skip","Package":"m/a","Test":"TestC"}
{"Action":"pass","Package":"m/a"}
EVENTS
printf '{"total":{"statements":{"total":1000,"covered":912,"pct":91.26}}}\n' >"$work/summary.json"
printf '{"numPassedTests":4,"success":true}\n' >"$work/tests.json"
printf 'go-tests=3\ngo-coverage=80.0\nweb-tests=4\nweb-coverage=91.2\n' >"$work/want"

# run GO_FLOOR WEB_FLOOR [GO_PROFILE [WEB_TESTS]] runs the script on the fixtures and sets $status, $work/stdout and
# $work/stderr.
run() {
	status=0
	node "$script" --go-profile "${3:-$work/go.out}" --go-tests "$work/go-tests.json" \
		--web-summary "$work/summary.json" --web-tests "${4:-$work/tests.json}" \
		--go-floor "$1" --web-floor "$2" >"$work/stdout" 2>"$work/stderr" || status=$?
}
# expect_status NAME STATUS: the last run ended with this exit status.
expect_status() {
	if ((status == $2)); then pass "$1"; else fail "$1 (exit status $status)"; cat "$work/stderr"; fi
}
# expect_numbers NAME: the last run printed exactly the four lines.
expect_numbers() {
	if cmp -s "$work/want" "$work/stdout"; then pass "$1"; else fail "$1"; cat "$work/stdout"; fi
}
# expect_line NAME LINE FILE: the file has exactly this line.
expect_line() {
	if grep -Fxq -- "$2" "$3"; then pass "$1"; else fail "$1"; cat "$3"; fi
}
# expect_error NAME TEXT: the last run wrote the text to stderr.
expect_error() {
	if grep -Fq -- "$2" "$work/stderr"; then pass "$1"; else fail "$1"; cat "$work/stderr"; fi
}

run 80 91
expect_status "coverage at the floors passes" 0
expect_numbers "the four numbers are printed, percentages rounded down, without generated and test support code"

run 81 91
expect_status "Go coverage below its floor fails" 1
expect_error "the message names the Go coverage and its floor" 'Go coverage 80.0% is below the floor of 81%'
expect_numbers "the numbers are printed when the Go coverage is too low"

run 80 92
expect_status "web coverage below its floor fails" 1
expect_error "the message names the web coverage and its floor" 'web coverage 91.2% is below the floor of 92%'

: >"$work/output"
: >"$work/summary.md"
GITHUB_OUTPUT="$work/output" GITHUB_STEP_SUMMARY="$work/summary.md" run 80 91
expect_status "a run in GitHub Actions passes" 0
if cmp -s "$work/want" "$work/output"; then pass "the step outputs are the four lines"; else fail "the step outputs are the four lines"; cat "$work/output"; fi
expect_line "the job summary has the Go row" '| Go | 3 | 80.0% | 80% |' "$work/summary.md"
expect_line "the job summary has the web row" '| Web | 4 | 91.2% | 91% |' "$work/summary.md"

# A report that lacks the number of tests must not become a badge that says "undefined".
for report in '{"success":true}' '{"numPassedTests":"4"}'; do
	printf '%s\n' "$report" >"$work/no-number.json"
	run 80 91 "$work/go.out" "$work/no-number.json"
	expect_status "a web report without the number of passed tests fails: $report" 1
	expect_error "the message names the report and what it lacks: $report" "$work/no-number.json: numPassedTests is not a whole number"
	if [[ -s "$work/stdout" ]]; then fail "nothing is printed for it: $report"; else pass "nothing is printed for it: $report"; fi
done

run 80 91 "$work/does-not-exist.out"
expect_status "a missing report fails" 1
expect_error "the message names the missing report" "$work/does-not-exist.out"

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all coverage checks passed\n'

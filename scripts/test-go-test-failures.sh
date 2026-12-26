#!/usr/bin/env bash
# Verifies scripts/go-test-failures.sh on a small `go test -json` report: it prints the output of the tests and the
# packages that failed, and nothing of those that passed. Runs no Go test. Needs jq.
# Run from anywhere: scripts/test-go-test-failures.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/go-test-failures.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

if [[ ! -x "$script" ]]; then
	fail "scripts/go-test-failures.sh exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/go-test-failures.sh exists and is executable"

# Package m/a: TestGood passes, TestBad fails, and so does its subtest; package m/b passes; package m/c does not build;
# package m/d ran out of time while TestSlow ran, which go test then reports neither as passed nor as failed.
cat >"$work/report.json" <<'JSON'
{"Action":"start","Package":"m/a"}
{"Action":"run","Package":"m/a","Test":"TestGood"}
{"Action":"output","Package":"m/a","Test":"TestGood","Output":"=== RUN   TestGood\n"}
{"Action":"output","Package":"m/a","Test":"TestGood","Output":"good noise\n"}
{"Action":"pass","Package":"m/a","Test":"TestGood"}
{"Action":"run","Package":"m/a","Test":"TestBad"}
{"Action":"output","Package":"m/a","Test":"TestBad","Output":"=== RUN   TestBad\n"}
{"Action":"run","Package":"m/a","Test":"TestBad/sub"}
{"Action":"output","Package":"m/a","Test":"TestBad/sub","Output":"    bad_test.go:9: want 1, got 2\n"}
{"Action":"fail","Package":"m/a","Test":"TestBad/sub"}
{"Action":"output","Package":"m/a","Test":"TestBad","Output":"--- FAIL: TestBad (0.00s)\n"}
{"Action":"fail","Package":"m/a","Test":"TestBad"}
{"Action":"output","Package":"m/a","Output":"FAIL\tm/a\t0.01s\n"}
{"Action":"fail","Package":"m/a"}
{"Action":"start","Package":"m/b"}
{"Action":"output","Package":"m/b","Output":"ok  \tm/b\t0.01s\n"}
{"Action":"pass","Package":"m/b"}
{"Action":"start","Package":"m/c"}
{"Action":"output","Package":"m/c","Output":"c.go:3:1: syntax error\n"}
{"Action":"fail","Package":"m/c"}
{"Action":"start","Package":"m/d"}
{"Action":"run","Package":"m/d","Test":"TestSlow"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"=== RUN   TestSlow\n"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"slow noise\n"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"panic: test timed out after 10m0s\n"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"\trunning tests:\n"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"\t\tTestSlow (9m59s)\n"}
{"Action":"output","Package":"m/d","Test":"TestSlow","Output":"goroutine 1 [running]:\n"}
{"Action":"output","Package":"m/d","Output":"FAIL\tm/d\t600.01s\n"}
{"Action":"fail","Package":"m/d"}
JSON

out="$("$script" "$work/report.json")"
if grep -Fq 'bad_test.go:9: want 1, got 2' <<<"$out"; then pass "the output of a failed subtest is printed"; else fail "the output of a failed subtest is printed"; fi
if grep -Fq -- '--- FAIL: TestBad' <<<"$out"; then pass "the output of a failed test is printed"; else fail "the output of a failed test is printed"; fi
if grep -Fq 'FAIL	m/a' <<<"$out"; then pass "the summary of a failed package is printed"; else fail "the summary of a failed package is printed"; fi
if grep -Fq 'c.go:3:1: syntax error' <<<"$out"; then pass "the build error of a package is printed"; else fail "the build error of a package is printed"; fi
if ! grep -Fq 'good noise' <<<"$out"; then pass "the output of a passing test is not printed"; else fail "the output of a passing test is not printed"; fi
if ! grep -Fq 'm/b' <<<"$out"; then pass "the output of a passing package is not printed"; else fail "the output of a passing package is not printed"; fi
if grep -Fq 'panic: test timed out after 10m0s' <<<"$out" && grep -Fq '		TestSlow (9m59s)' <<<"$out"; then pass "a package that ran out of time says so, with the tests that ran"; else fail "a package that ran out of time says so, with the tests that ran"; fi
if ! grep -Eq 'slow noise|goroutine 1' <<<"$out"; then pass "the rest of the output of a test that was cut off is not printed"; else fail "the rest of the output of a test that was cut off is not printed"; fi

status=0
"$script" "$work/missing.json" >/dev/null 2>&1 || status=$?
if ((status != 0)); then pass "a missing report fails"; else fail "a missing report fails"; fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all go-test-failures checks passed\n'

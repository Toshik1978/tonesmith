#!/usr/bin/env bash
# Prints the output of the tests and packages that failed in a `go test -json` report, in the order go test wrote it,
# and nothing of what passed. `task cover` runs the Go tests once, with -json for the coverage and the test count, so a
# failure there would otherwise be one line among thousands of events. go test reports the tests that ran when a package
# ran out of time (-timeout) neither as passed nor as failed: of those it prints what says so, and which tests ran.
# Needs jq.
# Usage: scripts/go-test-failures.sh REPORT
set -euo pipefail

if (($# != 1)); then
	echo "usage: $0 REPORT" >&2
	exit 2
fi

jq --raw-output --join-output --slurp '
	def id: "\(.Package) \(.Test // "")";
	(map(select(.Action == "fail") | {(id): true}) | add // {}) as $failed
	| (map(select(.Action == "pass" or .Action == "skip") | {(id): true}) | add // {}) as $fine
	| .[]
	| select(.Action == "output" and ($failed[id] or
		(($fine[id] | not) and (.Output | test("^panic: |^\trunning tests:|^\t\tTest")))))
	| .Output
' "$1"

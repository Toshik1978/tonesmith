#!/usr/bin/env bash
# Test cases for scripts/check-sql-ascii.sh. Fixtures are written into a scratch directory at run
# time so that this repository never contains a non-ASCII .sql file. Run: scripts/check-sql-ascii_test.sh
set -euo pipefail

guard="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-sql-ascii.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$work"

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# run_guard FILE... stores the combined output in $out and the exit status in $status.
run_guard() {
	status=0
	out="$("$guard" "$@" 2>&1)" || status=$?
}

expect_pass() {
	local name="$1"; shift
	run_guard "$@"
	if ((status == 0)) && [[ -z "$out" ]]; then pass "$name"; else fail "$name (status $status)"; printf '%s\n' "$out"; fi
}

# expect_reported NAME EXPECTED_LINE_FRAGMENT FILE... expects a failure whose output contains the fragment.
expect_reported() {
	local name="$1" fragment="$2"; shift 2
	run_guard "$@"
	if ((status != 0)) && grep -qF -- "$fragment" <<<"$out"; then pass "$name"; else fail "$name (status $status, wanted '$fragment')"; printf '%s\n' "$out"; fi
}

printf 'CREATE TABLE accounts (id bigint PRIMARY KEY);\n-- plain ASCII with "quotes" and tabs\t.\n' >clean.sql
printf 'SELECT 1;\r\nSELECT 2;\r\n' >crlf.sql
: >empty.sql
printf 'SELECT 1;\n-- caf\xc3\xa9 is not ASCII\nSELECT 2;\n' >accent.sql
printf 'SELECT 1;\nSELECT 2;\nSELECT 3; -- a dash \xe2\x80\x94 here\n' >emdash.sql
printf 'SELECT \xe2\x80\x98quoted\xe2\x80\x99;\n' >smartquotes.sql
printf '\xef\xbb\xbfSELECT 1;\n' >bom.sql
printf 'SELECT 1;\xc2\xa0\n' >nbsp.sql
printf 'SELECT \xff;\n' >invalid-utf8.sql

expect_pass "no files given passes"
expect_pass "clean ASCII file passes" clean.sql
expect_pass "CRLF ASCII file passes" crlf.sql
expect_pass "empty file passes" empty.sql
expect_pass "several clean files pass" clean.sql crlf.sql empty.sql

expect_reported "accented letter is reported with file and line" "accent.sql:2:" accent.sql
expect_reported "em dash is reported on its own line" "emdash.sql:3:" emdash.sql
expect_reported "smart quotes are reported" "smartquotes.sql:1:" smartquotes.sql
expect_reported "byte order mark is reported" "bom.sql:1:" bom.sql
expect_reported "non-breaking space is reported" "nbsp.sql:1:" nbsp.sql
expect_reported "invalid UTF-8 byte is reported" "invalid-utf8.sql:1:" invalid-utf8.sql

# Every offending file is reported in one run, and clean files in the same run are not.
run_guard clean.sql accent.sql emdash.sql
if ((status != 0)) && grep -qF "accent.sql:2:" <<<"$out" && grep -qF "emdash.sql:3:" <<<"$out" && ! grep -qF "clean.sql" <<<"$out"; then
	pass "all offending files are reported, clean ones are not"
else
	fail "all offending files are reported, clean ones are not"; printf '%s\n' "$out"
fi

# The check does not depend on the caller's locale.
status=0
out="$(LC_ALL=en_US.UTF-8 "$guard" accent.sql 2>&1)" || status=$?
if ((status != 0)) && grep -qF "accent.sql:2:" <<<"$out"; then pass "reports under a UTF-8 locale"; else fail "reports under a UTF-8 locale"; printf '%s\n' "$out"; fi

# A grep that errors (for example one without -P support) must fail closed, never report a clean file.
mkdir stub
printf '#!/bin/sh\necho "grep: stub error" >&2\nexit 2\n' >stub/grep
chmod +x stub/grep
status=0
out="$(PATH="$work/stub:$PATH" "$guard" accent.sql clean.sql 2>&1)" || status=$?
if ((status != 0)) && grep -qF "accent.sql" <<<"$out"; then pass "grep failure fails closed"; else fail "grep failure fails closed (status $status)"; printf '%s\n' "$out"; fi

# A NUL byte does not stop the line number from being reported.
printf 'SELECT 1;\0\nSELECT \xc3\xa9;\n' >nul.sql
expect_reported "file with a NUL byte reports the line" "nul.sql:2:" nul.sql

# A file that cannot be read is an error, not a silent pass.
run_guard missing.sql
if ((status != 0)) && grep -qF "missing.sql" <<<"$out"; then pass "missing file fails"; else fail "missing file fails"; printf '%s\n' "$out"; fi

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all check-sql-ascii checks passed\n'

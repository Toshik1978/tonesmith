#!/usr/bin/env bash
# Verifies scripts/release-notes.sh against throwaway changelogs: that it prints exactly the text of one version's
# section, and fails with a message (and prints nothing) when the version has no section, the section is empty, the
# changelog is missing or the arguments are wrong. Needs no git, network or container runtime.
# Run from anywhere: scripts/test-release-notes.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/release-notes.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

if [[ ! -x "$script" ]]; then
	fail "scripts/release-notes.sh exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/release-notes.sh exists and is executable"

# The shape git-cliff produces (see .cliff.toml): a header, then sections newest first.
cat >"$work/CHANGELOG.md" <<'CHANGELOG'
# Changelog

All notable changes are documented here.

## [1.10.0] - 2026-03-01

Accounts have a page of their own.

### Features

- Add the account page

## [1.2.0] - 2026-02-01

Forgotten passwords can be reset.

### Features

- **auth:** Add password reset
- Add login

### Bug Fixes

- Close the session on logout

## [1.2.0-rc.1] - 2026-01-20

A candidate.

### Features

- Add login (candidate)

## [0.1.0] - 2026-01-01

The first release.

### Features

- First feature
CHANGELOG

# expect_notes NAME VERSION FILE: the script succeeds and prints exactly the contents of FILE.
expect_notes() {
	local name="$1" version="$2" want="$3" got
	if got="$("$script" "$version" "$work/CHANGELOG.md" 2>"$work/stderr")"; then
		if [[ "$got" == "$(cat "$want")" ]]; then pass "$name"; else fail "$name"; printf '%s\n' "$got"; fi
	else
		fail "$name (exit status $?)"; cat "$work/stderr"
	fi
}
# expect_failure NAME ARGS...: the script fails, prints nothing on stdout and says something on stderr.
expect_failure() {
	local name="$1"; shift
	if "$script" "$@" >"$work/stdout" 2>"$work/stderr"; then
		fail "$name (it succeeded)"
	elif [[ -s "$work/stdout" ]]; then
		fail "$name (it printed to stdout)"
	elif [[ ! -s "$work/stderr" ]]; then
		fail "$name (no message on stderr)"
	else
		pass "$name"
	fi
}

printf 'Forgotten passwords can be reset.\n\n### Features\n\n- **auth:** Add password reset\n- Add login\n\n### Bug Fixes\n\n- Close the session on logout\n' >"$work/want-1.2.0"
expect_notes "a section in the middle is printed without its heading and next section" 1.2.0 "$work/want-1.2.0"
expect_notes "a leading v on the version is accepted (the tag name)" v1.2.0 "$work/want-1.2.0"

printf 'Accounts have a page of their own.\n\n### Features\n\n- Add the account page\n' >"$work/want-1.10.0"
expect_notes "the first section is printed" 1.10.0 "$work/want-1.10.0"

printf 'The first release.\n\n### Features\n\n- First feature\n' >"$work/want-0.1.0"
expect_notes "the last section is printed up to the end of the file" 0.1.0 "$work/want-0.1.0"

printf 'A candidate.\n\n### Features\n\n- Add login (candidate)\n' >"$work/want-rc"
expect_notes "a prerelease section is found by its full version" 1.2.0-rc.1 "$work/want-rc"

out="$("$script" 1.2.0 "$work/CHANGELOG.md")"
if grep -q '^## ' <<<"$out"; then fail "the output has no release heading"; else pass "the output has no release heading"; fi
if [[ -z "$(head -n1 <<<"$out")" || -z "$(tail -n1 <<<"$out")" ]]; then fail "the output has no blank line at either end"; else pass "the output has no blank line at either end"; fi

# A version is matched exactly: a prefix, a different patch level and a dot standing for any character all miss.
expect_failure "a version that has no section fails" 2.0.0 "$work/CHANGELOG.md"
expect_failure "a prefix of a version does not match" 1.2 "$work/CHANGELOG.md"
expect_failure "a version that is a prefix of another does not match" 1.1 "$work/CHANGELOG.md"
expect_failure "a dot is not a wildcard" 1x2.0 "$work/CHANGELOG.md"
expect_failure "a regular expression is not a version" '1.*' "$work/CHANGELOG.md"
"$script" 2.0.0 "$work/CHANGELOG.md" >/dev/null 2>"$work/stderr" || true
if grep -Fq '2.0.0' "$work/stderr"; then pass "the message names the missing version"; else fail "the message names the missing version"; fi

# A heading without a body is a release without notes.
printf '# Changelog\n\n## [3.0.0] - 2026-04-01\n\n## [2.0.0] - 2026-03-01\n\n### Features\n\n- Something\n' >"$work/empty.md"
expect_failure "an empty section fails" 3.0.0 "$work/empty.md"

# The list of the commits is no summary: a person writes what the release brings above it.
printf '# Changelog\n\n## [3.0.0] - 2026-04-01\n\n### Features\n\n- Something\n' >"$work/no-summary.md"
expect_failure "a section without a summary fails" 3.0.0 "$work/no-summary.md"
"$script" 3.0.0 "$work/no-summary.md" >/dev/null 2>"$work/stderr" || true
if grep -Fq 'summary' "$work/stderr"; then pass "the message says that the summary is missing"; else fail "the message says that the summary is missing"; fi

expect_failure "a missing changelog fails" 1.2.0 "$work/does-not-exist.md"
expect_failure "no arguments fail"
expect_failure "too many arguments fail" 1.2.0 "$work/CHANGELOG.md" extra
expect_failure "an empty version fails" "" "$work/CHANGELOG.md"

# The default file is CHANGELOG.md of the repository, wherever the script is run from.
cd "$work"
if (cd / && "$script" 9.9.9 >/dev/null 2>&1); then fail "the default changelog is the repository's"; else pass "the default changelog is the repository's"; fi
real="$(grep -m1 '^## \[' "$repo/CHANGELOG.md" | sed 's/^## \[\([^]]*\)\].*/\1/' || true)"
if [[ -z "$real" ]]; then
	pass "the repository's changelog has no release yet (nothing to read by default)"
elif (cd / && "$script" "$real" >/dev/null 2>&1); then
	pass "the repository's newest release ${real} is found by default"
else
	fail "the repository's newest release ${real} is found by default"
fi

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all release-notes checks passed\n'

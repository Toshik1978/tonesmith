#!/usr/bin/env bash
# Verifies which tests scripts/changed-tests.sh chooses for a push, on made-up commits in a scratch repository. Runs none
# of the tests that it chooses.
# Run from anywhere: scripts/test-changed-tests.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/changed-tests.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# The hook of a push sets these for the real push, and git its own; the scratch repository has neither.
unset PRE_COMMIT_FROM_REF PRE_COMMIT_TO_REF GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.com

cd "$work"
git init --quiet --initial-branch=main
mkdir -p internal/a/testdata internal/b web/src web/e2e docs
touch internal/a/a.go internal/a/testdata/in.json internal/b/b.go web/src/main.ts web/e2e/a.spec.ts docs/A.md go.mod
git add . && git commit --quiet -m base

# chosen commits a change of the named files and prints what the script chooses since the commit before.
chosen() {
	local file
	for file in "$@"; do printf 'x\n' >>"$file"; done
	git add -A && git commit --quiet -m change
	"$script" --list HEAD~1 | paste -sd' '
}
expect() {
	if [[ "$2" == "$3" ]]; then pass "$1"; else fail "$1: got '$2', want '$3'"; fi
}

expect "a Go file chooses its package" "$(chosen internal/a/a.go)" "go ./internal/a"
expect "a file without a package chooses the one above it" "$(chosen internal/a/testdata/in.json internal/a/a.go)" "go ./internal/a"
expect "go.mod chooses every package" "$(chosen go.mod internal/b/b.go)" "go ./... scripts"
expect "the web app chooses its tests" "$(chosen web/src/main.ts)" "web"
expect "a document chooses the script tests" "$(chosen docs/A.md)" "scripts"
expect "each kind is chosen together" "$(chosen docs/A.md web/src/main.ts internal/b/b.go internal/a/a.go)" "go ./internal/a go ./internal/b web scripts"

git rm --quiet -r internal/b && git commit --quiet -m "remove a package"
expect "a package that is gone chooses nothing" "$("$script" --list HEAD~1)" ""
expect "the range of the push is used" "$(PRE_COMMIT_FROM_REF=HEAD~2 "$script" --list | paste -sd' ')" "go ./internal/a web scripts"
if "$script" --list no-such-commit >/dev/null 2>&1; then fail "a base that is no commit is refused"; else pass "a base that is no commit is refused"; fi
expect "without origin/main, as on the first push, everything is chosen" "$("$script" --list 2>/dev/null | paste -sd' ')" "go ./... web scripts"
git update-ref refs/remotes/origin/main HEAD~1
expect "with origin/main, only what changed since is chosen" "$("$script" --list | paste -sd' ')" ""

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all changed-tests checks passed\n'

#!/usr/bin/env bash
# Verifies scripts/ci-scope.sh, which tells CI whether only documents changed since the last commit that passed, on
# made-up commits in a scratch repository and with a made-up `gh` on the PATH. Then it checks the wiring: which jobs of
# ci.yml wait for the answer, and that no test reads a document that the script takes for one.
# Needs no network. Run from anywhere: scripts/test-ci-scope.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/ci-scope.sh"
workflow="$repo/.github/workflows/ci.yml"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }
expect() {
	if [[ "$2" == "$3" ]]; then pass "$1"; else fail "$1: got '$2', want '$3'"; fi
}

unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.com

# The made-up gh records its arguments and prints the commits of FAKE_GH_PASSED, or fails when FAKE_GH_FAIL is set.
mkdir "$work/bin" "$work/repo"
cat >"$work/bin/gh" <<'GH'
#!/usr/bin/env bash
printf '%s\n' "$*" >"$FAKE_GH_ARGS"
if [[ -n "${FAKE_GH_FAIL:-}" ]]; then echo "gh: HTTP 403" >&2; exit 1; fi
printf '%s\n' "${FAKE_GH_PASSED:-}"
GH
chmod +x "$work/bin/gh"
export FAKE_GH_ARGS="$work/args" PATH="$work/bin:$PATH"

cd "$work/repo"
git init --quiet --initial-branch=main
mkdir -p internal/a docs specs/a/contracts .beads
touch internal/a/a.go internal/a/prompt.md docs/A.md specs/a/spec.md specs/a/contracts/api.md .beads/issues.jsonl \
	CHANGELOG.md Taskfile.yml
git add . && git commit --quiet -m base
passed="$(git rev-parse HEAD)"
export FAKE_GH_PASSED="$passed"

# commit changes the named files and commits them; scope prints what the script says of HEAD.
commit() {
	local file
	for file in "$@"; do printf 'x\n' >>"$file"; done
	git add -A && git commit --quiet -m change
}
scope() { "$script" HEAD 2>"$work/err" || echo "status $?"; }
# scope_of says it of a change of the named files since the commit that passed.
scope_of() {
	git reset --quiet --hard "$passed"
	commit "$@"
	scope
}

expect "the changelog alone needs no tests" "$(scope_of CHANGELOG.md)" "code=false"
expect "documents, specs and beads need no tests" "$(scope_of docs/A.md specs/a/spec.md .beads/issues.jsonl)" "code=false"
expect "code needs the tests" "$(scope_of internal/a/a.go)" "code=true"
expect "code among documents needs the tests" "$(scope_of docs/A.md internal/a/a.go CHANGELOG.md)" "code=true"
expect "a Markdown file of the program is code" "$(scope_of internal/a/prompt.md)" "code=true"
expect "a contract of a spec, which tests read, is code" "$(scope_of specs/a/contracts/api.md)" "code=true"
expect "the document that a test compares with the export is code" "$(scope_of docs/DATA-EXPORT.md)" "code=true"
expect "the guide whose example a test reads is code" "$(scope_of docs/LIBRARY.md)" "code=true"
expect "the logo, which the icons are made from, is code" "$(scope_of docs/logo.svg)" "code=true"
expect "another file at the top is code" "$(scope_of Taskfile.yml)" "code=true"

git reset --quiet --hard "$passed"
git mv internal/a/a.go docs/a.go && git commit --quiet -m move
expect "code that moves among the documents is a change of code" "$(scope)" "code=true"

git reset --quiet --hard "$passed"
commit internal/a/a.go
commit CHANGELOG.md
expect "a document after code that has not passed needs the tests" "$(scope)" "code=true"
FAKE_GH_PASSED="$passed"$'\n'"$(git rev-parse HEAD~1)"
expect "a document after code that has passed needs none" "$(scope)" "code=false"
FAKE_GH_PASSED="$(git rev-parse HEAD)"
expect "a commit that passed is not measured against itself" "$(scope)" "code=true"

FAKE_GH_PASSED=""
expect "nothing passed: the tests run" "$(scope)" "code=true"
FAKE_GH_PASSED="0123456789abcdef0123456789abcdef01234567"
expect "only a commit of another history passed: the tests run" "$(scope)" "code=true"
FAKE_GH_PASSED="$passed"
expect "GitHub cannot be asked: the tests run" "$(FAKE_GH_FAIL=1 scope)" "code=true"

args="$(cat "$work/args")"
if [[ "$args" == *"--workflow ci.yml"* && "$args" == *"--branch main"* && "$args" == *"--event push"* && "$args" == *"--status success"* ]]; then
	pass "asks for the successful runs of the pushes to main"
else
	fail "asks for the successful runs of the pushes to main (gh $args)"
fi

# job_block JOB: the lines of one job of ci.yml.
job_block() {
	awk -v job="  $1:" '
		$0 == job { injob = 1; print; next }
		injob && /^  [a-z]/ { injob = 0 }
		injob { print }
	' "$workflow"
}
changes="$(job_block changes)"
if grep -Fq 'scripts/ci-scope.sh "$GITHUB_SHA" >>"$GITHUB_OUTPUT"' <<<"$changes" && grep -Eq '^ +fetch-depth: 0$' <<<"$changes"; then
	pass "the changes job asks the script on a full clone"
else
	fail "the changes job asks the script on a full clone"
fi
for job in go web e2e; do
	block="$(job_block "$job")"
	if grep -Eq '^    needs: changes$' <<<"$block" && grep -Fxq "    if: needs.changes.outputs.code == 'true'" <<<"$block"; then
		pass "the $job job runs when code changed"
	else
		fail "the $job job runs when code changed"
	fi
done
for job in lint secrets commits; do
	block="$(job_block "$job")"
	if [[ -n "$block" ]] && ! grep -Eq '^    (needs|if):' <<<"$block"; then pass "the $job job always runs"; else fail "the $job job always runs"; fi
done

# A test of the Go or web code that reads a document would not run when that document changes.
read_by_tests="$(git -C "$repo" grep -nE '\.\./(docs|specs|\.beads)/' -- internal cmd web | grep -vE 'specs/[^/]+/contracts/|docs/assets/|docs/(DATA-EXPORT|LIBRARY)\.md' || true)"
if [[ -z "$read_by_tests" ]]; then pass "no test reads a document"; else fail "a test reads a document that ci-scope.sh skips it for: $read_by_tests"; fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all scope checks passed\n'

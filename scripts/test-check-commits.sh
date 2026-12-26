#!/usr/bin/env bash
# Verifies scripts/check-commits.sh, CI's check of the Conventional Commits, on a scratch repository with a made-up
# checker in place of the commit-msg hook (COMMIT_MSG_CHECK): every commit of the range is checked and merges are not,
# a failing message names its commit, and a base that names no commit (the all-zero "before" of a branch's first push)
# falls back to the commits that COMMITS_FALLBACK_BASE does not have. Needs git, no network.
# Run from anywhere: scripts/test-check-commits.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/check-commits.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

if [[ ! -x "$script" ]]; then
	fail "scripts/check-commits.sh exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/check-commits.sh exists and is executable"

# The made-up checker takes the message file last, like the hook, accepts a subject that starts with "feat:" or "fix:"
# and records every subject it saw.
cat >"$work/checker" <<'CHECK'
#!/usr/bin/env bash
subject="$(head -n 1 "${!#}")"
printf '%s\n' "$subject" >>"$CHECKED"
[[ "$subject" =~ ^(feat|fix): ]] || { echo "bad subject: $subject" >&2; exit 1; }
CHECK
chmod +x "$work/checker"
export COMMIT_MSG_CHECK="$work/checker" CHECKED="$work/checked"

git init --quiet --initial-branch main "$work/repo"
cd "$work/repo"
git config user.name "Test Author"
git config user.email "author@example.com"
git config commit.gpgsign false
commit() { git commit --quiet --allow-empty -m "$1"; git rev-parse HEAD; }

root="$(commit "feat: the first commit")"
commit "fix: a fix on main" >/dev/null
git switch --quiet -c topic
good="$(commit "feat: a feature")"
commit "fix: a fix of the feature" >/dev/null
git switch --quiet main
commit "feat: more on main" >/dev/null
git merge --quiet --no-edit --no-ff topic
merged="$(git rev-parse HEAD)"

# run [ARG...]: runs the script, leaves the output in $work/out, the subjects checked in $work/checked and the status
# in $status.
run() {
	status=0
	: >"$work/checked"
	"$script" "$@" >"$work/out" 2>&1 || status=$?
}

run "$root" "$merged"
if ((status == 0)); then pass "a range of good messages passes"; else fail "a range of good messages passes (status $status)"; fi
if [[ "$(wc -l <"$work/checked")" -eq 4 ]]; then pass "every commit of the range is checked"; else fail "every commit of the range is checked (saw $(wc -l <"$work/checked"))"; fi
if ! grep -q '^Merge' "$work/checked"; then pass "a merge commit is not checked"; else fail "a merge commit is not checked"; fi
if grep -Fq 'checked 4 commit message(s)' "$work/out"; then pass "the number of messages checked is printed"; else fail "the number of messages checked is printed"; fi

git switch --quiet topic
commit "feat: after the merge" >/dev/null
bad="$(commit "Update things")"
run "$good" "$bad"
if ((status != 0)); then pass "a message that is not a Conventional Commit fails"; else fail "a message that is not a Conventional Commit fails"; fi
if grep -Fq "${bad:0:7}" "$work/out"; then pass "the failure names the commit"; else fail "the failure names the commit"; fi
if [[ "$(wc -l <"$work/checked")" -eq 3 ]]; then pass "the commits around a bad one are checked too"; else fail "the commits around a bad one are checked too (saw $(wc -l <"$work/checked"))"; fi

zero="0000000000000000000000000000000000000000"
COMMITS_FALLBACK_BASE=main run "$zero" "$bad"
if ((status != 0)) && [[ "$(wc -l <"$work/checked")" -eq 2 ]]; then pass "a base that names no commit checks what the fallback base does not have"; else fail "a base that names no commit checks what the fallback base does not have (status $status, saw $(wc -l <"$work/checked"))"; fi

COMMITS_FALLBACK_BASE=no-such-branch run "$zero" "$bad"
if [[ "$(cat "$work/checked")" == "Update things" ]]; then pass "without a fallback base only the head commit is checked"; else fail "without a fallback base only the head commit is checked (saw $(tr '\n' '|' <"$work/checked"))"; fi

run "$bad" "$bad"
if ((status == 0)) && [[ ! -s "$work/checked" ]]; then pass "an empty range passes"; else fail "an empty range passes (status $status)"; fi

run
if ((status != 0)); then pass "no arguments fail"; else fail "no arguments fail"; fi

# The default checker is the commit-msg hook of .pre-commit-config.yaml, so the rule has one definition.
if grep -Fq 'pre-commit run conventional-pre-commit --hook-stage commit-msg --commit-msg-filename' "$script"; then pass "the default checker is the conventional-pre-commit hook"; else fail "the default checker is the conventional-pre-commit hook"; fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all check-commits checks passed\n'

#!/usr/bin/env bash
# Verifies scripts/sonar-before-push.sh, the hook that analyses the code on SonarQube before a push to main, with a
# made-up `task` on the PATH, and that the push runs it. Needs no network. Run from anywhere:
# scripts/test-sonar-before-push.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/sonar-before-push.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

expect() {
	if [[ "$2" == "$3" ]]; then printf 'ok   %s\n' "$1"; else
		printf "FAIL %s: got '%s', want '%s'\n" "$1" "$2" "$3"
		failures=$((failures + 1))
	fi
}

# The made-up task prints its arguments and fails when FAKE_TASK_FAIL is set.
cat >"$work/task" <<'TASK'
#!/usr/bin/env bash
echo "ran $*"
[[ -z "${FAKE_TASK_FAIL:-}" ]]
TASK
chmod +x "$work/task"
export PATH="$work:$PATH"

# run prints what the hook prints and its exit code, for a push to the branch.
run() {
	local code=0
	PRE_COMMIT_REMOTE_BRANCH="$1" "$script" 2>&1 || code=$?
	echo "exit $code"
}

expect "a push to main is analysed" "$(run refs/heads/main)" $'ran sonar\nexit 0'
expect "a red quality gate stops the push" "$(FAKE_TASK_FAIL=1 run refs/heads/main)" $'ran sonar\nexit 1'
expect "a push to another branch is not analysed" "$(run refs/heads/feat/x)" "exit 0"
expect "a tag is not analysed" "$(run refs/tags/v1.0.0)" "exit 0"
expect "the push runs the hook" \
	"$(grep -A5 'entry: scripts/sonar-before-push.sh' "$repo/.pre-commit-config.yaml" | grep -c 'stages: \[pre-push\]')" 1

if ((failures > 0)); then echo "$failures check(s) failed" >&2; exit 1; fi

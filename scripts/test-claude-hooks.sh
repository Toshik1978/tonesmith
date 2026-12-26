#!/usr/bin/env bash
# Verifies the three Claude Code hooks of the project (.claude/hooks/): each case feeds one PreToolUse payload
# through a hook and compares the verdict. "allow" means the hook printed nothing, "notify" means it added context
# for Claude without blocking, "deny" means it refused the call.
#   git-stash.sh         denies `git stash` in every spelling except `list` and `show`
#   beads-flush.sh       reminds to run `br sync --flush-only` before `git add` touches .beads/
#   migrations-append.sh denies an Edit, MultiEdit or Write of a migration that is committed once a release is
#                        tagged (a v* tag); before the first release migrations are corrected in place
# Every hook exits 0 with a verdict, and without jq it exits 1 with a line that its guard is off. Last, the structure
# of .claude/settings.json: valid JSON, and each hook of .claude/hooks an executable script that it registers.
# Needs jq, like the hooks. Run from anywhere: scripts/test-claude-hooks.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
hooks="$repo/.claude/hooks"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT

command -v jq >/dev/null || { echo "jq is required"; exit 1; }

failures=0

# A scratch repository with one committed migration and one that is not committed yet. The files that are no migration
# (a query, a README beside the migrations) are committed too: an allow for them must come from the scope of the hook,
# not from their absence at HEAD.
work="$scratch/work"
mkdir -p "$work/internal/store/migrations" "$work/internal/store/queries" "$work/docs"
git -C "$work" init -q -b main
printf -- '-- +goose Up\nSELECT 1;\n' >"$work/internal/store/migrations/00001_first.sql"
printf 'Migrations are append-only.\n' >"$work/internal/store/migrations/README.md"
printf -- '-- name: Ping :one\nSELECT 1;\n' >"$work/internal/store/queries/00001_first.sql"
printf 'notes\n' >"$work/docs/notes.md"
git -C "$work" add .
git -C "$work" -c user.email=t@example.com -c user.name=t -c commit.gpgsign=false commit -q -m "chore: seed"
printf -- '-- +goose Up\nSELECT 2;\n' >"$work/internal/store/migrations/00002_draft.sql"
outside="$scratch/outside"
mkdir -p "$outside"

# verdict HOOK PAYLOAD: runs the hook the way Claude Code does (the payload on stdin, the project directory in the
# environment, the working directory elsewhere) and prints allow, notify or deny. A hook that exits with another status
# than 0, or writes to stderr, is no verdict: Claude Code would show it as a hook error.
verdict() {
	local out rc=0
	out="$(printf '%s' "$2" | (cd "$outside" && CLAUDE_PROJECT_DIR="$repo" "$hooks/$1") 2>"$scratch/stderr")" || rc=$?
	if ((rc != 0)); then
		echo "exit $rc: $(cat "$scratch/stderr")"
	elif [[ -s "$scratch/stderr" ]]; then
		echo "stderr: $(cat "$scratch/stderr")"
	elif [[ -z "$out" ]]; then
		echo allow
	elif [[ "$(jq -r '.hookSpecificOutput.permissionDecision // empty' <<<"$out")" == "deny" ]]; then
		echo deny
	elif [[ -n "$(jq -r '.hookSpecificOutput.additionalContext // empty' <<<"$out")" ]]; then
		echo notify
	else
		echo "unreadable: $out"
	fi
}

# check HOOK EXPECTED PAYLOAD LABEL
check() {
	local got label="${4//$'\n'/ / }"
	got="$(verdict "$1" "$3")"
	if [[ "$got" == "$2" ]]; then
		printf 'ok   %s: %s -> %s\n' "$1" "$label" "$2"
	else
		printf 'FAIL %s: %s -> %s, expected %s\n' "$1" "$label" "$got" "$2"
		failures=$((failures + 1))
	fi
}

bash_payload() { jq -nc --arg c "$1" '{tool_name:"Bash",tool_input:{command:$c}}'; }
file_payload() { jq -nc --arg p "$1" '{tool_name:"Edit",tool_input:{file_path:$p}}'; }

stash() { check git-stash.sh "$1" "$(bash_payload "$2")" "$2"; }
flush() { check beads-flush.sh "$1" "$(bash_payload "$2")" "$2"; }
migration() { check migrations-append.sh "$1" "$(file_payload "$2")" "$3"; }

# git-stash.sh: only `list` and `show` read.
stash deny 'git stash'
stash deny 'git stash push -m "wip" -- internal/store'
stash deny 'git stash pop'
stash deny 'git -C ../other stash'
stash deny 'git -C . -c core.pager=cat stash push'
stash deny 'git --git-dir .git stash pop'
stash deny 'foo && git stash'
stash deny '(git stash)'
stash deny 'git stash list && git stash pop'
stash deny 'FOO=1 git stash'
stash deny 'timeout 5 git stash'
stash deny '/usr/bin/git stash'
stash deny '"git" stash'
stash deny 'git stash
git status'
stash allow 'git stash list --oneline'
stash allow 'git stash show -p stash@{0}'
stash allow 'git -C ../other stash list'
stash allow 'git stash-helper'
stash allow 'git commit -m "never git stash"'
stash allow 'echo git stash'
# An operator inside quotes is text, not the end of a command: these must not read as `git stash`.
stash allow 'git commit -m "fix; git stash pop"'
stash allow "echo 'a && git stash'"
stash allow 'git commit -m "first line
git stash pop"'
check git-stash.sh allow '{"tool_name":"Bash","tool_input":{}}' 'a payload without a command'

# beads-flush.sh: a reminder, never a block.
flush notify 'git add .beads/issues.jsonl'
flush notify 'git add .beads'
flush notify 'git add internal/ .beads/'
flush notify 'git -C ../other add .beads/issues.jsonl'
flush notify 'br sync --flush-only && git add .beads/issues.jsonl'
flush notify '"git" add ".beads/issues.jsonl"'
flush allow 'git add internal/store'
flush allow 'git diff .beads/issues.jsonl'
flush allow 'git commit -m "chore: git add .beads/issues.jsonl"'
flush allow 'echo git add .beads'
flush allow 'git addendum .beads'

# migrations-append.sh: before the first release (no v* tag) migrations are corrected in place; once a v* tag exists
# the edit of a migration that is committed is refused, and the rest stays allowed.
git -C "$work" worktree add -q "$scratch/tree" -b other
printf -- '-- +goose Up\nSELECT 3;\n' >"$scratch/tree/internal/store/migrations/00003_other.sql"
migration allow "$work/internal/store/migrations/00001_first.sql" 'a committed migration, no release tagged yet'
migration allow "$scratch/tree/internal/store/migrations/00001_first.sql" 'a committed migration in a worktree, no release tagged yet'
git -C "$work" -c tag.gpgsign=false tag not-a-release
git -C "$work" -c tag.gpgsign=false tag release-1
migration allow "$work/internal/store/migrations/00001_first.sql" 'a committed migration, only tags that are no v* tag'
git -C "$work" -c tag.gpgsign=false tag v0.1.0
migration deny "$work/internal/store/migrations/00001_first.sql" 'a committed migration, a release tagged'
migration allow "$work/internal/store/migrations/00002_draft.sql" 'a migration that is not committed yet'
migration allow "$work/docs/notes.md" 'a file outside the migrations'
migration allow "$work/internal/store/migrations/README.md" 'a file of the migrations directory that is no migration'
migration allow "$work/internal/store/queries/00001_first.sql" 'a SQL file elsewhere'
migration allow "$outside/internal/store/migrations/00001_first.sql" 'a path outside any repository'
migration deny "$scratch/tree/internal/store/migrations/00001_first.sql" 'a committed migration in a worktree, a release tagged'
migration allow "$scratch/tree/internal/store/migrations/00003_other.sql" 'a draft migration in a worktree'
check migrations-append.sh deny "$(jq -nc --arg p "$work/internal/store/migrations/00001_first.sql" '{tool_name:"MultiEdit",tool_input:{file_path:$p}}')" 'a MultiEdit of a committed migration, a release tagged'
check migrations-append.sh allow '{"tool_name":"Edit","tool_input":{}}' 'a payload without a file path'

# Without jq no hook can read its payload, so its guard is off: each says so on stderr and exits 1, which Claude Code
# shows as a hook error and which lets the call go ahead. It neither blocks the call nor stays silent.
nojq="$scratch/nojq"
mkdir -p "$nojq"
for tool in awk sed grep git dirname basename cat; do
	ln -s "$(command -v "$tool")" "$nojq/$tool"
done
payload="$(bash_payload 'git stash')"
for hook in git-stash.sh beads-flush.sh migrations-append.sh; do
	rc=0
	out="$(printf '%s' "$payload" | (cd "$outside" && PATH="$nojq" CLAUDE_PROJECT_DIR="$repo" "$hooks/$hook") 2>"$scratch/stderr")" || rc=$?
	err="$(cat "$scratch/stderr")"
	if ((rc == 1)) && [[ -z "$out" && "$err" == *"jq is missing"*"$hook is off"* ]]; then
		printf 'ok   %s: without jq -> a hook error that says the guard is off\n' "$hook"
	else
		printf 'FAIL %s: without jq -> exit %s, stdout %q, stderr %q; expected exit 1 and a line that the guard is off\n' \
			"$hook" "$rc" "$out" "$err"
		failures=$((failures + 1))
	fi
done

# The settings register exactly the hooks of .claude/hooks, each an executable script.
settings="$repo/.claude/settings.json"
if registered="$(jq -r '.hooks.PreToolUse[].hooks[].command' "$settings" 2>/dev/null)"; then
	for hook in "$hooks"/*.sh; do
		hook="$(basename "$hook")"
		[[ "$hook" == _lib.sh ]] && continue
		if [[ -x "$hooks/$hook" ]] && grep -qxF "\"\$CLAUDE_PROJECT_DIR\"/.claude/hooks/$hook" <<<"$registered"; then
			printf 'ok   %s is executable and registered in settings.json\n' "$hook"
		else
			printf 'FAIL %s is not executable or not registered in settings.json\n' "$hook"
			failures=$((failures + 1))
		fi
	done
	while read -r command; do
		script="${command//\"\$CLAUDE_PROJECT_DIR\"/$repo}"
		if [[ -x "$script" ]]; then
			printf 'ok   settings.json names %s, which exists\n' "${script##*/}"
		else
			printf 'FAIL settings.json names %s, which is not an executable script\n' "$command"
			failures=$((failures + 1))
		fi
	done <<<"$registered"
else
	echo "FAIL .claude/settings.json is valid JSON with hooks"
	failures=$((failures + 1))
fi

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
echo "all checks passed"

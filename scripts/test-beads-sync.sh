#!/usr/bin/env bash
# Verifies scripts/beads-sync.sh and the `hooks` target of Taskfile.yml without a real br: br and pre-commit are shims
# that record their calls and answer like the real ones. The hook must rebuild the issue database from
# .beads/issues.jsonl, and must not do it when the database holds changes that are not in the file, because the rebuild
# deletes them without a warning. `task hooks` must refuse a br that is missing or too old. Run in a scratch git
# repository: nothing in the working tree or its configuration is touched. Hermetic: needs go-task on the PATH.
# Run from anywhere: scripts/test-beads-sync.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

if [[ ! -x "$repo/scripts/beads-sync.sh" ]]; then
	fail "scripts/beads-sync.sh exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/beads-sync.sh exists and is executable"

# The shims write each call as one line to $CALLS. br answers the version, the status and the import the way the
# environment says; without FAKE_DIRTY its status has no dirty_count.
mkdir "$work/bin" "$work/nobr"
cat >"$work/bin/br" <<'SHIM'
#!/usr/bin/env bash
echo "br $*" >>"$CALLS"
case "$*" in
--version) echo "br $FAKE_BR_VERSION" ;;
"sync --status"*)
	printf '{\n'
	[[ -n "${FAKE_DIRTY:-}" ]] && printf '  "dirty_count": %s,\n' "$FAKE_DIRTY"
	printf '  "jsonl_exists": true\n}\n'
	;;
"sync --import-only"*) exit "${FAKE_IMPORT_STATUS:-0}" ;;
esac
SHIM
cat >"$work/bin/pre-commit" <<'SHIM'
#!/usr/bin/env bash
echo "pre-commit $*" >>"$CALLS"
SHIM
chmod +x "$work/bin/br" "$work/bin/pre-commit"
# The PATH without br: the shim of pre-commit, go-task and the system. go-task is linked, because its directory may hold
# a br too, and it is the binary itself, because the shim of mise would add the directories of all its tools to the PATH.
cp "$work/bin/pre-commit" "$work/nobr/pre-commit"
task_binary="$(mise which task 2>/dev/null || command -v task)"
ln -s "$task_binary" "$work/nobr/task"

# The scratch repository has what the target and the hook need.
scratch="$work/repo"
mkdir -p "$scratch/scripts" "$scratch/.beads"
cp "$repo/Taskfile.yml" "$scratch/"
cp "$repo/scripts/beads-sync.sh" "$scratch/scripts/"
: >"$scratch/.beads/issues.jsonl"
cd "$scratch"
git init --quiet
git add -A
git -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false commit --quiet -m "fixture"

# run [NAME=VALUE]... COMMAND...: runs the command in the scratch repository with the shims first on the PATH and the
# given changes to the environment. It sets $status, writes the output to $out and the calls of the shims to $calls.
export CALLS="$work/calls"
calls=""
run() {
	local -a vars=()
	while [[ "${1:-}" == *=* ]]; do vars+=("$1"); shift; done
	: >"$CALLS"
	status=0
	out="$(env PATH="$work/bin:$PATH" FAKE_BR_VERSION=1.10.0 "${vars[@]}" "$@" 2>&1)" || status=$?
	calls="$(cat "$CALLS")"
}
# run_without_br [NAME=VALUE]... COMMAND...: the same with a PATH that has no br.
run_without_br() {
	local -a vars=()
	while [[ "${1:-}" == *=* ]]; do vars+=("$1"); shift; done
	: >"$CALLS"
	status=0
	out="$(env PATH="$work/nobr:/usr/bin:/bin" "${vars[@]}" "$@" 2>&1)" || status=$?
	calls="$(cat "$CALLS")"
}
expect_status() {
	if ((status == $2)); then pass "$1"; else fail "$1 (exit status $status)"; printf '%s\n' "$out"; fi
}
expect_failure() {
	if ((status != 0)); then pass "$1"; else fail "$1 (exit status 0)"; printf '%s\n' "$out"; fi
}
expect_output() {
	if grep -qF -- "$2" <<<"$out"; then pass "$1"; else fail "$1 (wanted '$2')"; printf '%s\n' "$out"; fi
}
expect_no_output() {
	if [[ -z "$out" ]]; then pass "$1"; else fail "$1"; printf '%s\n' "$out"; fi
}
expect_calls() {
	if [[ "$calls" == "$2" ]]; then pass "$1"; else fail "$1"; printf 'calls:\n%s\nwanted:\n%s\n' "$calls" "$2"; fi
}

# task hooks accepts a br that is new enough.
git config --unset merge.beads.driver || true
run task hooks
expect_status "task hooks succeeds with br 1.10.0" 0

# A br that is too old, or none, stops it before anything is installed.
git config --unset merge.beads.driver || true
run FAKE_BR_VERSION=1.9.3 task hooks
expect_failure "task hooks fails with br 1.9.3"
expect_output "task hooks names the version it needs" "br 1.10.0 or newer"
if ! grep -q '^pre-commit' <<<"$calls"; then pass "task hooks installs nothing with br 1.9.3"; else fail "task hooks installs nothing with br 1.9.3"; fi
if git config merge.beads.driver >/dev/null; then fail "task hooks sets no merge driver with br 1.9.3"; else pass "task hooks sets no merge driver with br 1.9.3"; fi
run FAKE_BR_VERSION=1.100.0 task hooks
expect_status "task hooks compares versions as numbers (1.100.0)" 0
run_without_br task hooks
expect_failure "task hooks fails without br"
expect_output "task hooks names the version it needs without br" "br 1.10.0 or newer"
if ! grep -q '^pre-commit' <<<"$calls"; then pass "task hooks installs nothing without br"; else fail "task hooks installs nothing without br"; fi

# The hook asks for the status first and imports only when nothing is unflushed; it is silent then.
sync_hook=scripts/beads-sync.sh
run FAKE_DIRTY=0 "$sync_hook"
expect_status "no unflushed changes: exit 0" 0
expect_calls "no unflushed changes: the status, then the import" "br sync --status --json --no-auto-import --no-auto-flush
br sync --import-only --rebuild"
expect_no_output "no unflushed changes: no output"

run FAKE_DIRTY=2 "$sync_hook"
expect_status "unflushed changes: exit 0" 0
if ! grep -q 'import-only' <<<"$calls"; then pass "unflushed changes: no import"; else fail "unflushed changes: no import"; fi
expect_output "unflushed changes: the output counts them" "2 unflushed changes"
expect_output "unflushed changes: the output names the flush" "br sync --flush-only"
expect_output "unflushed changes: the output names the import" "br sync --import-only --rebuild"

run "$sync_hook"
expect_status "status without dirty_count: exit 1" 1
if ! grep -q 'import-only' <<<"$calls"; then pass "status without dirty_count: no import"; else fail "status without dirty_count: no import"; fi

run FAKE_DIRTY=0 FAKE_IMPORT_STATUS=7 "$sync_hook"
expect_status "failing import: its exit status" 7

run_without_br "$sync_hook"
expect_status "no br: exit 0" 0
expect_output "no br: the output says so" "br is not installed"

mv .beads/issues.jsonl .beads/issues.jsonl.away
run FAKE_DIRTY=0 "$sync_hook"
expect_status "no issue file: exit 0" 0
expect_calls "no issue file: br is not called" ""
mv .beads/issues.jsonl.away .beads/issues.jsonl

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all beads-sync checks passed\n'

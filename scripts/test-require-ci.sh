#!/usr/bin/env bash
# Verifies scripts/require-ci.sh, the gate of the release workflow, with a made-up `gh` on the PATH: it passes only
# when GitHub reports a successful CI run for the commit, and fails closed (no run, a failing `gh`, no argument). Then
# it checks the wiring that the script alone cannot show: the release workflow runs the gate in a job that the image job
# needs; `task lint` runs hadolint and editorconfig-checker; CI checks the secrets and the commit messages on a full
# clone; and CI runs every step of `task check`, spread over its jobs.
# Needs no network. WORKFLOWS_DIR and TASKFILE override the files to check.
# Run from anywhere: scripts/test-require-ci.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo/scripts/require-ci.sh"
workflows="${WORKFLOWS_DIR:-$repo/.github/workflows}"
taskfile="${TASKFILE:-$repo/Taskfile.yml}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# The made-up gh records its arguments and prints what FAKE_GH_OUTPUT says (the count `--jq length` would print), or
# fails when FAKE_GH_FAIL is set.
mkdir "$work/bin"
cat >"$work/bin/gh" <<'GH'
#!/usr/bin/env bash
printf '%s\n' "$*" >"$FAKE_GH_ARGS"
if [[ -n "${FAKE_GH_FAIL:-}" ]]; then echo "gh: HTTP 403" >&2; exit 1; fi
printf '%s\n' "${FAKE_GH_OUTPUT:-0}"
GH
chmod +x "$work/bin/gh"
export FAKE_GH_ARGS="$work/args"
sha="0123456789abcdef0123456789abcdef01234567"

# run_gate [ARG...]: runs the gate with the made-up gh, leaves the output in $work/out and the status in $status.
run_gate() {
	status=0
	PATH="$work/bin:$PATH" "$script" "$@" >"$work/out" 2>&1 || status=$?
}

if [[ ! -x "$script" ]]; then
	fail "scripts/require-ci.sh exists and is executable"
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
pass "scripts/require-ci.sh exists and is executable"

FAKE_GH_OUTPUT=1 run_gate "$sha"
if ((status == 0)); then pass "passes when CI succeeded on the commit"; else fail "passes when CI succeeded on the commit (status $status)"; fi
args="$(cat "$work/args")"
if [[ "$args" == *"--workflow ci.yml"* && "$args" == *"--commit $sha"* && "$args" == *"--status success"* ]]; then pass "asks for the successful runs of ci.yml for the commit"; else fail "asks for the successful runs of ci.yml for the commit (gh $args)"; fi

FAKE_GH_OUTPUT=0 run_gate "$sha"
if ((status != 0)) && grep -Fq "$sha" "$work/out" && grep -Fq 'no successful CI run' "$work/out"; then pass "fails and names the commit when CI has no successful run on it"; else fail "fails and names the commit when CI has no successful run on it (status $status)"; fi

FAKE_GH_FAIL=1 run_gate "$sha"
if ((status != 0)); then pass "fails closed when gh fails"; else fail "fails closed when gh fails"; fi

run_gate
if ((status != 0)); then pass "fails without a commit"; else fail "fails without a commit"; fi

# job_block FILE JOB: the lines of one job of a workflow.
job_block() {
	awk -v job="  $2:" '
		$0 == job { injob = 1; print; next }
		injob && /^  [a-z]/ { injob = 0 }
		injob { print }
	' "$workflows/$1"
}

gate="$(job_block release.yml ci)"
if grep -Fq 'scripts/require-ci.sh "$GITHUB_SHA"' <<<"$gate" && grep -Eq '^ +actions: read$' <<<"$gate"; then pass "release.yml runs the gate on the tagged commit with actions: read"; else fail "release.yml runs scripts/require-ci.sh \"\$GITHUB_SHA\" in a ci job with actions: read"; fi
if grep -Eq '^    needs: ci$' <<<"$(job_block release.yml image)"; then pass "the image job of release.yml needs the gate"; else fail "the image job of release.yml needs the ci job"; fi
if grep -Eq '^    needs: image$' <<<"$(job_block release.yml release)"; then pass "the release job of release.yml needs the image job"; else fail "the release job of release.yml needs the image job"; fi

# task_block NAME: the lines of one task of the Taskfile.
task_block() {
	awk -v task="  $1:" '
		$0 == task { intask = 1; print; next }
		intask && /^  [a-z]/ { intask = 0 }
		intask { print }
	' "$taskfile"
}
# runs_task JOB TASK: the job of ci.yml has a step that runs `task TASK`, alone or with arguments.
runs_task() { grep -Eq "^ +run: task $2( |\$)" <<<"$(job_block ci.yml "$1")"; }

lint="$(task_block lint)"
if grep -Eq '^ +- hadolint Dockerfile$' <<<"$lint"; then pass "task lint runs hadolint on the Dockerfile"; else fail "task lint runs hadolint on the Dockerfile"; fi
if grep -Eq '^ +- editorconfig-checker$' <<<"$lint"; then pass "task lint runs editorconfig-checker on every tracked file"; else fail "task lint runs editorconfig-checker on every tracked file"; fi

# gitleaks and the commit messages: the hooks check them on a commit, which --no-verify skips, so CI checks them again.
# gitleaks reads the history and the commit check walks a range of it, so both clones must be complete.
if grep -Eq '^ +- gitleaks git ' <<<"$(task_block lint:secrets)"; then pass "task lint:secrets runs gitleaks on the history"; else fail "task lint:secrets runs gitleaks on the history"; fi
if grep -Eq '^ +- task: lint:secrets$' <<<"$(task_block check)"; then pass "task check runs lint:secrets"; else fail "task check runs lint:secrets"; fi
if grep -Fq 'scripts/check-commits.sh' <<<"$(task_block lint:commits)"; then pass "task lint:commits runs scripts/check-commits.sh"; else fail "task lint:commits runs scripts/check-commits.sh"; fi
for job_task in secrets:lint:secrets commits:lint:commits; do
	job="${job_task%%:*}" name="${job_task#*:}"
	if runs_task "$job" "$name" && grep -Eq '^ +fetch-depth: 0$' <<<"$(job_block ci.yml "$job")"; then pass "the $job job of ci.yml runs task $name on a full clone"; else fail "the $job job of ci.yml runs task $name on a full clone (fetch-depth: 0)"; fi
done

# CI runs every step of `task check`, spread over its jobs, so a green CI is a green `task check`. Three steps run in
# another form there: the Go tests once, with coverage (cover), the web tests with coverage (web:cover), and the web
# build as part of the build of the service (build, in the end-to-end job).
if grep -Eq 'go test -race ' <<<"$(task_block cover)"; then pass "task cover runs the Go tests with the race detector"; else fail "task cover runs the Go tests with the race detector"; fi
if grep -Eq '^ +scripts/go-plain-tests.sh$' <<<"$(task_block test:go)"; then pass "task test:go runs the tests that skip the race detector"; else fail "task test:go runs the tests that skip the race detector"; fi
steps="$(task_block check | sed -nE 's/^ +- task: ([a-z:-]+)$/\1/p')"
steps="$(sed -E 's/^test$/test:go\nweb:test\ntest:scripts/' <<<"$steps" | sed -E 's/^test:go$/cover/; s/^web:test$/web:cover/; s/^web:build$/build/')"
for step in $steps; do
	if grep -Eq "^ +run: task $step( |\$)" "$workflows/ci.yml"; then pass "ci.yml runs task $step of task check"; else fail "ci.yml runs task $step of task check"; fi
done
if [[ -z "$steps" ]]; then fail "task check has steps"; fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all gate checks passed\n'

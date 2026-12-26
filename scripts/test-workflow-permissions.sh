#!/usr/bin/env bash
# Guards the permissions of the workflows: the token of each is read-only except where a job needs more, and no job
# gets more than the list below says. A widened permission is the one edit of a workflow that review can miss.
# The syntax of the workflows is actionlint's job (`task lint`). WORKFLOWS_DIR overrides the directory to check.
# Run from anywhere: scripts/test-workflow-permissions.sh
set -euo pipefail

dir="${WORKFLOWS_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/.github/workflows}"
failures=0

# permissions FILE [JOB]: the "name: level" lines of the permissions block of the job, or of the workflow without a job,
# sorted; "{}" for `permissions: {}`.
permissions() {
	awk -v job="${2:+  $2:}" '
		job != "" && $0 == job { injob = 1; next }
		job != "" && injob && /^  [a-z]/ { injob = 0 }
		job == "" && /^permissions:$/ { inblock = 1; next }
		injob && /^    permissions: \{\}$/ { print "{}"; next }
		injob && /^    permissions:$/ { inblock = 1; next }
		inblock && /^ +[a-z-]+: / { sub(/^ +/, ""); print; next }
		inblock { inblock = 0 }
	' "$dir/$1" | sort
}
# expect FILE JOB LINE...: the job (JOB "" for the workflow) has exactly these permissions.
expect() {
	local file="$1" job="$2"; shift 2
	local want got
	want="$(printf '%s\n' "$@" | sort)"
	got="$(permissions "$file" "$job")"
	if [[ "$got" == "$want" ]]; then printf 'ok   %s %s\n' "$file" "${job:-workflow}"; else
		printf 'FAIL %s %s: want [%s] got [%s]\n' "$file" "${job:-workflow}" "${want//$'\n'/, }" "${got//$'\n'/, }"; failures=$((failures + 1)); fi
}

expect ci.yml "" 'contents: read'
expect ci.yml changes 'contents: read' 'actions: read'
expect ci.yml badges '{}'
expect release.yml "" 'contents: read'
expect release.yml ci 'contents: read' 'actions: read'
expect release.yml image 'contents: read' 'packages: write' 'id-token: write' 'attestations: write'
expect release.yml release 'contents: write'

# Every grant of write is one of those above, and no workflow runs untrusted code with a token (pull_request_target).
writes="$(cat "$dir"/ci.yml "$dir"/release.yml | grep -Ec '^\s+[a-z-]+: write$' || true)"
if ((writes == 4)); then printf 'ok   four grants of write in all\n'; else printf 'FAIL %s grants of write, want 4\n' "$writes"; failures=$((failures + 1)); fi
# Two other spellings of a grant that the block reader above does not see: write-all, and a flow-style mapping.
if grep -Eq 'write-all|\{[^}]*: *write' "$dir"/*.yml; then printf 'FAIL a workflow grants write-all or a flow-style write\n'; failures=$((failures + 1)); fi
if grep -Eq '^\s*pull_request_target:' "$dir"/*.yml; then printf 'FAIL a workflow uses pull_request_target\n'; failures=$((failures + 1)); fi

if ((failures > 0)); then printf '%d check(s) failed\n' "$failures"; exit 1; fi
printf 'all workflow permission checks passed\n'

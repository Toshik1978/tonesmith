#!/usr/bin/env bash
# The gate of the release workflow: succeeds only when the CI workflow (ci.yml) has a successful run for the commit,
# so that a tag pushed on a commit that CI has not passed, or has not finished, publishes nothing. It fails closed:
# when GitHub cannot be asked, the answer is no.
# Needs gh, with GH_TOKEN (actions: read) and GH_REPO set.
# Usage: scripts/require-ci.sh COMMIT
set -euo pipefail

if (($# != 1)) || [[ -z "$1" ]]; then
	echo "usage: scripts/require-ci.sh COMMIT" >&2
	exit 2
fi
sha="$1"

passed="$(gh run list --workflow ci.yml --commit "$sha" --status success --limit 100 --json conclusion --jq length)"
if [[ ! "$passed" =~ ^[0-9]+$ ]] || ((passed == 0)); then
	echo "::error::no successful CI run for the commit $sha: push the commit to a branch, wait for CI to pass, then push the tag again"
	exit 1
fi
echo "CI succeeded on the commit $sha ($passed run(s))"

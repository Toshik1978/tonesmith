#!/usr/bin/env bash
# Tells CI whether the code has to be tested: prints code=false when only documents changed since the nearest earlier
# commit that passed CI on main, else code=true. It compares with a commit that passed, not with the one before the
# push: after a run that failed or was cancelled, a document would turn main green, and a release takes any commit whose
# run is green (require-ci.sh). When it cannot tell, the tests run.
#
# Documents are the Markdown files of docs/ and at the top, specs/ and .beads/. The contracts of the specs,
# docs/DATA-EXPORT.md and docs/LIBRARY.md are not: Go tests read them. The icons of the web app are made from the logo in
# docs/assets. Markdown elsewhere is part of the program or of its tests, such as the instructions to the AI.
# Needs gh, with GH_TOKEN (actions: read) and GH_REPO set, and the whole history.
# Usage: scripts/ci-scope.sh COMMIT
set -euo pipefail

if (($# != 1)) || [[ -z "$1" ]]; then
	echo "usage: scripts/ci-scope.sh COMMIT" >&2
	exit 2
fi

answer() {
	echo "$2" >&2
	echo "code=$1"
	exit 0
}

is_document() {
	case "$1" in
	specs/*/contracts/* | docs/DATA-EXPORT.md | docs/LIBRARY.md) return 1 ;;
	docs/*.md | specs/* | .beads/*) return 0 ;;
	*/*) return 1 ;;
	*.md) return 0 ;;
	*) return 1 ;;
	esac
}

passed="$(gh run list --workflow ci.yml --branch main --event push --status success --limit 100 --json headSha --jq '.[].headSha')" ||
	answer true "GitHub cannot be asked which commits passed: testing everything"

base=""
while IFS= read -r commit; do
	if grep -Fxq "$commit" <<<"$passed"; then base="$commit"; break; fi
done < <(git rev-list --skip=1 "$1")
if [[ -z "$base" ]]; then answer true "no earlier commit passed CI: testing everything"; fi

while IFS= read -r -d '' file; do
	if ! is_document "$file"; then answer true "$file changed since $base, which passed CI: testing everything"; fi
done < <(git diff --name-only --no-renames -z "$base" "$1")
answer false "only documents changed since $base, which passed CI"

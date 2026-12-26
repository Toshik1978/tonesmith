#!/usr/bin/env bash
# Prints the release notes of one version: the text of its section in CHANGELOG.md (see .cliff.toml), without the
# `## [X.Y.Z] - date` heading and without blank lines at either end. The release workflow uses it to check that a
# pushed vX.Y.Z tag has a section and to publish that text. It fails, printing nothing on stdout, when the version
# has no section, or when the section is empty or starts with the list of commits: a summary comes first, by hand.
#
# Usage: scripts/release-notes.sh VERSION [CHANGELOG]
#   VERSION     X.Y.Z or vX.Y.Z (the name of the git tag); matched exactly, never as a pattern
#   CHANGELOG   defaults to CHANGELOG.md in the repository root
set -euo pipefail

usage() {
	echo "usage: ${0##*/} VERSION [CHANGELOG]" >&2
	exit 2
}

(($# >= 1 && $# <= 2)) || usage
version="${1#v}"
[[ -n "$version" ]] || usage
changelog="${2:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/CHANGELOG.md}"
[[ -f "$changelog" ]] || { echo "$changelog not found" >&2; exit 1; }

# The version goes through the environment and is compared as a string, so no character of it is special. Blank
# lines are held back until a non-blank line follows, so the notes have none at either end.
notes="$(VERSION="$version" awk '
	/^## \[/ {
		heading = $0
		sub(/^## \[/, "", heading)
		sub(/\].*$/, "", heading)
		if (inside) exit
		inside = (heading == ENVIRON["VERSION"])
		next
	}
	inside && $0 ~ /^[[:space:]]*$/ { if (started) blanks++; next }
	inside { started = 1; for (; blanks > 0; blanks--) print ""; print }
' "$changelog")"

if [[ -z "$notes" ]]; then
	if grep -Fq "## [${version}]" "$changelog"; then
		echo "the section of version ${version} in ${changelog} is empty" >&2
	else
		echo "${changelog} has no section for version ${version}: run 'task changelog' and commit the result before tagging" >&2
	fi
	exit 1
fi
if [[ "$notes" == '### '* || "$notes" == '- '* ]]; then
	echo "the section of version ${version} in ${changelog} has no summary: write below its heading what the release brings" >&2
	exit 1
fi
printf '%s\n' "$notes"

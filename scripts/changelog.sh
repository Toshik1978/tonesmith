#!/usr/bin/env bash
# Prepends the section for the next release to CHANGELOG.md with git-cliff (see .cliff.toml).
# The next version is derived from the Conventional Commits since the latest vX.Y.Z tag.
#
# Safe to run repeatedly: sections of versions that have no git tag yet (the previously
# generated, still unreleased section) are dropped first, so the result does not depend on how
# often this runs. The summary written by hand below the heading of the dropped section, up to its first group of
# commits, moves to the new one. Sections of tagged releases are never touched. When there is nothing to
# release, the file is left as it is.
#
# Usage: scripts/changelog.sh   (or: task changelog)
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
changelog="CHANGELOG.md"

command -v git-cliff >/dev/null 2>&1 || { echo "missing required tool: git-cliff" >&2; exit 1; }
[[ -f "$changelog" ]] || { echo "$changelog not found" >&2; exit 1; }

work="$(mktemp)"
log="$(mktemp)"
trap 'rm -f "$work" "$log"' EXIT

# git-cliff logs progress and warnings to stderr on every run; show them only when it fails.
cliff() {
	local status=0
	git-cliff "$@" 2>"$log" || status=$?
	if ((status != 0)); then
		cat "$log" >&2
		echo "git-cliff failed (exit $status): $changelog left unchanged" >&2
		return "$status"
	fi
}

# The unreleased section alone (no header). Without releasable commits (none at all, or only
# skipped ones) git-cliff prints at most a bare heading of the current version, with no groups.
unreleased="$(cliff --bump --unreleased --strip all)"
if ! grep -q '^### ' <<<"$unreleased"; then
	echo "no unreleased changes: $changelog left unchanged"
	exit 0
fi

# Versions that exist as vX.Y.Z tags; every other section is a leftover of an earlier run.
tagged="$(git tag --list 'v[0-9]*' | sed 's/^v//')"

# All edits happen on a scratch copy; CHANGELOG.md is replaced only after every step succeeded.
# The tag list goes through the environment because BSD awk rejects newlines in -v values.
TAGGED="$tagged" awk '
	BEGIN {
		n = split(ENVIRON["TAGGED"], list, "\n")
		for (i = 1; i <= n; i++) known[list[i]] = 1
		keep = 1
	}
	/^## \[/ {
		version = $0
		sub(/^## \[/, "", version)
		sub(/\].*$/, "", version)
		keep = (version in known)
	}
	# Blank lines are held back until a non-blank line follows, so the file never ends with one.
	keep && $0 == "" { blanks++; next }
	keep { for (; blanks > 0; blanks--) print ""; print }
' "$changelog" >"$work"

# The summary of the newest section, when that section is about to be replaced.
summary="$(TAGGED="$tagged" awk '
	BEGIN { n = split(ENVIRON["TAGGED"], list, "\n"); for (i = 1; i <= n; i++) known[list[i]] = 1 }
	/^## \[/ {
		if (inside) exit
		version = $0
		sub(/^## \[/, "", version)
		sub(/\].*$/, "", version)
		if (version in known) exit
		inside = 1
		next
	}
	inside && /^### (Features|Bug Fixes|Others)$/ { exit }
	inside && $0 == "" { if (started) blanks++; next }
	inside { started = 1; for (; blanks > 0; blanks--) print ""; print }
' "$changelog")"

cliff --bump --unreleased --prepend "$work" >/dev/null
if [[ -n "$summary" ]]; then
	SUMMARY="$summary" awk '
		{ print }
		/^## \[/ && !done { print ""; print ENVIRON["SUMMARY"]; done = 1 }
	' "$work" >"$log"
	cat "$log" >"$work"
fi
cat "$work" >"$changelog"
echo "$changelog updated: $(grep -m1 '^## \[' "$changelog")"

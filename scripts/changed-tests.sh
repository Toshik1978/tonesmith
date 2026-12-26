#!/usr/bin/env bash
# Runs the tests of what changed since a commit, for the hook of a push: the Go packages with a changed file, without
# the race detector, the web tests that a changed file reaches, and the script tests when anything else changed. CI runs
# everything, with the race detector. With --list it prints what it would run. BASE is by default what the push starts
# from (pre-commit sets PRE_COMMIT_FROM_REF), else where the branch left origin/main. Without an origin/main, as on the
# first push to a new repository, everything counts as changed. The tests of the database need
# TONESMITH_TEST_DATABASE_URL, which `task test:changed` sets.
# Usage: scripts/changed-tests.sh [--list] [BASE]
set -euo pipefail

list=false
if [[ "${1:-}" == --list ]]; then list=true; shift; fi
cd "$(git rev-parse --show-toplevel)"

base="${1:-${PRE_COMMIT_FROM_REF:-}}"
all=false
if [[ -z "$base" ]] && ! git rev-parse --verify --quiet 'origin/main^{commit}' >/dev/null; then
	all=true
else
	if [[ -z "$base" ]]; then base="$(git merge-base origin/main HEAD)"; fi
	base="$(git rev-parse --verify --quiet "$base^{commit}")" || { echo "changed-tests: the base is no commit here" >&2; exit 1; }
fi

# package_of prints the directory of the Go package that a file belongs to: its own, or the nearest above it.
package_of() {
	local dir="$1"
	while dir="$(dirname "$dir")" && [[ "$dir" != . ]]; do
		if compgen -G "$dir/*.go" >/dev/null; then printf './%s\n' "$dir"; return; fi
	done
}

files=""
if ! $all; then files="$(git diff --name-only "$base" HEAD)"; fi
packages=() web=$all scripts=$all every=$all
while IFS= read -r file; do
	case "$file" in
	'') ;;
	internal/* | cmd/*) package="$(package_of "$file")"; if [[ -n "$package" ]]; then packages+=("$package"); fi ;;
	web/*) web=true ;;
	go.mod | go.sum) every=true scripts=true ;;
	*) scripts=true ;;
	esac
done <<<"$files"

if $every; then packages=(./...); fi
if ((${#packages[@]} > 0)); then mapfile -t packages < <(printf '%s\n' "${packages[@]}" | sort -u); fi

if $list; then
	if ((${#packages[@]} > 0)); then printf 'go %s\n' "${packages[@]}"; fi
	if $web; then echo web; fi
	if $scripts; then echo scripts; fi
	exit 0
fi

if ((${#packages[@]} > 0)); then go test "${packages[@]}"; fi
if $all; then npm --prefix web test; elif $web; then npm --prefix web test -- --changed "$base"; fi
if $scripts; then task test:scripts; fi

#!/usr/bin/env bash
# Checks the message of every commit in BASE..HEAD against Conventional Commits, for `task lint:commits` and CI's
# commits job. A commit made with --no-verify, or on a machine without the hooks, skips the commit-msg hook; this is
# where CI catches it. The check is that hook itself (conventional-pre-commit of .pre-commit-config.yaml, run through
# pre-commit), so the rule has one definition. Merge commits are skipped: git writes their message.
# A BASE that names no commit, such as the all-zero "before" of a branch's first push, checks the commits that
# COMMITS_FALLBACK_BASE (default origin/main) does not have, or only HEAD when that ref does not exist either.
# COMMIT_MSG_CHECK replaces the checker (the tests use it); the message file is its last argument.
# Usage: scripts/check-commits.sh BASE [HEAD]
set -euo pipefail

if (($# < 1 || $# > 2)); then
	echo "usage: $0 BASE [HEAD]" >&2
	exit 2
fi
base="$1"
head="${2:-HEAD}"
fallback="${COMMITS_FALLBACK_BASE:-origin/main}"
read -ra checker <<<"${COMMIT_MSG_CHECK:-pre-commit run conventional-pre-commit --hook-stage commit-msg --commit-msg-filename}"

if git rev-parse --verify --quiet "${base}^{commit}" >/dev/null; then
	revs="$(git rev-list --no-merges --reverse "${base}..${head}")"
elif git rev-parse --verify --quiet "${fallback}^{commit}" >/dev/null; then
	revs="$(git rev-list --no-merges --reverse "${fallback}..${head}")"
else
	revs="$(git rev-list --no-merges -1 "$head")"
fi

message="$(mktemp)"
trap 'rm -f "$message"' EXIT

checked=0
failed=0
while IFS= read -r sha; do
	[[ -n "$sha" ]] || continue
	checked=$((checked + 1))
	git log -1 --format=%B "$sha" >"$message"
	if ! "${checker[@]}" "$message"; then
		# The hook prints the message, not the commit it belongs to.
		git log -1 --format='       in %h (%an, %ad)' --date=short "$sha" >&2
		failed=$((failed + 1))
	fi
done <<<"$revs"

echo "checked $checked commit message(s)"
if ((failed > 0)); then
	echo "$failed commit message(s) do not follow Conventional Commits; reword them (git rebase -i) and install the hooks: task hooks" >&2
	exit 1
fi

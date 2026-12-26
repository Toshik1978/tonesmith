#!/usr/bin/env bash
# Rejects non-ASCII characters in the given .sql files and prints each offending line as
# file:line. sqlc silently truncates on some non-ASCII input, so the guard runs before commit.
# Usage: scripts/check-sql-ascii.sh FILE...
set -uo pipefail

# The C locale makes grep match bytes, so any byte above 0x7F is caught, including invalid UTF-8.
export LC_ALL=C

status=0
for file in "$@"; do
	if [[ ! -r "$file" ]]; then
		printf '%s: cannot read file\n' "$file" >&2
		status=1
		continue
	fi
	# grep exits 0 on a match, 1 on no match and 2 or more on an error; an error must not pass.
	hits="$(grep -a -n -P '[^\x00-\x7F]' -- "$file")"
	case $? in
	0)
		while IFS= read -r hit; do
			printf '%s:%s: non-ASCII character\n' "$file" "${hit%%:*}"
		done <<<"$hits"
		status=1
		;;
	1) ;;
	*)
		printf '%s: grep failed, file not checked\n' "$file" >&2
		status=1
		;;
	esac
done
exit "$status"

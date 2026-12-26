#!/usr/bin/env bash
# Makes the issue database of br equal to .beads/issues.jsonl of the branch that is checked out. The database is one
# per clone and the file one per branch, so after a checkout, a merge, a rebase or an amend the database may hold the
# issues of another branch, and the next flush would write them into this one. Run by the post-checkout, post-merge
# and post-rewrite hooks (.pre-commit-config.yaml), from the repository root; silent unless something is wrong.
#
# The import deletes the changes of the database that are not in the file, without a warning, so it only runs when
# br says there are none; otherwise the script says what to do and exits 0, and nothing is lost.
set -euo pipefail

file=.beads/issues.jsonl
[[ -f "$file" ]] || exit 0
if ! command -v br >/dev/null 2>&1; then
	echo "beads: br is not installed, so the issue database was not updated from $file. See CONTRIBUTING.md." >&2
	exit 0
fi

# --no-auto-import and --no-auto-flush make the status a read: it changes nothing.
status=0
report="$(br sync --status --json --no-auto-import --no-auto-flush 2>&1)" || status=$?
if ((status != 0)); then
	printf 'beads: br sync --status failed (exit %d):\n%s\n' "$status" "$report" >&2
	exit "$status"
fi
dirty="$(sed -n 's/^[[:space:]]*"dirty_count":[[:space:]]*\([0-9][0-9]*\).*/\1/p' <<<"$report" | head -n 1)"
if [[ -z "$dirty" ]]; then
	printf 'beads: br sync --status did not report dirty_count, so %s was not imported:\n%s\n' "$file" "$report" >&2
	exit 1
fi
if ((dirty > 0)); then
	printf "beads: the issue database has %d unflushed changes, so %s was not imported. Run 'br sync --flush-only', then 'br sync --import-only --rebuild'.\n" "$dirty" "$file"
	exit 0
fi

status=0
report="$(br sync --import-only --rebuild 2>&1)" || status=$?
if ((status != 0)); then
	printf 'beads: br sync --import-only --rebuild failed (exit %d):\n%s\n' "$status" "$report" >&2
	exit "$status"
fi

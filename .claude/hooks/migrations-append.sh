#!/bin/sh
# PreToolUse (Edit|MultiEdit|Write): once a release is tagged (a v* tag, see docs/RELEASING.md), deny a change to a
# migration that is already committed. From then on migrations are append-only: an installation that applied the old
# text would never see the new one. Before the first release no installation is outside the owner's development and test
# databases, so the migrations are corrected in place, and the hook lets the edit through. A migration that is not
# committed yet (new, or changed only in the working tree) may always be edited. "Committed" means present at HEAD of the
# repository that holds the file, so a worktree judges by its own HEAD; tags are shared by all worktrees.
lib="${CLAUDE_PROJECT_DIR:+$CLAUDE_PROJECT_DIR/.claude/hooks}"
lib="${lib:-$(dirname -- "$0")}/_lib.sh"
[ -r "$lib" ] || exit 0 # Never block a tool call over a missing library: dash exits 2 on an unsourceable file.
. "$lib"
hook_read_file_path
# Not needed for the verdict (the case on rel below refuses every other file too), but it spares the cd and the git
# calls on every edit of a file that is no SQL.
case "$path" in *.sql) ;; *) exit 0 ;; esac
dir=$(cd "$(dirname -- "$path")" 2>/dev/null && pwd -P) || exit 0
prefix=$(git -C "$dir" rev-parse --show-prefix 2>/dev/null) || exit 0
rel="$prefix$(basename -- "$path")"
case "$rel" in internal/store/migrations/*.sql) ;; *) exit 0 ;; esac
git -C "$dir" cat-file -e "HEAD:$rel" 2>/dev/null || exit 0
[ -n "$(git -C "$dir" tag --list 'v*' 2>/dev/null)" ] || exit 0 # No release yet: migrations are corrected in place.
hook_deny "$rel is already committed, and a release is tagged (a v* tag), so migrations are append-only: an installation that applied it would never see a change. Add a new migration with the next number instead (see internal/store/migrations/), and write the correction there. Only a migration that is not committed yet may still be edited."

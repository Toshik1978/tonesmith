#!/bin/sh
# PreToolUse (Bash): before `git add` names .beads/, remind to run `br sync --flush-only`, so that the issues file holds
# what the database holds. A reminder, not a block: the call goes ahead. Only a `git add` that names .beads/ is seen:
# `git add -A`, `git add .`, `git add -u`, `git commit -a` and `git stage` may stage the file too, and are out of scope.
lib="${CLAUDE_PROJECT_DIR:+$CLAUDE_PROJECT_DIR/.claude/hooks}"
lib="${lib:-$(dirname -- "$0")}/_lib.sh"
[ -r "$lib" ] || exit 0 # Never block a tool call over a missing library: dash exits 2 on an unsourceable file.
. "$lib"
hook_read_command
hit=$(hook_segments | grep -E '^git[[:space:]]+add([[:space:]]|$)')
[ -n "$hit" ] || exit 0
printf '%s\n' "$hit" | grep -q '\.beads' || exit 0
hook_notify 'Run `br sync --flush-only` before staging .beads/, so that the issues file holds the latest changes.'

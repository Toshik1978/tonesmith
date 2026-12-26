#!/bin/sh
# PreToolUse (Bash): deny `git stash`, except `git stash list` and `git stash show`, which only read.
# Why: agents working in parallel share one checkout, and a stash (a bare `git stash` is `push`) silently takes
# uncommitted work out of the tree, work that may belong to another agent or be bookkeeping in .beads/. A later `pop`
# can conflict or land on another commit.
lib="${CLAUDE_PROJECT_DIR:+$CLAUDE_PROJECT_DIR/.claude/hooks}"
lib="${lib:-$(dirname -- "$0")}/_lib.sh"
[ -r "$lib" ] || exit 0 # Never block a tool call over a missing library: dash exits 2 on an unsourceable file.
. "$lib"
hook_read_command
hit=$(hook_segments | grep -E '^git[[:space:]]+stash([[:space:]]|$)' \
	| grep -vE '^git[[:space:]]+stash[[:space:]]+(list|show)([[:space:]]|$)')
[ -n "$hit" ] || exit 0
hook_deny 'git stash is blocked here: agents work in one shared checkout, and a stash silently takes uncommitted work (maybe another agent'\''s, maybe .beads/ bookkeeping) out of the tree; a later pop can conflict or land on the wrong commit. Commit the work instead: a normal commit, or `git commit --fixup=<sha>` when it belongs to an earlier commit. To keep changes apart, use a worktree (`git worktree add`). `git stash list` and `git stash show` are allowed.'

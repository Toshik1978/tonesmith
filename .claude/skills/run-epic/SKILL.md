---
name: run-epic
description: Work a whole epic of beads to closed, autonomously, with superpowers subagent-driven development - the full quality gate at the end of each feature only, focused tests per task, fixes folded into the commit they fix when the owner asks. Invoke as /run-epic <epic-id>.
argument-hint: "[epic-id]"
disable-model-invocation: true
---

# Run an epic

The epic is `$ARGUMENTS`. If that is empty, it is the one `br list --type epic --label sp-active` returns.

**Goal: close every bead in the epic.** Work autonomously; stop only for a decision that is the owner's (below).

## How

- Use `superpowers:subagent-driven-development`, from its setup step. A Spec Kit feature that is not in beads yet goes
  through `/speckit-superpowers-execute` first, which imports `tasks.md` and hands over to the same workflow.
- The epic's `design` field is the binding authority; a task's description is its argument. Rulings go on the epic as
  comments.
- Run tasks in parallel only when they touch different files and gain time, each in its own worktree.
- Every task is test-first (`.specify/memory/constitution.md`, principle I): the implementer shows the failing test
  before the code.

## The gate: once per feature, not per task

- **After each task**: the focused tests of what changed, and the lint of what was touched - the table in the
  quality-gate skill. Not `task check`.
- **At the end of each feature**, before its beads close and its commits collapse: the full gate of the quality-gate
  skill (`task check`, `task test:e2e`, the image build). It takes minutes; running it per task slows the epic down for
  nothing the focused tests miss.
- **Before the epic is called done**: the full gate passes on the tip, every step of it.

## New work found on the way

File each new bug, gap or follow-up as a bead under the epic when you find it, and do it **at the end**, after the
planned beads, unless it blocks one of them. A review finding of a task is fixed in that task's review loop.

## Commits

Each feature ends as one commit, as Superpowers leaves it when the feature closes: that commit is "small and focused"
in the constitution's sense, one feature under one subject. When the owner asks for fixes to go into the commit they
fix (a fix of a feature that is already committed, a review round on an earlier commit):

1. Commit the fix at the tip with `git commit --fixup=<sha of the commit it fixes>`. Find the commit by its subject
   (`git log --format='%h %s'`); SHAs change after every rewrite.
2. Fold once the review approved it, from a clean tree:

   ```bash
   PRE=$(git rev-parse HEAD)
   GIT_SEQUENCE_EDITOR=: git rebase -i --autosquash --exec 'test ! -f go.mod || go build ./... >/dev/null' <base>
   ```

   `<base>` is the parent of the oldest commit being fixed (`--root` when that is the first commit). Resolve a conflict
   so the replayed commit keeps its own intent on top of the corrected one; regenerate generated files with
   `task generate` instead of merging them by hand.
3. Prove the fold: `git diff $PRE HEAD` prints nothing, `git log --format=%s | grep -c '^fixup!'` is 0, and every
   commit is still signed (`git log --format='%h %G?'` shows `G`). When web files moved, build the web app at each
   rewritten commit too (`cd web && npm run build`).

Never rewrite a commit that is pushed, and never `git stash` (a hook refuses it): commit, make a fixup or use a
worktree.

## Ask the owner first

Pushing anything, opening or merging a pull request, moving `main`, and cutting a release (the releasing skill). The
`push-guard` plugin turns every `git push` and `gh pr create/ready/merge` into a prompt; never work around it.

## What you can use

The development environment of `docs/DEVELOPMENT.md`: `task dev` (database, service, web app at port 5173) and `task db:up` for the database the Go tests use.

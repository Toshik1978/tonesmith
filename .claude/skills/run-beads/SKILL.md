---
name: run-beads
description: Work a list of unrelated beads to closed, autonomously, one reviewed commit per bead (or per group of beads that belong together). Invoke as /run-beads <bead-id> <bead-id> ...
argument-hint: "<bead-id>..."
disable-model-invocation: true
---

# Run a list of beads

The beads are `$ARGUMENTS`. **Goal: close every one of them.**

## Before you start

Read every bead (`br show <id>`) and the code, specs and documents it touches. Ask every question you need answered
**now, in one round**, so the rest runs without stopping. Group the beads that must change together; every other bead
stands alone.

## Executing

- This session drives `superpowers:subagent-driven-development`, which dispatches one implementer subagent, and its
  reviews, per bead or group: the implementer works test-first, and the reviews follow. It keeps this session's
  context small.
- After each bead: the focused tests of what changed (the quality-gate skill has the table). Before the last commit is
  called done: the full gate of the quality-gate skill on the tip, once, not after every bead.
- File any new bug or gap you find as a bead (`br create`) and do it **at the end**, after the listed ones, unless it
  blocks one of them.

## Commits

**At most one commit per bead.** A group may share one commit; no bead spans two.

- Commit after the review passes. Review fixes go into the same commit (amend it while it is still unpushed), never a
  follow-up commit.
- The bead's closing rides in the same commit: `br close <id>`, then `br sync --flush-only`, then stage `.beads/` with
  the code (a hook reminds you to flush first).
- Messages follow Conventional Commits (`CONTRIBUTING.md`); the commit-msg hook refuses the rest.
- This replaces any per-task commit cadence of the sub-skill.

## Ask the owner first

Pushing, opening or merging a pull request, and moving `main`. The `push-guard` plugin makes each `git push` a prompt.

## What you can use

The development environment of `docs/DEVELOPMENT.md`: `task dev`, `task db:up`.

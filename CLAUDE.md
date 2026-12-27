# ToneSmith: guide for coding agents

This file carries what is easy to miss: what no single hook, rule or check covers, and a few rules that a hook only
backs up. The constitution outranks it: where they disagree, `.specify/memory/constitution.md` wins and this file is
corrected.

## Where the truth lives

- `.specify/memory/constitution.md`: the principles. `specs/`: what each feature must do. `docs/`: how the system
  works and is run (`docs/ARCHITECTURE.md` says where things live). `CONTRIBUTING.md`: commands, commit conventions,
  the hooks. `docs/ROADMAP.md`: what is next.
- `docs/DESIGN.md`: how the web app looks and behaves. Read it before any UI work, and make new pages match it.
- Work is tracked in beads: `br ready`, `br show ID`. The data is `.beads/issues.jsonl`.
- When a change alters what a spec or a doc says, update that spec or doc in the same commit. Code that a spec or doc
  contradicts is a defect.

## How to work

- **Do not overcomplicate** (constitution, principle VIII). Choose the leanest approach that meets the requirement. Judge
  each corner case before handling it: who hits it in real use, how often, at what cost. No early optimization, and no
  fix or test for a problem that never happens in real life; a review finding of that kind is noted, not fixed.
- A new feature starts with `superpowers:brainstorming`, never with `/speckit-specify` directly. A project then goes
  through Spec Kit, a small change does not: see "Starting a feature" in `CONTRIBUTING.md`.
- Test-first (constitution, principle I): write the test, see it fail for the expected reason, then write the code.
  A bug fix starts with a test that fails without it.
- Builds, the full checks and code generation run through `Taskfile.yml`; never call those tools by hand where a task
  exists. The focused commands for one package or file are in `.claude/rules/` and the `quality-gate` skill.
- Run the focused tests of what you changed after each piece of work. The full gate (`task check`, minutes long) runs
  once at the end of a feature, not after each change: see the `quality-gate` skill.
- Make routine judgment calls and say what you chose; ask only when the readings lead to materially different work.

## Commits and publishing

- Conventional Commits, small and focused, on a branch, never on `main`. No attribution lines (no `Co-Authored-By`).
- Commits are signed when the checkout's Git configuration says so (`git config commit.gpgsign`); in this checkout it
  does. Then never build a commit with `git commit-tree` without `-S`; after any history rewrite, check
  `git log --format='%h %G?'` and expect `G` on every line.
- Never push, open or merge a pull request, tag or publish without asking first, even when a tool would allow it.
- Content is public-safe: made-up names and data, addresses on `example.com`, no secret, no real person, no other
  project named as a template.

## What is already set up

- `.claude/settings.json` enables a plugin that asks before any push or pull request and refuses a force push, and
  wires the three hooks of `.claude/hooks/` (no `git stash`, flush beads before staging `.beads/`, migrations are
  append-only once a `v*` tag exists, and corrected in place before). The hooks and the plugin need `jq` (`.mise.toml`);
  without it each hook reports a hook error that its guard is off. A hook that refuses is right: fix the cause, do not
  route around it.
- `.claude/rules/` holds the rules for Go, web, migrations and tests; Claude Code loads each when you read a matching
  file.
- `.claude/skills/` holds the procedures of this repository and the Spec Kit commands (`/speckit-*`); list the
  directory to see them. The `quality-gate` skill says which tests to run when.

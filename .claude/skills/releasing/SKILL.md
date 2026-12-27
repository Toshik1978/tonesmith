---
name: releasing
description: Cut a release of ToneSmith - the checks before the tag, the version git-cliff derives from the commits, the changelog, the tag, watching the release workflow and retrying it when it fails. Use when asked to cut, tag or publish a release.
---

# Releasing

A release is a `vX.Y.Z` tag on a commit whose `CHANGELOG.md` has the section of that version. Pushing the tag starts
`.github/workflows/release.yml`; nothing else publishes. The human steps, the workflow and its failure modes are in
`docs/RELEASING.md`; this is the order to do them in and what to watch for.

**Every outward step is the owner's call, and you ask for it yourself.** Stop and ask the owner, in so many words,
before you create the tag and again before you push it, and wait for a yes each time; also before deleting a remote
tag, which the owner does. The `push-guard` plugin (`.claude/settings.json`), when it is installed, turns every
`git push` into a permission prompt even in bypass mode. That prompt is a backstop, not the ask: do not treat it as the
owner's consent, and do not count on it being there.

## 1. Before the tag

The workflow does not repeat CI: it runs no test, builds the image, smoke-tests it and publishes.
What decides whether the release is good happens here.

- **The commit passed CI** (`.github/workflows/ci.yml`, every job of it). CI runs on pull requests and on pushes to
  `main`, so tag a commit of `main` and wait for its run to succeed first: the workflow's `CI passed` job
  (`scripts/require-ci.sh`) refuses a commit without any successful run. It does not look at the branch: a successful
  run of a pull request on the same commit passes it too, so check yourself that the run on `main` succeeded.
- **The tree is clean** - check `git status` itself. A dirty tree builds as `<describe>-dirty`
  (`VERSION` in `Taskfile.yml` is `git describe --tags --always --dirty`).
- **The full gate passes** on that commit: the quality-gate skill. Add `task sonar`, `task cover:floors` on
  its reports, and `task audit`, before the commit is pushed: a finding in CI costs a whole run.
- **`task release:snapshot` passes**: the release image for `linux/amd64` and `linux/arm64`, into `dist/`, publishing
  nothing. It needs the containerd image store or a `docker-container` builder (`docker buildx create --use`).

## 2. The version

Do not invent it: git-cliff derives it from the Conventional Commits since the last tag (`.cliff.toml`, `[bump]`).

```bash
git-cliff --bumped-version     # e.g. v0.2.0; v0.1.0 when the repository has no tag yet (initial_tag)
```

Before 1.0.0 a `feat` or a breaking change bumps the minor version and a `fix` the patch. The owner approves the
version; a different one (a prerelease `-rc.N`, or a major for reasons the commits cannot show) is the owner's decision,
written into the heading of the new section by hand.

## 3. The changelog

```bash
task changelog                 # scripts/changelog.sh: prepends ## [X.Y.Z] - YYYY-MM-DD to CHANGELOG.md
scripts/release-notes.sh vX.Y.Z   # prints exactly what the GitHub release will show; exits 1 without a section or a summary
```

`task changelog` may run any number of times: it drops the sections of versions that have no tag yet before it writes
the new one, and leaves the file alone when there is nothing to release. It keeps the summary of the section it writes again.

**Write the summary yourself, every time**, between the heading and the list of commits: a paragraph on what the release
brings to the people who use it, then `### Highlights` (or `### Notable fixes`), and what an operator must do to
upgrade. Take the facts from the docs and the commits, in plain words, each paragraph on one line. Show the owner the notes before you ask for the
tag. Leave the list of commits as git-cliff wrote it: each entry is the subject of the commit it links. Keep the heading form `## [X.Y.Z] - YYYY-MM-DD`: the workflow's first step looks for it
and refuses a tag without a section, before anything is built.

Commit it as `chore(release): X.Y.Z` (git-cliff skips that scope, so the release commit never lists itself), and get it
onto `main` the way every change gets there - the owner integrates.

## 4. Tag and push

Tag the commit on `main` that holds the section, then push the tag. Two separate asks:

1. **Stop and ask before tagging.** Name the version, the commit (short SHA and subject) and the gate results, and
   wait for the owner's yes. Then:

   ```bash
   git tag -m vX.Y.Z vX.Y.Z <commit>
   ```

2. **Stop and ask again before pushing.** Say that the push starts the release workflow, which publishes the image and
   the GitHub release, and wait for a yes. Then:

   ```bash
   git push origin vX.Y.Z
   ```

Give the tag a message. With `tag.gpgsign` on, a bare `git tag vX.Y.Z` opens an editor for the message and fails in a
session without one; `-m` works either way, signed or not.

## 5. Watch the workflow

What the workflow does, step by step, is in `docs/RELEASING.md`, "What the workflow does". Follow it from the session:

```bash
gh run list --workflow release.yml --limit 3
gh run watch <run-id> --exit-status
```

Afterwards check what was published:

```bash
gh release view vX.Y.Z
gh attestation verify oci://ghcr.io/toshik1978/tonesmith:X.Y.Z --owner toshik1978   # public repository only
```

## 6. When it fails

`docs/RELEASING.md`, "When the workflow fails", says what to do for each step that can fail. From the session: read the
failed step first (`gh run view <run-id> --log-failed`), and rerun failed jobs with `gh run rerun <run-id> --failed`.
When the tag has to move to a fix, delete it locally (`git tag -d vX.Y.Z`) and ask the owner to delete the remote tag,
which the owner does; then tag and push again with both asks of step 4. Never move a tag whose image is published.

The first release needs a few settings that only exist on GitHub (package visibility, attestations, private
vulnerability reports): `docs/RELEASING.md`, "The first release".

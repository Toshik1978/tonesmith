# Releasing

How a maintainer publishes a version. A release is a tag: pushing it starts `.github/workflows/release.yml`, which
builds and publishes the container image and creates the GitHub release. How to run a released image is in
[Deployment](DEPLOYMENT.md).

## Steps

1. The commit to release has passed CI: push it to a branch and wait for CI to finish. The release workflow refuses a
   tag on a commit without a successful CI run (see below), but does not repeat CI, and the build of the image runs no
   test and no check that the generated code is current. `task check` and `task release:snapshot` should pass on it too.
   `task release:snapshot` builds the image for both platforms without publishing anything. It
   needs a Docker with the containerd image store, or a `docker-container` builder
   (`docker buildx create --use`).
2. `task changelog` prepends the section of the next version, worked out from the Conventional Commits since the last
   tag: its heading and the list of the commits, each with a link. Tests, chores and dependency updates are left out.
   Write the summary between the heading and the list: a paragraph that says what the release brings to the people who
   use it, then `### Highlights` or `### Notable fixes`, and what an operator must do to upgrade, if anything. Running
   the task again keeps the summary. Keep each paragraph on one line: GitHub shows a line break in a release as one. `scripts/release-notes.sh vX.Y.Z` prints the notes and refuses a section without a
   summary. Review the section and commit it.
3. Tag the commit that holds that section: `git tag -m vX.Y.Z vX.Y.Z`, with the version of the new section. The tag
   needs a message: with `tag.gpgsign` on, a bare `git tag vX.Y.Z` opens an editor for one.
4. Push the tag: `git push origin vX.Y.Z`.

If the tag was pushed before CI had passed, or on a commit whose CI run was cancelled by a newer push to its branch, the
workflow fails in its `CI passed` job. Wait for CI (re-run a cancelled run on the Actions page), then run the workflow
again (re-run it on the Actions page, or delete the tag and push it again).

## The tag

The workflow starts for a tag that begins with `v`. The first step of the `Image` job then refuses a tag that is not a
version: it must be `v`, three numbers with dots and, for a prerelease, a hyphen and a suffix, as in `v1.2.3` or
`v1.2.3-rc.1`. The same step refuses a tag whose version has no section in `CHANGELOG.md`, or one that is
empty or has no summary above its commits: the heading of the section must be
`## [1.2.3]` and the notes below it are what the GitHub release shows. The step reads `CHANGELOG.md` as the tagged commit
has it, so a section that is committed after the tag is made does not count.

`task changelog` works out a plain `X.Y.Z`. For a prerelease, change the version in the heading of the new section to
the prerelease version (`## [1.2.3-rc.1]`) before you commit it. After a prerelease tag, `task changelog` continues the
prerelease line (`1.2.3-rc.2`); change the heading to the final version when you release it. Nothing in the workflow
depends on this; it is what git-cliff does with the tags of this repository.

## What the workflow does

In this order, in three jobs (`CI passed`, `Image` and `GitHub release`), each starting only when the one before it
has succeeded:

1. The `CI passed` job asks GitHub (`scripts/require-ci.sh`, with the read-only `actions: read` permission) for a
   successful run of `.github/workflows/ci.yml` on the tagged commit, and fails without one: the commit was never pushed
   to `main` (CI runs on pushes to `main` and on pull requests; for a commit that changes only documents, such as the
   changelog, it skips the tests of the code, which passed on an earlier commit), or its CI has failed, is still running or was cancelled by a newer push. Nothing has been built yet.
2. The `Image` job checks the tag against `CHANGELOG.md`, as above. Nothing has been built yet.
3. It builds the image for `linux/amd64` into the local Docker. The build runs no test: CI ran them on the commit.
4. It smoke-tests that image with `scripts/smoke-image.sh` against a PostgreSQL service container: the image must run as
   a non-root user, hold no shell, report ready and be reported healthy by its `HEALTHCHECK`.
5. It logs in to `ghcr.io` with the token of the workflow.
6. It names the image `ghcr.io/` and the repository in lower case, and tags it with the version without the `v`
   (`1.2.3`). It adds `latest` for a release, and never for a prerelease.
7. It builds the image again for `linux/amd64` and `linux/arm64`, which reuses the layers of step 3, and pushes it. This
   is the first step that publishes anything.
8. When the repository is public, it attests the build provenance of the pushed image, which `gh attestation verify`
   checks (see [What you need](DEPLOYMENT.md#what-you-need)). In a private repository it skips this step.
9. The last job starts only when the `Image` job has succeeded. It creates the GitHub release for the tag, with the section
   of `CHANGELOG.md` and the command that pulls the image as its notes, and marks it a prerelease when the tag has a hyphen.

`latest` follows the order of publishing and not the order of versions: a fix tagged on an older line, such as `1.2.4`
after `1.3.0`, moves `latest` back to the older line. A tag with a hyphen is a prerelease and leaves `latest` where it
is. Two pushes of one tag do not publish at the same time, and a release that has started is not cancelled.

## When the workflow fails

Look at the step that failed in the Actions tab.

- **Before step 7**: nothing is published. If the cause is in the commit, such as a missing section of the changelog or a
  test of the build, fix it in a new commit, delete the tag (`git tag -d vX.Y.Z` and `git push origin :vX.Y.Z`) and tag
  the new commit. If it is outside the commit, such as the runner or the network, run the failed jobs again from the
  Actions tab.
- **From step 7 on**: the image may already be in the registry under its version, and there is no GitHub release. Run the
  failed jobs again. GitHub runs a job as a whole, so a failed attestation repeats the build and the push of the `Image`
  job, and a failed release job repeats only itself. Do not move a tag whose image has been published: fix forward with a
  new version.

## The first release

What the workflow needs to be there already is little, and some of it can only be seen on GitHub.

- **A version.** With no tag in the repository, `task changelog` starts at `0.1.0` (`initial_tag` in `.cliff.toml`).
  Rename the heading if the first release is another version.
- **The image.** Nothing has to be created before the first push: step 7 creates the package
  `ghcr.io/<owner>/<repository>`, and the Dockerfile labels the image with its source repository
  (`org.opencontainers.image.source`). The workflow has no secret of its own; it asks for the permissions it uses
  (`actions: read` for the `CI passed` job, `packages`, `attestations`, `id-token`, and `contents: write` for the
  release job).
- **Package visibility. Only on GitHub.** The package of a private repository is private: the machine that runs the image signs
  in to `ghcr.io` with a token that may read packages. When the repository is public, check in the settings of the package
  that it is public too, or [Deployment](DEPLOYMENT.md#what-you-need) tells operators to pull an image that they cannot
  pull without signing in. Check there too that the repository may publish to it in the releases that follow.
- **The attestation. Only on GitHub.** GitHub offers attestations for a private repository only on Enterprise Cloud, so
  the workflow skips the step while the repository is private. Verify the first release after it is public with
  `gh attestation verify`.
- **Private vulnerability reports. Only on GitHub.** [SECURITY.md](../SECURITY.md) asks reporters to use a private
  vulnerability report, which exists only when it is turned on in the settings of the repository (Code security).
  Turn it on before the repository is public.
- **The badges gist. Only on GitHub.** Nothing to do for a release, but the badges of `README.md` need the repository
  secrets `GIST_ID` (the id of the gist in the badge addresses of `README.md`, which holds `go-tests.json`,
  `go-coverage.json`, `web-tests.json` and `web-coverage.json`) and `GIST_SECRET_TOKEN` (a token that may write gists),
  which the owner sets in the settings of the repository (Secrets and variables, Actions). The `badges` job of `.github/workflows/ci.yml` writes the numbers of
  the coverage job to the gist on every push to `main`, and until it has run the badges show "pending". Without both
  secrets the job skips its steps with a notice and CI does not fail. The badges need no branch and no write access of
  the workflow token.
- **The SonarQube secrets. Only on GitHub.** The `sonar` job of `.github/workflows/ci.yml` analyses every push to `main`
  on the SonarQube instance and fails when its quality gate is red. It needs the repository secrets `SONAR_HOST_URL` (the
  address of the instance) and `SONAR_TOKEN` (an analysis token of the project `ToneSmith`); without them the job
  fails, and with it the CI run of `main`. [Development](DEVELOPMENT.md#sonarqube) says what is analysed.

A later release needs none of this: the package, the branch and the settings are there.

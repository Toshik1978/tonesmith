#!/usr/bin/env bash
# Verifies .cliff.toml, the seeded CHANGELOG.md and the `changelog` Taskfile target against a
# throwaway git repository with Conventional Commits, so the real history and CHANGELOG.md are
# never touched. Run from anywhere: scripts/test-changelog.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# expect_success NAME CMD... runs CMD quietly and reports.
expect_success() {
	local name="$1"; shift
	if out="$("$@" 2>&1)"; then pass "$name"; else fail "$name"; printf '%s\n' "$out"; fi
}
# expect_line NAME REGEX: CHANGELOG.md has a line matching the extended regular expression.
expect_line() {
	if grep -Eq "$2" CHANGELOG.md; then pass "$1"; else fail "$1"; fi
}
# expect_no_line NAME REGEX: CHANGELOG.md has no line matching the extended regular expression.
expect_no_line() {
	if grep -Eq "$2" CHANGELOG.md; then fail "$1"; else pass "$1"; fi
}
# expect_count NAME REGEX N: CHANGELOG.md has exactly N lines matching the regular expression.
expect_count() {
	local got
	got="$(grep -Ec "$2" CHANGELOG.md || true)"
	if [[ "$got" == "$3" ]]; then pass "$1"; else fail "$1 (want $3, got $got)"; fi
}
# expect_order NAME REGEX...: the first match of each regular expression comes after the previous one.
expect_order() {
	local name="$1"; shift
	local previous=0 line ok=1 regex
	for regex in "$@"; do
		line="$(grep -En "$regex" CHANGELOG.md | head -n 1 | cut -d: -f1 || true)"
		if [[ -z "$line" || "$line" -le "$previous" ]]; then ok=0; break; fi
		previous="$line"
	done
	if ((ok)); then pass "$name"; else fail "$name"; fi
}

commit() { git -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false commit --quiet --allow-empty -m "$1"; }
tag() { git -c user.name=test -c user.email=test@example.com -c tag.gpgsign=false -c tag.forceSignAnnotate=false tag "$1"; }
# release VERSION: what a maintainer does after `task changelog`: commit the changelog and tag it.
release() {
	git add CHANGELOG.md
	commit "chore(release): $1"
	tag "v$1"
}

cd "$repo"
# A scratch repository with the files under test, the seeded CHANGELOG.md and some history.
mkdir "$work/scripts"
cp Taskfile.yml .cliff.toml CHANGELOG.md "$work/"
cp scripts/changelog.sh "$work/scripts/"
cd "$work"
git init --quiet
# The sections of the releases so far stay out: the scratch repository has none of their tags.
sed -i.bak '/^## \[/,$d' CHANGELOG.md && rm CHANGELOG.md.bak
printf '%s\n' "$(cat CHANGELOG.md)" >CHANGELOG.md
cp CHANGELOG.md "$work/seed.md"
# git-cliff dates a section in UTC.
today="$(date -u +%F)"

git add -A
commit "chore: bootstrap repository"
commit "feat: add login"
commit "feat(auth): add password reset"
commit "fix(auth): reject an empty password"
commit $'perf: cache the session lookup\n\nSessions are read on every request.'
commit "refactor: split the session store"
commit "docs: describe the setup link"
commit "build: add the Dockerfile"
commit "build(deps): bump the router"
commit "build(deps-dev): bump the linter"
commit "ci(deps): bump the checkout action"
commit "ci: run the checks on every push"
commit "test: cover the session store"
commit "chore(spec): platform and accounts"
commit "chore(release): 0.0.0"
commit "not a conventional commit"

# First release: no tags yet, so the first minor version is 0.1.0.
expect_success "task changelog writes the first section" task changelog
expect_count "one changelog title" '^# Changelog$' 1
expect_count "the first release is 0.1.0 dated today" "^## \\[0\\.1\\.0\\] - ${today}\$" 1
expect_count "exactly one release section" '^## \[' 1
expect_order "features come first, then fixes, then the rest" '^### Features$' '^### Bug Fixes$' '^### Others$'
expect_count "there are three groups" '^### ' 3
# Every entry links its commit and shows the subject as it was written.
link='\[[0-9a-f]{7}\]\(https://github\.com/Toshik1978/tonesmith/commit/[0-9a-f]{40}\)'
expect_line "feat commit is listed with a link to it" "^- $link feat: add login\$"
expect_line "a scope is shown" "^- $link feat\\(auth\\): add password reset\$"
expect_line "fix commit is listed" "^- $link fix\\(auth\\): reject an empty password\$"
expect_line "the body of a commit stays out" "^- $link perf: cache the session lookup\$"
expect_no_line "no line of a body is shown" 'Sessions are read'
login="$(git log --format=%H --grep='^feat: add login$')"
expect_line "the link names the commit" "^- \\[${login:0:7}\\]\\(https://github\\.com/Toshik1978/tonesmith/commit/$login\\) feat: add login\$"
expect_no_line "tests are skipped" 'cover the session store'
expect_no_line "chores are skipped" 'bootstrap repository'
expect_no_line "chore(spec) commits are skipped" 'platform and accounts'
expect_no_line "chore(release) commits are skipped" '0\.0\.0'
expect_no_line "unconventional commits are skipped" 'not a conventional'
expect_no_line "dependency updates are skipped" '[Bb]ump the (router|linter|checkout action)'
expect_line "other build commits are listed" "^- $link build: add the Dockerfile\$"
expect_line "other ci commits are listed" "^- $link ci: run the checks on every push\$"
# The seed is exactly the header that .cliff.toml produces, so no second header is added.
if head -n "$(wc -l <"$work/seed.md")" CHANGELOG.md | cmp -s - "$work/seed.md"; then pass "the seed header is kept as it is"; else fail "the seed header is kept as it is"; fi
cp CHANGELOG.md "$work/first.md"
expect_success "task changelog is idempotent" task changelog
if cmp -s CHANGELOG.md "$work/first.md"; then pass "a second run leaves the file unchanged"; else fail "a second run leaves the file unchanged"; fi

# The summary is written by hand below the heading; generating the section again keeps it.
awk '{ print } /^## \[0\.1\.0\]/ { print "\nThe first release.\n\n### Highlights\n\n- **Sign in.** With a password." }' "$work/first.md" >CHANGELOG.md
cp CHANGELOG.md "$work/summary.md"
expect_success "task changelog with a summary" task changelog
if cmp -s CHANGELOG.md "$work/summary.md"; then pass "a second run keeps the summary"; else fail "a second run keeps the summary"; diff "$work/summary.md" CHANGELOG.md || true; fi

# Nothing new since the release: the file stays as it is.
release 0.1.0
cp CHANGELOG.md "$work/released.md"
expect_success "task changelog without new commits succeeds" task changelog
if cmp -s CHANGELOG.md "$work/released.md"; then pass "no new commits leave the file unchanged"; else fail "no new commits leave the file unchanged"; fi

# Only skipped commits since the release: still nothing to add.
commit "chore(spec): clarify the scope"
expect_success "task changelog with only skipped commits succeeds" task changelog
if cmp -s CHANGELOG.md "$work/released.md"; then pass "skipped commits leave the file unchanged"; else fail "skipped commits leave the file unchanged"; fi

# A fix bumps the patch version and the new section goes on top of the old one.
commit "fix: close the session on logout"
expect_success "task changelog after a fix" task changelog
expect_count "the fix release is 0.1.1" "^## \\[0\\.1\\.1\\] - ${today}\$" 1
expect_count "the earlier section is kept" '^## \[0\.1\.0\] - ' 1
expect_order "the newest section comes first" '^## \[0\.1\.1\]' '^## \[0\.1\.0\]'
expect_count "still one changelog title" '^# Changelog$' 1

# A feature before tagging replaces the untagged 0.1.1 section with a minor bump, and takes its summary along.
awk '{ print } /^## \[0\.1\.1\]/ { print "\nSigning out works again." }' CHANGELOG.md >"$work/fix.md"
cp "$work/fix.md" CHANGELOG.md
commit "feat: add the account page"
expect_success "task changelog after a feature" task changelog
expect_count "the feature release is 0.2.0" "^## \\[0\\.2\\.0\\] - ${today}\$" 1
expect_no_line "the stale untagged section is replaced" '^## \[0\.1\.1\]'
expect_line "the replaced section lists the fix too" "^- $link fix: close the session on logout\$"
expect_order "the summary moves to the new version" '^## \[0\.2\.0\]' '^Signing out works again\.$' '^### Features$' '^## \[0\.1\.0\]' '^The first release\.$'
expect_count "the summary is there once" '^Signing out works again\.$' 1
expect_count "the tagged section is kept" '^## \[0\.1\.0\] - ' 1
expect_count "two release sections" '^## \[' 2
release 0.2.0

# Before 1.0.0 a breaking change bumps the minor version, never the major one.
commit "feat!: replace the session cookie format"
commit "chore!: drop the old settings"
expect_success "task changelog after a breaking change" task changelog
expect_count "a breaking change before 1.0.0 is 0.3.0" "^## \\[0\\.3\\.0\\] - ${today}\$" 1
expect_no_line "no 1.0.0 section" '^## \[1\.'
expect_line "a breaking change is flagged" "^- $link \\*\\*BREAKING\\*\\* feat!: replace the session cookie format\$"
expect_line "a breaking change is listed whatever its type" "^- $link \\*\\*BREAKING\\*\\* chore!: drop the old settings\$"
expect_count "three release sections" '^## \[' 3
if awk 'prev == "" && $0 == "" { found = 1 } { prev = $0 } END { exit found }' CHANGELOG.md; then pass "no blank line is doubled"; else fail "no blank line is doubled"; fi
expect_order "sections are newest first" '^## \[0\.3\.0\]' '^## \[0\.2\.0\]' '^## \[0\.1\.0\]'

# A failing git-cliff must fail the task with its message on stderr and leave CHANGELOG.md as it was,
# even though an untagged section (0.3.0 above) is about to be replaced.
cp CHANGELOG.md "$work/before-failure.md"
cp .cliff.toml "$work/cliff.good.toml"
printf 'this is [not valid toml\n' >.cliff.toml
if task changelog >"$work/stdout" 2>"$work/stderr"; then fail "a broken .cliff.toml fails the task"; else pass "a broken .cliff.toml fails the task"; fi
if grep -q 'cliff' "$work/stderr"; then pass "git-cliff's message reaches stderr"; else fail "git-cliff's message reaches stderr"; cat "$work/stderr"; fi
if cmp -s CHANGELOG.md "$work/before-failure.md"; then pass "a broken .cliff.toml leaves the file unchanged"; else fail "a broken .cliff.toml leaves the file unchanged"; fi
cp "$work/cliff.good.toml" .cliff.toml

# git-cliff that works for the version check but fails when prepending: the section that is about to
# be replaced must not be lost.
mkdir "$work/shim"
real_cliff="$(command -v git-cliff)"
cat >"$work/shim/git-cliff" <<SHIM
#!/usr/bin/env bash
for arg in "\$@"; do
	if [[ "\$arg" == --prepend ]]; then echo "git-cliff: simulated prepend failure" >&2; exit 3; fi
done
exec "$real_cliff" "\$@"
SHIM
chmod +x "$work/shim/git-cliff"
if PATH="$work/shim:$PATH" task changelog >"$work/stdout" 2>"$work/stderr"; then fail "a failing prepend fails the task"; else pass "a failing prepend fails the task"; fi
if grep -q 'simulated prepend failure' "$work/stderr"; then pass "a failing prepend shows git-cliff's message"; else fail "a failing prepend shows git-cliff's message"; cat "$work/stderr"; fi
if cmp -s CHANGELOG.md "$work/before-failure.md"; then pass "a failing prepend leaves the file unchanged"; else fail "a failing prepend leaves the file unchanged"; fi
expect_success "task changelog works again after the failures" task changelog
expect_count "the untagged section is still generated once" '^## \[0\.3\.0\] - ' 1

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all changelog checks passed\n'

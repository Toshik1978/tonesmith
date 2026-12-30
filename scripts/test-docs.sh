#!/usr/bin/env bash
# Verifies README.md, CONTRIBUTING.md, SECURITY.md and the documents of docs/ against the repository's documents and
# configuration, without running anything but `task --list`: that the relative links of all of them resolve to files and
# headings that exist, that README.md and the index docs/README.md link to every document of docs/, that the documents
# have upper-case names and link nowhere into specs/, that every public Taskfile target is documented in CONTRIBUTING.md
# and every `task ...` command the guides show is a public target, that the prerequisites name the Go version of go.mod
# and .mise.toml, the Node major of .mise.toml and every tool `task setup` checks, that the paths the guides name exist,
# that the released image is named as the release workflow names it, and that the files carry nothing a public
# repository must not: an email address outside example.com.
# It reads no Go or TypeScript source. Whether a sentence or a table of the documents still says what the code does (a
# configuration key and its default, a limit, a placeholder, a header, a log message, the packages of internal/) is for
# the author and the reviewer: CONTRIBUTING.md says so.
# Hermetic: needs go-task on the PATH.
# Run from anywhere: scripts/test-docs.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo"

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

readme=README.md
contributing=CONTRIBUTING.md
policy=SECURITY.md
index=docs/README.md
configuration=docs/CONFIGURATION.md
deployment=docs/DEPLOYMENT.md
observability=docs/OBSERVABILITY.md
architecture=docs/ARCHITECTURE.md
security=docs/SECURITY.md
api_doc=docs/API.md
roadmap=docs/ROADMAP.md
development=docs/DEVELOPMENT.md
releasing=docs/RELEASING.md
troubleshooting=docs/TROUBLESHOOTING.md
authentication=docs/AUTHENTICATION.md
encryption_keys=docs/ENCRYPTION-KEYS.md
data_export=docs/DATA-EXPORT.md
library=docs/LIBRARY.md
design=docs/DESIGN.md
# topics are all the documents of docs/ except the index: a document added later is one of them, and README.md and the
# index must link to it.
topics=()
while IFS= read -r doc; do topics+=("$doc"); done < <(find docs -maxdepth 1 -type f -name '*.md' ! -name README.md | sort)

for doc in "$readme" "$contributing" "$policy" "$index" "$configuration" "$deployment" "$observability" "$architecture" "$security" "$api_doc" "$roadmap" "$development" "$releasing" "$troubleshooting" "$authentication" "$encryption_keys" "$data_export" "$library" "$design" "${topics[@]}"; do
	if [[ -f "$doc" ]]; then pass "$doc exists"; else fail "$doc exists"; fi
done
if ((failures != 0)); then
	exit 1
fi

# slugs FILE: the anchors GitHub gives the headings of a Markdown file (lower case, spaces to hyphens, other punctuation
# dropped), without the lines of code blocks that look like headings.
slugs() {
	awk '/^```/ { fence = !fence; next } !fence && /^#+ / { sub(/^#+ +/, ""); sub(/ +$/, ""); gsub(/`/, ""); print tolower($0) }' "$1" |
		sed -E 's/ /-/g; s/[^a-z0-9_-]//g'
}

# The relative links of README.md, CONTRIBUTING.md, SECURITY.md and every document of docs/ point to files or
# directories that exist, relative to the file that links, and the anchors of a link to a Markdown file to a heading
# of that file (a link that is only an anchor names a heading of the file itself). An image, written as src="...", is a
# link too.
for doc in "$readme" "$contributing" "$policy" "$index" "${topics[@]}"; do
	while IFS= read -r target; do
		path="${target%%[#?]*}"
		anchor=""
		if [[ "$target" == *'#'* ]]; then anchor="${target#*#}"; anchor="${anchor%%\?*}"; fi
		file="$doc"
		if [[ -n "$path" ]]; then
			file="$(dirname "$doc")/$path"
			if [[ -e "$file" ]]; then pass "$doc links to $path"; else fail "$doc links to $path, which does not exist"; continue; fi
		fi
		[[ -z "$anchor" || "$file" != *.md ]] && continue
		if slugs "$file" | grep -qxF -- "$anchor"; then pass "$doc links to $path#$anchor"; else fail "$doc links to $path#$anchor, which is no heading"; fi
	done < <({ grep -Eo '\]\([^)]+\)' "$doc" | sed -E 's/^\]\(//; s/\)$//'; grep -Eo 'src="[^"]+"' "$doc" | sed -E 's/^src="//; s/"$//'; } | grep -Ev '^[a-z]+:' || true)
done

# The documents stand on their own: none sends its reader to a working file of a specification.
if grep -nE '\]\([^)]*specs/' docs/*.md; then fail "no document links into specs/"; else pass "no document links into specs/"; fi
# One naming rule: a document is an upper-case file.
others="$(find docs -maxdepth 1 -type f -name '*.md' | grep -Ev '/[A-Z][A-Z-]*\.md$' || true)"
if [[ -z "$others" ]]; then pass "every document has an upper-case name"; else fail "every document has an upper-case name: $others"; fi

# README.md links to the index and to every document, and the index links to every document.
if grep -Fq "]($index" "$readme"; then pass "README links to $index"; else fail "README links to $index"; fi
for doc in "${topics[@]}"; do
	if grep -Fq "]($doc" "$readme"; then pass "README links to $doc"; else fail "README links to $doc"; fi
	if grep -Fq "](${doc#docs/}" "$index"; then pass "$index links to ${doc#docs/}"; else fail "$index links to ${doc#docs/}"; fi
done
# ... and the contributor to CONTRIBUTING.md, and whoever finds a vulnerability to SECURITY.md.
if grep -Fq 'CONTRIBUTING.md' "$readme"; then pass "README links to CONTRIBUTING.md"; else fail "README links to CONTRIBUTING.md"; fi
if grep -Fq "]($policy)" "$readme"; then pass "README links to $policy"; else fail "README links to $policy"; fi

# Public targets: the ones `task --list` shows (they have a description; internal targets are not listed). Read from
# its JSON, not its text: Task colors the text when CI is set, even into a pipe, and the escape codes hide the names.
public="$(task --list --json 2>/dev/null | jq -r '.tasks[].name')"
if [[ -z "$public" ]]; then fail "task --list shows the public targets"; else pass "task --list shows the public targets"; fi

# Every public target is documented in CONTRIBUTING.md as `task NAME`.
while IFS= read -r target; do
	[[ "$target" == default ]] && continue
	if grep -Eq "\`task ${target}([ \`]|\$)" "$contributing"; then pass "CONTRIBUTING documents task $target"; else fail "CONTRIBUTING documents task $target"; fi
done <<<"$public"

# Every `task NAME` the files show, in the text or in a code block, is a public target (no invented or internal targets).
for doc in "$readme" "$contributing" "$development" "$releasing" "$troubleshooting" "$authentication" "$encryption_keys" "$data_export" "$design"; do
	while IFS= read -r name; do
		if grep -Fxq -- "$name" <<<"$public"; then pass "$doc shows task $name, which exists"; else fail "$doc shows task $name, which is not a public target"; fi
	done < <(grep -Eo '(^|`)task [a-z][a-z0-9:-]*' "$doc" | sed -E 's/^`?task //' | sort -u || true)
done

# Prerequisites: .mise.toml is the one place that names the versions of the tools. The Go version of go.mod and of the
# Dockerfile, the Node major of the Dockerfile, web/package.json and CONTRIBUTING.md, and the gitleaks hook of
# .pre-commit-config.yaml follow it.
mise=.mise.toml
if [[ -f "$mise" ]]; then pass "$mise exists"; else fail "$mise exists"; fi
# mise_version NAME: the version `NAME = "..."` of the [tools] table of .mise.toml.
mise_version() { sed -nE "s/^\"?$1\"? = \"([^\"]+)\"\$/\1/p" "$mise" 2>/dev/null | head -n 1 || true; }
go_version="$(sed -nE 's/^go ([0-9]+\.[0-9]+).*/\1/p' go.mod)"
mise_go="$(mise_version go)"
dockerfile_go="$(sed -nE 's/^FROM .*golang:([0-9]+\.[0-9]+)-.* AS build$/\1/p' Dockerfile)"
node_major="$(sed -nE 's/^node = "([0-9]+)"$/\1/p' "$mise" 2>/dev/null || true)"
if [[ -n "$mise_go" && "$mise_go" == "$go_version" ]]; then pass "go.mod names the Go version of $mise ($mise_go)"; else fail "go.mod names Go ${go_version:-?}, $mise names ${mise_go:-?}"; fi
if [[ -n "$mise_go" && "$mise_go" == "$dockerfile_go" ]]; then pass "the Dockerfile builds on the Go version of $mise ($mise_go)"; else fail "the Dockerfile builds on Go ${dockerfile_go:-?}, $mise names ${mise_go:-?}"; fi
if [[ -n "$go_version" ]] && grep -Eq "Go ${go_version//./\\.}" "$contributing"; then pass "CONTRIBUTING names Go $go_version"; else fail "CONTRIBUTING names Go ${go_version:-?} (go.mod)"; fi
if [[ "$node_major" =~ ^[0-9]+$ ]]; then pass "$mise names a Node major"; else fail "$mise names a Node major"; fi
if grep -Eq "^FROM .*node:${node_major:-?}-.* AS web\$" Dockerfile; then pass "the Dockerfile builds the web app on Node $node_major"; else fail "the Dockerfile builds the web app on Node ${node_major:-?} ($mise)"; fi
if grep -Fq "\"node\": \">=${node_major:-?}\"" web/package.json; then pass "web/package.json requires Node $node_major"; else fail "web/package.json requires Node ${node_major:-?} ($mise)"; fi
if [[ -n "$node_major" ]] && grep -Eq "Node(\.js)? ${node_major}" "$contributing"; then pass "CONTRIBUTING names Node $node_major"; else fail "CONTRIBUTING names Node ${node_major:-?} ($mise)"; fi
# The tool that is pinned exactly in two places (the gitleaks allowlist syntax depends on its version). sqlc is pinned
# in .mise.toml alone, which the generated files name.
mise_gitleaks="$(mise_version gitleaks)"
hook_gitleaks="$(awk '/repo: https:\/\/github.com\/gitleaks\/gitleaks/ {getline; sub(/^.*rev: v/, ""); print; exit}' .pre-commit-config.yaml 2>/dev/null || true)"
if [[ -n "$mise_gitleaks" && "$mise_gitleaks" == "$hook_gitleaks" ]]; then pass ".pre-commit-config.yaml uses the gitleaks of $mise ($mise_gitleaks)"; else fail ".pre-commit-config.yaml uses gitleaks ${hook_gitleaks:-?}, $mise names ${mise_gitleaks:-?}"; fi

# Prerequisites: every tool `task setup` verifies is named (the list is the `for tool in ...` line of the tools target).
tools="$(sed -nE 's/^[[:space:]]*for tool in (.*); do$/\1/p' Taskfile.yml | head -n 1)"
if [[ -z "$tools" ]]; then fail "Taskfile.yml lists the tools task setup verifies"; fi
for tool in $tools; do
	if grep -Fq -- "$tool" "$contributing"; then pass "CONTRIBUTING names the tool $tool"; else fail "CONTRIBUTING names the tool $tool"; fi
	# npm comes with Node; every other tool is installed by mise, so it has an entry in .mise.toml (a registry short
	# name, or a full backend name that ends in the tool).
	[[ "$tool" == npm ]] && continue
	entry="$tool"
	[[ "$tool" == br ]] && entry=beads # the repository of the issue tracker is named beads, its command br
	if grep -Eq "^\"?([a-z]+:)?([A-Za-z0-9._-]+/)?${entry}\"? = " "$mise" 2>/dev/null; then pass "$mise has an entry for the tool $tool"; else fail "$mise has no entry for the tool $tool"; fi
done
# Docker with Compose and go-task, which setup does not check, are prerequisites too.
for need in "Docker" "Compose" "go-task"; do
	if grep -Fq -- "$need" "$contributing"; then pass "CONTRIBUTING names $need"; else fail "CONTRIBUTING names $need"; fi
done

# The race detector of the Go tests needs cgo, so a C compiler is a prerequisite; README tells the reader to run
# `mise install` before `task setup`, because go-task itself comes from .mise.toml.
if grep -Eqi 'C compiler' "$contributing"; then pass "CONTRIBUTING names the C compiler the race detector needs"; else fail "CONTRIBUTING names the C compiler the race detector needs"; fi
quick_start="$(sed -n '/^## Quick start for development/,/^## /p' "$readme")"
install_line="$(grep -n -E '^mise install( |$)' <<<"$quick_start" | head -n 1 | cut -d: -f1 || true)"
setup_line="$(grep -n -E '^task setup( |$)' <<<"$quick_start" | head -n 1 | cut -d: -f1 || true)"
if [[ -n "$install_line" && -n "$setup_line" ]] && ((install_line < setup_line)); then pass "README quick start runs mise install before task setup"; else fail "README quick start runs mise install before task setup"; fi
if grep -Fq 'mise' <<<"$quick_start" && grep -Fq 'Docker' <<<"$quick_start" && grep -Fq 'C compiler' <<<"$quick_start"; then pass "README quick start names mise, Docker and a C compiler as what you install yourself"; else fail "README quick start names mise, Docker and a C compiler as what you install yourself"; fi

# The commit conventions and the test-first expectation are stated.
if grep -Fq 'Conventional Commits' "$contributing"; then pass "CONTRIBUTING states the commit conventions"; else fail "CONTRIBUTING states the commit conventions"; fi
if grep -Eqi 'test-first' "$contributing" && grep -Eqi 'failing test' "$contributing"; then pass "CONTRIBUTING states the test-first expectation"; else fail "CONTRIBUTING states the test-first expectation"; fi

# CI has an end-to-end job that `task check` does not run, so the guide must not call `task check` everything CI
# checks, and must say that CI also runs the end-to-end tests (`task test:e2e`).
if grep -Fq 'scripts/e2e.sh' .github/workflows/ci.yml; then
	if grep -Eqi 'everything CI checks|the one command that tells you' "$contributing"; then fail "CONTRIBUTING claims task check covers all of CI, which also runs the end-to-end tests"; else pass "CONTRIBUTING does not claim task check covers all of CI"; fi
	if grep -Eq 'CI .*`task test:e2e`|`task test:e2e`.* CI' "$contributing"; then pass "CONTRIBUTING says CI also runs task test:e2e"; else fail "CONTRIBUTING says CI also runs task test:e2e"; fi
fi

# The released image is named as the release workflow names it: ghcr.io/ and the repository in lowercase (the module
# path of go.mod names the repository), never a placeholder owner.
if grep -Fq 'ghcr.io/${GITHUB_REPOSITORY,,}' .github/workflows/release.yml; then pass "the release workflow names the image after the repository"; else fail "the release workflow names the image ghcr.io/\${GITHUB_REPOSITORY,,}"; fi
repository="$(sed -nE 's#^module github\.com/(.*)$#\1#p' go.mod | tr '[:upper:]' '[:lower:]')"
image="ghcr.io/${repository}"
for doc in "$readme" "$deployment"; do
	if [[ -n "$repository" ]] && grep -Fq "$image:" "$doc"; then pass "$doc names the released image $image"; else fail "$doc names the released image ${image}"; fi
	if grep -Eq 'ghcr\.io/<' "$doc"; then fail "$doc names the image with a placeholder owner"; else pass "$doc names no placeholder image"; fi
done

# The guides name the oldest PostgreSQL that the service accepts, and the installation the one it is developed on.
oldest="$(sed -nE 's/^const minServerMajor = ([0-9]+)$/\1/p' internal/store/version.go)"
for doc in "$deployment" "$troubleshooting"; do
	if [[ -n "$oldest" ]] && grep -Fq "PostgreSQL $oldest or newer" "$doc"; then pass "$doc names PostgreSQL $oldest as the oldest"; else fail "$doc does not name PostgreSQL ${oldest:-?} as the oldest (internal/store/version.go)"; fi
done
for service in postgres; do
	tried="$(grep -oE "image: [a-z/]*$service:[^ ]+" compose.dev.yaml | head -n 1 || true)"
	if [[ -n "$tried" ]] && grep -Fq "$tried" "$deployment"; then pass "$deployment installs the $service of compose.dev.yaml"; else fail "$deployment does not install the $service of compose.dev.yaml (${tried:-?})"; fi
done

# The API: the document names the contract, the form of an error, the correlation header and the check of the generated
# code. It lists no endpoints, which the contract does: one path may stand in an example.
for phrase in "api/openapi.yaml" "application/problem+json" "X-Request-ID" "task generate:check"; do
	if grep -Fq -- "$phrase" "$api_doc"; then pass "$api_doc names $phrase"; else fail "$api_doc names $phrase"; fi
done
paths="$(grep -oE '/api/v1/[a-z/-]+' "$api_doc" | sort -u || true)"
if (($(grep -c . <<<"$paths" || true) <= 1)); then pass "$api_doc lists no endpoints"; else fail "$api_doc lists endpoints: $(tr '\n' ' ' <<<"$paths")"; fi

# flat FILE prints the text of a document on one line, so that a sentence is found whichever way it wraps.
flat() { tr '\n' ' ' <"$1" | tr -s ' '; }

# The policy for reporting a vulnerability: in private, and a link to what the service protects.
if grep -Fq 'private vulnerability report' <<<"$(flat "$policy")"; then pass "$policy asks for a private vulnerability report"; else fail "$policy asks for a private vulnerability report"; fi
if grep -Fq "]($security)" "$policy"; then pass "$policy links to $security"; else fail "$policy links to $security"; fi

# The guides for development, releasing and troubleshooting.

# CONTRIBUTING.md links to the guides and does not repeat the steps of a release.
for doc in "$development" "$releasing"; do
	if grep -Fq "](${doc}" "$contributing"; then pass "CONTRIBUTING links to $doc"; else fail "CONTRIBUTING links to $doc"; fi
done
if sed -n '/^## Releasing/,$p' "$contributing" | grep -Eq '^[0-9]+\. '; then fail "CONTRIBUTING repeats the steps of a release instead of linking to $releasing"; else pass "CONTRIBUTING does not repeat the steps of a release"; fi

# made_by_a_command NAME says whether NAME is a directory that .gitignore lists (node_modules/, coverage/, /bin/ ...),
# which a command makes and a fresh checkout does not have. It reads the file, not git, so that the answer is the same in a
# checkout, in an archive and after `task clean:all`; only an entry that names a directory counts.
made_by_a_command() {
	local entry component
	while IFS= read -r entry; do
		entry="${entry#/}"
		entry="${entry%/}"
		if [[ "$entry" == */* ]]; then
			[[ "$1" == "$entry" || "$1" == "$entry"/* ]] && return 0
		else
			for component in ${1//\// }; do [[ "$component" == "$entry" ]] && return 0; done
		fi
	done < <(grep -E '^[^#!].*/$' .gitignore)

	return 1
}

# Every path of the repository that these guides name in backticks exists: a directory or a file below one of the
# directories of the repository, or a file of the root. A directory that a command makes (made_by_a_command) may be
# missing.
for doc in "$development" "$releasing" "$troubleshooting" "$authentication" "$encryption_keys" "$data_export"; do
	while IFS= read -r named; do
		if [[ -e "$named" ]] || made_by_a_command "$named"; then pass "$doc names $named, which exists or is made by a command"; else fail "$doc names $named, which does not exist"; fi
	done < <(grep -Eo '`((api|cmd|docs|internal|scripts|web|\.github)/[a-z0-9_./-]*[a-z0-9_]|[A-Za-z][A-Za-z0-9_-]*\.(md|yml|yaml|toml|sh)|\.[a-z][a-z.-]*\.(toml|yml|yaml)|\.env\.example)`' "$doc" | tr -d '`' | sort -u || true)
done

# README.md shows the four badge files that CI writes to the gist (the filenames come from the workflow), read through
# shields.io with a maxAge, and none from a branch.
while IFS= read -r badge_file; do
	if grep -Eq "https://img\.shields\.io/endpoint\?url=https://gist\.githubusercontent\.com/[A-Za-z0-9-]+/[0-9a-f]+/raw/${badge_file//./\\.}&maxAge=180\)" "$readme"; then pass "$readme shows the badge $badge_file from the gist"; else fail "$readme shows the badge $badge_file from the gist (.github/workflows/ci.yml)"; fi
done < <(sed -nE 's/^ +filename: ([a-z-]+\.json)$/\1/p' .github/workflows/ci.yml)
if grep -Fq 'raw.githubusercontent.com' "$readme"; then fail "$readme reads no badge from a branch"; else pass "$readme reads no badge from a branch"; fi
if grep -Fq 'gist' "$releasing" && ! grep -Fq 'publish-badges' "$releasing" && ! grep -Fq 'badges branch' "$releasing"; then pass "$releasing says the badges are written to a gist, not a branch"; else fail "$releasing says the badges are written to a gist, not a branch"; fi
if grep -Fq 'Only on GitHub' "$releasing"; then pass "$releasing marks what can only be checked on GitHub"; else fail "$releasing marks what can only be checked on GitHub"; fi

# Public-safe: the only email addresses are on example.com.
for doc in "$readme" "$contributing" "$policy" "$index" "${topics[@]}"; do
	others="$(grep -Eo '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}' "$doc" | grep -Eiv '@([a-z0-9-]+\.)*example\.com$' || true)"
	if [[ -z "$others" ]]; then pass "$doc has no email address outside example.com"; else fail "$doc has an email address outside example.com: $others"; fi
done

if ((failures != 0)); then
	printf '\n%d check(s) failed\n' "$failures"
	exit 1
fi
printf '\nall checks passed\n'

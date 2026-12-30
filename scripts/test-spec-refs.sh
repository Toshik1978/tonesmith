#!/usr/bin/env bash
# Verifies the references from the code, the docs and the scripts to the specification (specs/NNN-*). Tests may name
# the requirement they prove, and then the reference names its spec, so it stays unambiguous when a second spec
# arrives: `001/FR-046`, `001/SC-004`, `001/US6`, `001/data-model.md`, `001/contracts/cli.md`. Production code (the
# Go and web sources, the migrations, the Dockerfile, the scripts, the workflows, the docs) names no spec at all: a
# comment there says why in its own words, because a reader of a release has no specs/ to look in. The check fails on
#   - a reference in production code, with or without a spec number,
#   - in a test, a reference without a spec number (`FR-046`, `User Story 6`, `data-model.md`, `specs/001-...`),
#   - in a test, a reference to an id or a document the spec does not have (`001/FR-999`, `001/nothing.md`),
#   - a task id (`T012`) anywhere: every spec numbers its tasks from T001, so an id names no task,
#   - any reference in api/openapi.yaml, which API users read and which links to docs/ instead, and
#   - a link from api/openapi.yaml to a file or a heading of this repository that does not exist.
# It first proves each case on a fixture repository, then checks this repository. Whether a comment still says what
# the spec says is for the author and the reviewer. It does not compare api/openapi.yaml with the contracts of the
# specs: a built feature has api/openapi.yaml as its one description (docs/API.md, "Changing the API").
# Hermetic: needs git. Run from anywhere: scripts/test-spec-refs.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

# The files that may name a spec in any way: the specs themselves, the issue tracker and tool settings, the changelog
# (generated from commit messages), the guide to these very references and this script. The generated server code is left
# out too: it comes from api/openapi.yaml, which is checked itself, and its compressed copy of that description can look
# like a task id by chance.
scope=(':!specs' ':!.beads' ':!.specify' ':!.claude' ':!CHANGELOG.md' ':!CONTRIBUTING.md' ':!scripts/test-spec-refs.sh' ':!internal/httpapi/gen')
task_id='\bT[0-9]{3}\b'

# is_test FILE: the file is a test or what a test is made of, which may name the requirement it proves.
is_test() {
	case "$1" in
	*_test.go | *_test.sh | *.test.ts | *.spec.ts | web/e2e/* | web/src/testing/* | internal/testutil/* | */testdata/* | scripts/test-*) return 0 ;;
	*) return 1 ;;
	esac
}

no_spec='(?<![\w/-])(FR|SC)-[0-9]+[a-z]?\b|(?<![\w/-])US[0-9]+\b|\bUser Stor(y|ies) [0-9]|(?<![\w/.-])(research|data-model|quickstart)\.md\b|(?<![\w/.-])contracts/[\w-]+\.(md|yaml)\b|(?<!\.\./)\bspecs/[0-9]{3}-'
with_spec='(?<![\w/-])[0-9]{3}/((FR|SC)-[0-9]+[a-z]?|US[0-9]+|[\w/-]+\.(md|yaml))'
api_link='https://github\.com/Toshik1978/tonesmith/blob/main/[A-Za-z0-9_./-]+(#[A-Za-z0-9_-]+)?'

# slugs: the GitHub anchors of the headings of a Markdown file (lower case, spaces to hyphens, other punctuation dropped).
slugs() {
	grep -E '^#{1,6} ' "$1" | sed -E 's/^#+ +//; s/ +$//' | tr 'A-Z' 'a-z' | sed -E 's/ /-/g; s/[^a-z0-9_-]//g'
}

# spec_has ROOT NNN/X: the spec numbered NNN in ROOT defines the requirement, success criterion or user story X, or has
# the document X.
spec_has() {
	local root="$1" num="${2%%/*}" what="${2#*/}" dir=""
	for dir in "$root"/specs/"$num"-*/; do
		[[ -d "$dir" ]] || return 1
		case "$what" in
		FR-* | SC-*) grep -Eq "^- \*\*${what}\*\*" "$dir/spec.md" 2>/dev/null ;;
		US*) grep -Eq "^### User Story ${what#US} " "$dir/spec.md" 2>/dev/null ;;
		*) [[ -f "$dir/$what" ]] ;;
		esac
		return
	done
	return 1
}

# check_refs ROOT prints one line per problem in the git work tree ROOT (tracked and untracked files, not ignored ones)
# and nothing when there is none.
check_refs() {
	local root="$1" file lineno text link path anchor
	# References without a spec number, and references that do not resolve. In api/openapi.yaml, and in production code,
	# every reference is one problem.
	while IFS=: read -r file lineno text; do
		if [[ "$file" == api/openapi.yaml ]]; then
			printf '%s:%s: the API description names a spec: %s\n' "$file" "$lineno" "$text"
		elif ! is_test "$file"; then
			printf '%s:%s: production code names a spec: %s\n' "$file" "$lineno" "$text"
		else
			printf '%s:%s: names no spec: %s\n' "$file" "$lineno" "$text"
		fi
	done < <(git -C "$root" grep --untracked -nIPo -e "$no_spec" -- "${scope[@]}" || true)
	while IFS=: read -r file lineno text; do
		if [[ "$file" == api/openapi.yaml ]]; then
			printf '%s:%s: the API description names a spec: %s\n' "$file" "$lineno" "$text"
		elif ! is_test "$file"; then
			printf '%s:%s: production code names a spec: %s\n' "$file" "$lineno" "$text"
		elif ! spec_has "$root" "$text"; then
			printf '%s:%s: does not exist: %s\n' "$file" "$lineno" "$text"
		fi
	done < <(git -C "$root" grep --untracked -nIPo -e "$with_spec" -- "${scope[@]}" || true)
	# Task ids, in every file that may not name a spec in any way.
	while IFS=: read -r file lineno text; do
		printf '%s:%s: names a task, and every spec numbers its tasks from T001: %s\n' "$file" "$lineno" "$text"
	done < <(git -C "$root" grep --untracked -nIPo -e "$task_id" -- "${scope[@]}" || true)
	# The links of the API description to this repository.
	[[ -f "$root/api/openapi.yaml" ]] || return 0
	while IFS=: read -r lineno link; do
		path="${link#https://github.com/Toshik1978/tonesmith/blob/main/}"
		anchor=""
		if [[ "$path" == *'#'* ]]; then
			anchor="${path#*#}"
			path="${path%%#*}"
		fi
		path="${path%.}"
		if [[ ! -f "$root/$path" ]]; then
			printf 'api/openapi.yaml:%s: link target does not exist: %s\n' "$lineno" "${link##*/main/}"
		elif [[ -n "$anchor" ]] && ! slugs "$root/$path" | grep -qxF -- "$anchor"; then
			printf 'api/openapi.yaml:%s: link target does not exist: %s#%s\n' "$lineno" "$path" "$anchor"
		fi
	done < <(grep -noE "$api_link" "$root/api/openapi.yaml" || true)
}

# The cases, each on a fixture: a git repository with one spec, one guide and one file under test.
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/specs/001-first" "$fixture/docs" "$fixture/api" "$fixture/internal/httpapi/gen"
git -C "$fixture" init --quiet
printf '%s\n' '- **FR-001**: x' '### User Story 1 - x' >"$fixture/specs/001-first/spec.md"
printf '%s\n' '# Data model' >"$fixture/specs/001-first/data-model.md"
printf '%s\n' '## Data export' >"$fixture/docs/guide.md"

# expect_refs NAME FILE CONTENT EXPECTED: check_refs reports nothing when EXPECTED is empty, else exactly one problem
# whose line contains EXPECTED.
expect_refs() {
	local name="$1" file="$2" content="$3" expected="$4" out
	rm -f "$fixture/code.go" "$fixture/code_test.go" "$fixture/api/openapi.yaml" "$fixture/internal/httpapi/gen/api.gen.go"
	printf '%s\n' "$content" >"$fixture/$file"
	out="$(check_refs "$fixture")"
	if [[ -z "$expected" ]]; then
		if [[ -z "$out" ]]; then pass "$name"; else fail "$name: expected no problem"; printf '%s\n' "$out"; fi
	elif [[ "$(wc -l <<<"$out")" -eq 1 && "$out" == *"$expected"* ]]; then
		pass "$name"
	else
		fail "$name: expected one problem containing '$expected'"
		printf '%s\n' "$out"
	fi
}

blob=https://github.com/Toshik1978/tonesmith/blob/main
expect_refs 'a test with references that name their spec and exist' code_test.go '// 001/FR-001, 001/US1, 001/data-model.md' ''
expect_refs 'an id without a spec number' code_test.go '// FR-001' 'code_test.go:1: names no spec'
expect_refs 'a user story without a spec number' code_test.go '// User Story 1' 'code_test.go:1: names no spec'
expect_refs 'a document without a spec number' code_test.go '// data-model.md' 'code_test.go:1: names no spec'
expect_refs 'an id the spec does not define' code_test.go '// 001/FR-999' 'does not exist: 001/FR-999'
expect_refs 'a spec that does not exist' code_test.go '// 002/FR-001' 'does not exist: 002/FR-001'
expect_refs 'a document the spec does not have' code_test.go '// 001/nothing.md' 'does not exist: 001/nothing.md'
expect_refs 'a reference in production code' code.go '// 001/FR-001' 'code.go:1: production code names a spec'
expect_refs 'a document in production code' code.go '// see 001/data-model.md' 'code.go:1: production code names a spec'
expect_refs 'an id without a spec number in production code' code.go '// FR-001' 'code.go:1: production code names a spec'
expect_refs 'a comment in production code that names no spec' code.go '// A session ends after 7 days.' ''
expect_refs 'a task id in production code' code.go '// added by T012' 'code.go:1: names a task'
expect_refs 'a task id in a test' code_test.go '// before T012 adds the operation' 'code_test.go:1: names a task'
expect_refs 'what looks like a task id in generated code' internal/httpapi/gen/api.gen.go '"+T012/x="' ''
expect_refs 'a spec named in the API description' api/openapi.yaml 'description: x (001/FR-001)' 'the API description names a spec'
expect_refs 'a link to a heading that exists' api/openapi.yaml "description: x ($blob/docs/guide.md#data-export)" ''
expect_refs 'a link to a heading that does not exist' api/openapi.yaml "description: x ($blob/docs/guide.md#gone)" 'docs/guide.md#gone'

# This repository.
problems="$(check_refs "$repo")"
if [[ -z "$problems" ]]; then pass 'production code names no spec, and a test names it right'; else fail 'production code names no spec, and a test names it right'; printf '%s\n' "$problems"; fi

if ((failures != 0)); then
	printf '\n%d check(s) failed\n' "$failures"
	exit 1
fi
printf '\nall checks passed\n'

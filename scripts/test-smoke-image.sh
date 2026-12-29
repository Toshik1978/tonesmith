#!/usr/bin/env bash
# Verifies the decisions of scripts/smoke-image.sh without a container runtime: docker and curl are replaced by
# stubs that answer like the real tools would for a good image and for each way an image can be wrong, and the
# script must pass on the good one and fail, naming the problem, on every bad one.
# The real proof is `task build:image` followed by scripts/smoke-image.sh.
# Run from anywhere: scripts/test-smoke-image.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
smoke="$repo/scripts/smoke-image.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

mkdir "$work/bin"

# What the docker stub hands out as the licences of a good image.
mkdir -p "$work/files/licenses/go/github.com/jackc/pgx/v5"
touch "$work/files/licenses/"{LICENSE,NOTICE,go/LICENSE,go/github.com/jackc/pgx/v5/LICENSE}
echo '## vue-router' >"$work/files/licenses/web.md"

# The docker stub answers from STUB_* variables and records every call in $STUB_CALLS.
cat >"$work/bin/docker" <<'STUB'
#!/usr/bin/env bash
echo "docker $*" >>"$STUB_CALLS"
case "$1" in
image)
	if [[ "$*" == *'.Config.User'* ]]; then echo "${STUB_USER-65532:65532}"; exit 0; fi
	if [[ "$*" == *'.Config.Entrypoint'* ]]; then echo "${STUB_ENTRYPOINT-[\"/tonesmith\"]}"; exit 0; fi
	if [[ "$*" == *'.Config.Healthcheck'* ]]; then echo "${STUB_HEALTHCHECK-[\"CMD\",\"/tonesmith\",\"healthcheck\"]}"; exit 0; fi
	if [[ "$*" == *'.Config.Cmd'* ]]; then echo "${STUB_CMD-[\"serve\"]}"; exit 0; fi
	exit 0
	;;
run)
	if [[ "$*" == *psql* ]]; then
		[[ "$*" == *CREATE* && "${STUB_PSQL_FAILS:-0}" == 1 ]] && exit 1
		exit 0
	fi
	if [[ "$*" == *--detach* ]]; then echo "container-id"; exit 0; fi
	if [[ "$*" == *'--entrypoint /bin/sh '* && "${STUB_SHELL:-0}" == 1 ]]; then exit 0; fi
	if [[ "$*" == *' version'* ]]; then echo "version: stub"; exit 0; fi
	echo 'docker: Error response from daemon: exec: "x": stat x: no such file or directory' >&2
	exit 127
	;;
inspect)
	if [[ "$*" == *'.State.Health.Status'* ]]; then echo "${STUB_HEALTH-healthy}"; exit 0; fi
	if [[ "${STUB_EXITED:-0}" == 1 ]]; then echo false; else echo true; fi
	exit 0
	;;
top)
	printf 'UID PID\n%s 1\n' "${STUB_PROCESS_UID-65532}"
	exit 0
	;;
logs) echo "stub container log line"; exit 0 ;;
rm) exit 0 ;;
create) echo "licenses-container"; exit 0 ;;
cp) [[ "${STUB_LICENSES:-1}" == 1 ]] && tar -c -C "$STUB_FILES" licenses; exit 0 ;;
esac
exit 0
STUB

# The curl stub reports ready when STUB_READY is 1 and a refused connection otherwise.
cat >"$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
echo "curl $*" >>"$STUB_CALLS"
[[ "${STUB_READY:-1}" == 1 ]] || exit 7
exit 0
STUB
chmod +x "$work/bin/docker" "$work/bin/curl"

# run_smoke NAME... sets $out and $status from one run of the script with the stubs in front of PATH.
run_smoke() {
	: >"$work/calls"
	set +e
	out="$(PATH="$work/bin:$PATH" STUB_CALLS="$work/calls" STUB_FILES="$work/files" SMOKE_READY_TIMEOUT=2 "$smoke" example/tonesmith:test 2>&1)"
	status=$?
	set -e
}

# expect_pass NAME and expect_fail NAME PATTERN run the script under the STUB_* variables of the caller's environment.
expect_pass() {
	run_smoke
	if ((status == 0)); then pass "$1"; else fail "$1"; printf '%s\n' "$out"; fi
}
expect_fail() {
	run_smoke
	if ((status != 0)) && grep -Eq "$2" <<<"$out"; then pass "$1"; else fail "$1 (status $status, wanted /$2/)"; printf '%s\n' "$out"; fi
}

expect_pass "a good image passes"
if grep -q 'docker rm --force' "$work/calls"; then pass "the container is removed at exit"; else fail "the container is removed at exit"; fi
if grep -q 'docker run --detach' "$work/calls" && grep -q -- '--network host' "$work/calls"; then pass "the container joins the host network"; else fail "the container joins the host network"; fi

if grep -q 'CREATE DATABASE tonesmith_smoke_' "$work/calls" && grep -q 'DROP DATABASE IF EXISTS tonesmith_smoke_.* WITH (FORCE)' "$work/calls"; then pass "a database of its own is created and dropped"; else fail "a database of its own is created and dropped"; fi
unset TONESMITH_DB_PORT
expect_pass "the image passes with the default database port"
if grep -q '@127.0.0.1:5434/' "$work/calls"; then pass "the database is expected on port 5434"; else fail "the database is expected on port 5434"; fi
STUB_PSQL_FAILS=1 expect_fail "a database server that cannot be reached fails" 'could not create a database'

STUB_USER="" expect_fail "an image without a user fails" 'run(s)? as root'
STUB_USER="root" expect_fail "an image with the user root fails" 'run(s)? as root'
STUB_USER="0:0" expect_fail "an image with uid 0 fails" 'run(s)? as root'
STUB_USER="nonroot" expect_pass "a named non-root user passes"
STUB_ENTRYPOINT='["/bin/sh"]' expect_fail "an image with another entrypoint fails" 'entrypoint'
STUB_CMD='["migrate"]' expect_fail "an image with another default command fails" 'command'
STUB_HEALTHCHECK='["CMD-SHELL","curl localhost"]' expect_fail "an image with another HEALTHCHECK fails" 'HEALTHCHECK'
STUB_HEALTHCHECK='null' expect_fail "an image without a HEALTHCHECK fails" 'HEALTHCHECK'
STUB_HEALTH=unhealthy expect_fail "a container that is never reported healthy fails" 'not reported healthy within 2 seconds'
STUB_SHELL=1 expect_fail "an image with a shell fails" 'shell'
STUB_LICENSES=0 expect_fail "an image without the licences fails" 'no /licenses/LICENSE'
STUB_READY=0 expect_fail "a service that never becomes ready fails" 'not ready within 2 seconds'
if grep -q 'stub container log line' <<<"$out"; then pass "the container log is shown when it is not ready"; else fail "the container log is shown when it is not ready"; fi
STUB_READY=0 STUB_EXITED=1 expect_fail "a container that exits fails at once" 'exited'
STUB_PROCESS_UID=0 expect_fail "a process running as uid 0 fails" 'uid 0'

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
printf 'all smoke script checks passed\n'

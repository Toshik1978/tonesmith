#!/usr/bin/env bash
# End-to-end tests of the web app (Playwright, web/e2e) against the built service. The script starts the service
# from its binary, which embeds the web app, waits until it is ready, runs the Playwright tests in Chromium and
# stops the service again.
#
#   scripts/e2e.sh [BINARY [PLAYWRIGHT ARGS...]]   BINARY defaults to bin/tonesmith, the one `task build` produces
#
# `task test:e2e` builds the binary, starts the development database and installs the browser first. The service runs
# against a database of its own that the script creates on the development database server and drops at exit, so the
# development data stays untouched. The service runs in DEV mode on plain http://localhost, with
# made-up administrators on example.com and a throwaway encryption key that every run generates and never writes
# anywhere; the tests read its configuration from the environment.
#
# Next to the service the script runs an identity provider for tests only (internal/testutil/fakeoidc/provider), which it
# builds with the Go toolchain and stops at exit. Its certificate is made for the run, and only the service is told to
# trust it (SSL_CERT_FILE).
# Environment:
#   TONESMITH_DB_PORT   host port of the development database (default 5434, as in compose.dev.yaml)
#   E2E_READY_TIMEOUT    seconds the service gets to become ready (default 30)
#   E2E_PSQL_IMAGE       image that provides psql (default postgres:19-alpine, the one compose.dev.yaml uses)
#
# psql runs in a container on the host network, so it reaches a database published on 127.0.0.1 whether that is
# the compose database or a CI service container. That works on Linux; Docker Desktop does not support it.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
binary="$(realpath "${1:-${repo}/bin/tonesmith}")"
shift || true
ready_timeout="${E2E_READY_TIMEOUT:-30}"
db_port="${TONESMITH_DB_PORT:-5434}"
psql_image="${E2E_PSQL_IMAGE:-postgres:19-alpine}"
# The credentials are the public development values of compose.dev.yaml.
server_url="postgres://tonesmith:tonesmith@127.0.0.1:${db_port}"
e2e_database="tonesmith_e2e_$$"
work="$(mktemp -d)"
server_log="${work}/server.log"
server_pid=""
provider_log="${work}/provider.log"
provider_certificate="${work}/provider.pem"
provider_details="${work}/provider.json"
provider_pid=""
database_created=false

die() {
	printf 'e2e: FAIL: %s\n' "$1" >&2
	exit 1
}

show_server_log() {
	printf -- '--- service log ---\n' >&2
	cat "$server_log" >&2 || true
}

# psql runs the SQL statement $1 as the development database user, in a throwaway container.
psql() {
	docker run --rm --network host "$psql_image" psql --no-psqlrc --set ON_ERROR_STOP=1 \
		"${server_url}/tonesmith?sslmode=disable" --command "$1" >/dev/null
}

cleanup() {
	if [[ -n "$server_pid" ]]; then
		kill "$server_pid" 2>/dev/null || true
		wait "$server_pid" 2>/dev/null || true
	fi
	if [[ -n "$provider_pid" ]]; then
		kill "$provider_pid" 2>/dev/null || true
		wait "$provider_pid" 2>/dev/null || true
	fi
	if [[ "$database_created" == true ]]; then
		psql "DROP DATABASE IF EXISTS ${e2e_database} WITH (FORCE)" >/dev/null 2>&1 || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

# free_port prints a loopback port in 20000-29999 that nothing listens on. The range lies below the ephemeral range
# (32768 and up on Linux), where the probe cannot see a port that an outgoing connection holds.
free_port() {
	local candidate
	for candidate in $(shuf -i 20000-29999); do
		if ! (exec 3<>"/dev/tcp/127.0.0.1/${candidate}") 2>/dev/null; then
			printf '%s\n' "$candidate"
			return 0
		fi
	done
	return 1
}

[[ -x "$binary" ]] || die "no service binary at ${binary}: run task build"

listen_port="$(free_port)" || die "no free port for the service"
metrics_port="$(free_port)"
while [[ "$metrics_port" == "$listen_port" ]]; do metrics_port="$(free_port)"; done

psql "CREATE DATABASE ${e2e_database}" || die "could not create a database on the development server (is it running? task db:up)"
database_created=true

# The configuration of the service; the tests inherit it.
export TONESMITH_DATABASE_URL="${server_url}/${e2e_database}?sslmode=disable"
export TONESMITH_PUBLIC_URL="http://localhost:${listen_port}"
export TONESMITH_DEV=true
TONESMITH_ENCRYPTION_KEYS="e2e:$(head -c 32 /dev/urandom | base64)"
export TONESMITH_ENCRYPTION_KEYS
# Each has one use in the tests (web/e2e/signUp.ts).
export TONESMITH_ADMIN_EMAILS=admin@example.com,second@example.com,spare@example.com
export TONESMITH_LISTEN_ADDR="127.0.0.1:${listen_port}"
export TONESMITH_METRICS_ADDR="127.0.0.1:${metrics_port}"
# The folder that library.spec.ts fills with made-up files and connects.
export TONESMITH_LIBRARY_ROOTS="${work}/library"
mkdir "$TONESMITH_LIBRARY_ROOTS"
# The tests run the operator's commands of the same binary (web/e2e/global-setup.ts) and keep the session that they
# make in the scratch directory.
export TONESMITH_E2E_BINARY="$binary"
export TONESMITH_E2E_SESSION="${work}/session.json"
(cd "$repo" && go build -o "${work}/provider" ./internal/testutil/fakeoidc/provider) ||
	die "could not build the identity provider of the tests"
"${work}/provider" -certificate "$provider_certificate" -details "$provider_details" >"$provider_log" 2>&1 &
provider_pid=$!
SECONDS=0
until [[ -s "$provider_details" ]]; do
	if ! kill -0 "$provider_pid" 2>/dev/null || ((SECONDS >= ready_timeout)); then
		cat "$provider_log" >&2 || true
		die "the identity provider of the tests did not start"
	fi
	sleep 0.1
done
# The tests add the provider to the service and choose who signs in there.
export TONESMITH_E2E_PROVIDER="$provider_details"
# The service runs in the scratch directory, not in the repository: it reads a .env file from its working directory,
# and the .env of a developer must not change the settings of the run.
(cd "$work" && SSL_CERT_FILE="$provider_certificate" exec "$binary" serve) >"$server_log" 2>&1 &
server_pid=$!

SECONDS=0
until curl --silent --fail --max-time 2 --output /dev/null "${TONESMITH_PUBLIC_URL}/healthz/ready"; do
	if ! kill -0 "$server_pid" 2>/dev/null; then
		show_server_log
		die "the service exited before it was ready"
	fi
	if ((SECONDS >= ready_timeout)); then
		show_server_log
		die "the service was not ready within ${ready_timeout} seconds"
	fi
	sleep 0.2
done
printf 'e2e: service ready at %s after %s seconds\n' "$TONESMITH_PUBLIC_URL" "$SECONDS"

status=0
(cd "${repo}/web" && npx playwright test --config e2e/playwright.config.ts "$@") || status=$?
if ((status != 0)); then
	show_server_log
fi
((status == 0)) || die "the end-to-end tests failed"

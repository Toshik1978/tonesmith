#!/usr/bin/env bash
# Smoke test of the production container image. It checks the image configuration
# (a non-root user, entrypoint and default command), that the image holds no shell or package manager, that it carries
# the licences of what it ships, and that a
# container started from it against the development database reports ready and healthy within 30 seconds,
# running as a non-root user.
#
#   scripts/smoke-image.sh [IMAGE]       IMAGE defaults to tonesmith:local, the tag `task build:image` produces
#
# The development database must be running (`task db:up`). The service runs against a database of its own that
# the script creates on that server and drops at exit, so the development data stays untouched. Its encryption
# key is generated on every run and never written anywhere.
# Environment:
#   TONESMITH_DB_PORT      host port of the development database (default 5434, as in compose.dev.yaml)
#   SMOKE_READY_TIMEOUT     seconds the service gets to become ready (default 30)
#   SMOKE_PSQL_IMAGE        image that provides psql (default postgres:19-alpine, the one compose.dev.yaml uses)
#
# The containers use the host network, so they reach a database published on 127.0.0.1 whether that is the
# compose database or a CI service container. That works on Linux; Docker Desktop does not support it.
set -euo pipefail

image="${1:-tonesmith:local}"
ready_timeout="${SMOKE_READY_TIMEOUT:-30}"
db_port="${TONESMITH_DB_PORT:-5434}"
psql_image="${SMOKE_PSQL_IMAGE:-postgres:19-alpine}"
# The credentials are the public development values of compose.dev.yaml.
server_url="postgres://tonesmith:tonesmith@127.0.0.1:${db_port}"
smoke_database="tonesmith_smoke_$$"
container="tonesmith-smoke-$$"
started=false
database_created=false

die() {
	printf 'smoke: FAIL: %s\n' "$1" >&2
	if [[ "$started" == true ]]; then
		printf -- '--- container log ---\n' >&2
		docker logs "$container" >&2 2>&1 || true
	fi
	exit 1
}

ok() { printf 'smoke: ok   %s\n' "$1"; }

# psql runs the SQL statement $1 as the development database user, in a throwaway container.
psql() {
	docker run --rm --network host "$psql_image" psql --no-psqlrc --set ON_ERROR_STOP=1 \
		"${server_url}/tonesmith?sslmode=disable" --command "$1" >/dev/null
}

cleanup() {
	if [[ "$started" == true ]]; then
		docker rm --force "$container" >/dev/null 2>&1 || true
	fi
	if [[ "$database_created" == true ]]; then
		psql "DROP DATABASE IF EXISTS ${smoke_database} WITH (FORCE)" >/dev/null 2>&1 || true
	fi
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

# --- image configuration ---
user="$(docker image inspect --format '{{.Config.User}}' "$image")" || die "image $image not found: run task build:image"
case "$user" in
'' | 0 | 0:* | root | root:*) die "the image would run as root (user '${user}'): set a non-root USER" ;;
*) ok "image user is '${user}'" ;;
esac

entrypoint="$(docker image inspect --format '{{json .Config.Entrypoint}}' "$image")"
[[ "$entrypoint" == '["/tonesmith"]' ]] || die "unexpected entrypoint ${entrypoint}, want [\"/tonesmith\"]"
command_line="$(docker image inspect --format '{{json .Config.Cmd}}' "$image")"
[[ "$command_line" == '["serve"]' ]] || die "unexpected default command ${command_line}, want [\"serve\"]"
ok "entrypoint is /tonesmith and the default command is serve"

# The probe runs the binary in exec form: the image has no shell for the shell form.
health_test="$(docker image inspect --format '{{json .Config.Healthcheck.Test}}' "$image" 2>/dev/null)" || health_test=none
[[ "$health_test" == '["CMD","/tonesmith","healthcheck"]' ]] || die "unexpected HEALTHCHECK ${health_test}, want [\"CMD\",\"/tonesmith\",\"healthcheck\"]"
ok "the HEALTHCHECK runs /tonesmith healthcheck"

# --- no shell and no package manager ---
# Overriding the entrypoint with each candidate must fail because the file does not exist.
for candidate in /bin/sh /bin/bash /bin/ash /bin/dash /usr/bin/sh /usr/bin/bash /busybox/sh \
	/usr/bin/apt /usr/bin/apt-get /usr/bin/dpkg /sbin/apk /usr/bin/apk /usr/bin/yum /usr/bin/dnf; do
	if docker run --rm --entrypoint "$candidate" "$image" >/dev/null 2>&1; then
		die "the image has a shell or package manager: $candidate runs"
	fi
done
ok "no shell or package manager in the image"

# --- the licences of what the image ships ---
# The container is created only to read its files; one Go module and one web package stand for the rest.
licenses_container="$(docker create "$image")" || die "could not create a container to read the licences"
licenses="$(docker cp "${licenses_container}:/licenses" - 2>/dev/null | tar -xO 2>/dev/null)" || licenses=""
files="$(docker cp "${licenses_container}:/licenses" - 2>/dev/null | tar -t 2>/dev/null)" || files=""
docker rm "$licenses_container" >/dev/null
for file in LICENSE NOTICE web.md go/LICENSE go/github.com/jackc/pgx/v5/LICENSE; do
	grep -qxF "licenses/${file}" <<<"$files" || die "the image has no /licenses/${file}"
done
grep -q 'vue-router' <<<"$licenses" || die "/licenses/web.md does not name the packages of the web app"
ok "the licences of the Go modules and of the web app are in /licenses"

# The image can run its own binary, which also proves the binary matches the platform of the image.
docker run --rm "$image" version >/dev/null || die "the image cannot run its own binary: tonesmith version failed"
ok "the binary runs (tonesmith version)"

# --- start against the database and wait for readiness ---
listen_port="$(free_port)" || die "no free port for the service"
metrics_port="$(free_port)"
while [[ "$metrics_port" == "$listen_port" ]]; do metrics_port="$(free_port)"; done
encryption_key="$(head -c 32 /dev/urandom | base64)"

psql "CREATE DATABASE ${smoke_database}" || die "could not create a database on the development server (is it running? task db:up)"
database_created=true

started=true
docker run --detach --name "$container" --network host \
	--health-interval 1s --health-start-period 0s \
	-e "TONESMITH_DATABASE_URL=${server_url}/${smoke_database}?sslmode=disable" \
	-e "TONESMITH_PUBLIC_URL=https://tonesmith.example.com" \
	-e "TONESMITH_ENCRYPTION_KEYS=smoke:${encryption_key}" \
	-e "TONESMITH_ADMIN_EMAILS=admin@example.com" \
	-e "TONESMITH_LISTEN_ADDR=127.0.0.1:${listen_port}" \
	-e "TONESMITH_METRICS_ADDR=127.0.0.1:${metrics_port}" \
	"$image" >/dev/null || die "the container did not start"

SECONDS=0
until curl --silent --fail --max-time 2 --output /dev/null "http://127.0.0.1:${listen_port}/healthz/ready"; do
	[[ "$(docker inspect --format '{{.State.Running}}' "$container")" == true ]] || die "the container exited before it was ready"
	((SECONDS < ready_timeout)) || die "not ready within ${ready_timeout} seconds"
	sleep 1
done
ok "ready after ${SECONDS} seconds (limit ${ready_timeout})"

# The container runtime reports it healthy from the probe of the image (the interval is shortened above).
until [[ "$(docker inspect --format '{{.State.Health.Status}}' "$container")" == healthy ]]; do
	((SECONDS < ready_timeout)) || die "the container is not reported healthy within ${ready_timeout} seconds"
	sleep 1
done
ok "the container is reported healthy after ${SECONDS} seconds"

# --- the running process ---
process_uid="$(docker top "$container" -eo uid,pid | awk 'NR == 2 { print $1 }')"
[[ -n "$process_uid" ]] || die "could not read the uid of the container process"
[[ "$process_uid" != 0 ]] || die "the container process runs as uid 0"
ok "the container process runs as uid ${process_uid}"

printf 'smoke: all checks passed for %s\n' "$image"

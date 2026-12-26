#!/usr/bin/env bash
# Runs the service for development and restarts it whenever its code changes (`task dev`).
#
#   scripts/dev-server.sh [ARGUMENTS...]   the arguments of the service binary; default: serve
#
# The service is built in a temporary directory that is removed at exit, so that a development build never replaces
# bin/tonesmith, the one the end-to-end tests run, and bin/ holds only the release build. The service is started with
# the environment of the caller. The script then polls the files that go into the binary (everything under cmd and
# internal except tests, go.mod and go.sum) once a second.
# When one changed it builds again; if that works it stops the running service gracefully (SIGTERM) and starts the new
# build, and if it fails it prints the compiler output and keeps the running service until the next change. The web
# app is not part of the binary in development, so Vite serves it and its changes are not watched here.
#
# The script needs nothing but bash, find and the Go toolchain, so the development environment has no file-watcher
# dependency to install or pin.
# Environment:
#   DEV_WATCH_INTERVAL   seconds between checks for changes (default 1)
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo"

interval="${DEV_WATCH_INTERVAL:-1}"
args=("$@")
((${#args[@]} > 0)) || args=(serve)
work="$(mktemp -d)"
binary="${work}/tonesmith"
stamp="${work}/stamp"
child=""

log() { printf 'dev-server: %s\n' "$1"; }

stop_service() {
	if [[ -n "$child" ]]; then
		kill -TERM "$child" 2>/dev/null || true
		wait "$child" 2>/dev/null || true
		child=""
	fi
}

cleanup() {
	stop_service
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 0' INT TERM

# changed prints a file that is newer than the start of the last build, if there is one.
changed() {
	find cmd internal go.mod go.sum -type f ! -name '*_test.go' -newer "$stamp" -print -quit 2>/dev/null || true
}

# rebuild builds the service and, when that works, replaces the running one with it. The build starts after the
# stamp is taken, so a file saved while it runs triggers another round.
rebuild() {
	touch "$stamp"
	if ! go build -o "${binary}.next" ./cmd/tonesmith; then
		log "build failed; ${child:+keeping the running service, }waiting for a change"
		return 0
	fi
	stop_service
	mv "${binary}.next" "$binary"
	"$binary" "${args[@]}" &
	child=$!
	log "started the service (${args[*]})"
}

rebuild
while true; do
	sleep "$interval"
	if [[ -n "$child" ]] && ! kill -0 "$child" 2>/dev/null; then
		status=0
		wait "$child" || status=$?
		child=""
		log "the service exited with status ${status}; waiting for a change"
	fi
	if [[ -n "$(changed)" ]]; then
		log "change detected, rebuilding"
		rebuild
	fi
done

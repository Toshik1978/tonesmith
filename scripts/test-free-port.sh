#!/usr/bin/env bash
# Verifies the free_port helper of scripts/e2e.sh and scripts/smoke-image.sh: the ports it picks must lie below the
# Linux ephemeral range (32768 and up by default; 49152 and up on other systems). The helper only probes for a
# listener, so a port inside that range that an outgoing connection holds would still fail the later bind.
# Run from anywhere: scripts/test-free-port.sh
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

failures=0

pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }

for script in e2e.sh smoke-image.sh; do
	definition="$(sed -n '/^free_port() {$/,/^}$/p' "$repo/scripts/$script")"
	if [[ -z "$definition" ]]; then
		fail "$script defines free_port"
		continue
	fi

	# Each script's helper runs in a subshell of its own, so the two definitions never mix.
	worst="$(
		eval "$definition"
		highest=0
		for _ in $(seq 20); do
			port="$(free_port)"
			((port > highest)) && highest="$port"
		done
		printf '%s\n' "$highest"
	)"

	if ((worst > 0 && worst < 32768)); then
		pass "$script picks ports below the ephemeral range (highest of 20: $worst)"
	else
		fail "$script picks ports below the ephemeral range (highest of 20: $worst)"
	fi
done

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
echo "all checks passed"

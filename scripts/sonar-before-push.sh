#!/usr/bin/env bash
# Analyses the code on SonarQube before a push to main and stops the push when the quality gate is red. CI does the same
# after the push, when its minutes are spent. Other branches and tags are not analysed, as in CI.
# pre-commit sets PRE_COMMIT_REMOTE_BRANCH to the ref that is pushed to. Needs what `task sonar` needs.
# Usage: scripts/sonar-before-push.sh
set -euo pipefail

if [[ "${PRE_COMMIT_REMOTE_BRANCH:-}" != refs/heads/main ]]; then exit 0; fi

exec task sonar

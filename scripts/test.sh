#!/usr/bin/env bash
# Runs Go tests inside Docker (Postgres + ffmpeg available). Usage: bash scripts/test.sh [go test args]
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments
cd "$(dirname "$0")/.."
docker compose -f compose.dev.yml run --rm test go test "${@:-./...}"

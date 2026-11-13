#!/usr/bin/env bash
# Copies a Zipline v4 instance (tested with 4.3.2 and 4.8.3)'s files into Vectr, keeping every /i/<name> link.
# Usage: bash scripts/zipline-import.sh <zipline db container> <zipline uploads dir> <vectr username> [--dry-run]
#
# 1. pg_dump runs inside Zipline's database container (user and database "zipline", or
#    ZIPLINE_DB_USER / ZIPLINE_DB_NAME) and is restored as database "zipline" on Vectr's db service,
#    replacing any earlier copy.
# 2. `vectr import-zipline` runs in a one-off vectr container against that copy, with the uploads
#    folder mounted read-only.
# Zipline's own database and folder are only read. Needs nothing on the host but docker; run it from
# anywhere, it uses the compose.yml next to this folder (services db and vectr). Exercised end to end in Task 15.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments

usage() {
	echo "usage: $0 <zipline db container> <zipline uploads dir> <vectr username> [--dry-run]" >&2
	exit 2
}
[ "$#" -eq 3 ] || [ "$#" -eq 4 ] || usage
container="$1"
user="$3"
dry_run=()
if [ "$#" -eq 4 ]; then
	[ "$4" = "--dry-run" ] || usage
	dry_run=(-dry-run)
fi
zipline_user="${ZIPLINE_DB_USER:-zipline}"
zipline_db="${ZIPLINE_DB_NAME:-zipline}"
# User-supplied values go after `--` or in --option=value form, so none can be read as an option.
uploads="$(cd -- "$2" && { pwd -W 2>/dev/null || pwd; })" # absolute native path for the bind mount (pwd -W on Git Bash); fails if the folder is missing
cd "$(dirname "$0")/.."

# Inside the db container its own POSTGRES_USER is the superuser.
vectr_psql() {
	docker compose exec -T db sh -c 'exec psql -U "${POSTGRES_USER:-postgres}" -v ON_ERROR_STOP=1 -q "$@"' psql "$@"
}

echo "Copying Zipline's database from container $container ..."
vectr_psql -d postgres -c "DROP DATABASE IF EXISTS zipline WITH (FORCE)" -c "CREATE DATABASE zipline"
docker exec -- "$container" pg_dump --username="$zipline_user" --dbname="$zipline_db" --no-owner --no-privileges |
	vectr_psql -d zipline >/dev/null

echo "Importing files from $uploads ..."
docker compose run --rm -v "$uploads:/zipline-uploads:ro" vectr \
	import-zipline -zipline-db zipline -uploads /zipline-uploads -user="$user" ${dry_run[@]+"${dry_run[@]}"}

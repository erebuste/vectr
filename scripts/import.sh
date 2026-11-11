#!/usr/bin/env bash
# Restores a whole-server export (scripts/export.sh) on a new host, then starts the stack.
# Usage: bash scripts/import.sh <in.tar.gz>   (copy compose.yml, .env and scripts/ to the new host first)
# Refuses, changing nothing, if data/files already holds files or the database already has users.
# Needs nothing on the host but docker and bash.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments

[ "$#" -eq 1 ] || { echo "usage: $0 <in.tar.gz>" >&2; exit 2; }
[ -f "$1" ] || { echo "$1 is not a file" >&2; exit 1; }
in="$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")" # absolute: we cd below
cd -- "$(dirname -- "$0")/.."

refuse() {
	echo "Refusing to import: $1. Nothing was changed." >&2
	exit 1
}

# Both pipes read the archive from a file on the host, so no tar is needed there.
db_sh() { docker compose exec -T db sh -c "$@"; }

if [ -n "$(ls -A -- data/files 2>/dev/null)" ]; then
	refuse "data/files already holds files"
fi
docker compose up -d --wait db
psql_q() { printf '%s\n' "$1" | docker compose exec -T db sh -c 'exec psql --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --tuples-only --no-align'; }
has_table="$(psql_q "select count(*) from pg_tables where schemaname = 'public' and tablename = 'users'")"
users=0
[ "$has_table" = "0" ] || users="$(psql_q "select count(*) from users")"
[ "$users" = "0" ] || refuse "the database already has users"
db_sh 'tar -tzf - | grep -qx dump/db.dump' <"$in" || refuse "$in is not a Vectr export (no dump/db.dump inside)"

echo "Restoring the database ..."
db_sh 'tar -xzOf - dump/db.dump >/tmp/db.dump && pg_restore --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --no-owner --clean --if-exists --exit-on-error /tmp/db.dump; r=$?; rm -f /tmp/db.dump; exit $r' <"$in"

echo "Restoring the files ..."
docker compose run --rm -T --no-deps --entrypoint sh vectr \
	-c 'mkdir -p /data && tar -xzf - -C / data/files data/thumbs data/previews && chown -R vectr:vectr /data' <"$in"

echo "Starting the stack ..."
docker compose up -d --wait
echo "Import done."

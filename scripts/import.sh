#!/usr/bin/env bash
# Restores a whole-server export (scripts/export.sh) on a new host, then starts the stack.
# Usage: bash scripts/import.sh <in.tar.gz>   (run it in a checkout of Vectr with your .env, so the image can be built)
# Refuses, changing nothing, if there is no vectr image, data/files holds files (or cannot be inspected),
# or the database already has users.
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

# The vectr image must exist (or be buildable here) before anything is restored.
image="${VECTR_IMAGE:-}"
if [ -z "$image" ] && [ -f .env ]; then image="$(sed -n 's/^VECTR_IMAGE=//p' .env | tail -n 1)"; fi
image="${image:-ghcr.io/erebuste/vectr:latest}"
if ! docker image inspect -- "$image" >/dev/null 2>&1; then
	if [ "$image" = vectr:local ]; then
		[ -f Dockerfile ] || refuse "VECTR_IMAGE is vectr:local but there is no Dockerfile here; copy the whole checkout"
		docker compose build vectr || refuse "the vectr image could not be built"
	else
		docker compose pull vectr || refuse "the vectr image ($image) could not be pulled"
	fi
fi

# Fail closed: only a folder that is positively missing or empty counts as empty. The host looks
# first; if it cannot read the folder, a container (root) answers with one explicit marker, and any
# other answer or a failed docker call refuses.
probe_in_container() {
	docker compose run --rm -T --no-deps --entrypoint sh vectr -c '
		if [ -d /data/files ]; then
			l=$(ls -A /data/files) || { echo ERROR; exit 3; }
			if [ -z "$l" ]; then echo EMPTY; else echo NOT_EMPTY; fi
		elif [ -e /data/files ] || [ -L /data/files ]; then echo NOT_A_FOLDER
		else echo MISSING; fi'
}
check_container_probe() {
	local res
	res="$(probe_in_container)" || refuse "data/files could not be inspected"
	case "$res" in
	EMPTY | MISSING) ;;
	NOT_EMPTY) refuse "data/files already holds files" ;;
	*) refuse "data/files could not be inspected (unexpected answer: $res)" ;;
	esac
}
if [ -L data/files ] || { [ -e data/files ] && [ ! -d data/files ]; }; then
	refuse "data/files is not a plain folder"
elif [ -d data/files ]; then
	if listing="$(ls -A -- data/files 2>/dev/null)"; then
		[ -z "$listing" ] || refuse "data/files already holds files"
	else
		check_container_probe
	fi
elif [ -e data ] && [ ! -x data ]; then # cannot tell whether data/files is missing
	check_container_probe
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

#!/usr/bin/env bash
# Whole-server export for moving hosts: one .tar.gz holding dump/db.dump (pg_dump, custom format,
# taken inside the db service) and the data/files, data/thumbs, data/previews folders.
# Usage: bash scripts/export.sh <out.tar.gz>   (the stack must be running; run from anywhere)
# The dump is taken first, so a file uploaded during the export is in the archive but not the
# database (harmless), never the other way round. Needs nothing on the host but docker and bash.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments

[ "$#" -eq 1 ] || { echo "usage: $0 <out.tar.gz>" >&2; exit 2; }
[ ! -e "$1" ] || { echo "$1 already exists; not overwriting it" >&2; exit 1; }
out="$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")" # absolute: we cd below
cd -- "$(dirname -- "$0")/.."

work=".export-work.$$"
mkdir -- "$work"
trap 'rm -rf -- "$work" "$out.partial"' EXIT
# Docker wants a native path for the bind mount; Git Bash's `pwd -W` gives one (plain `pwd` elsewhere).
here="$(pwd -W 2>/dev/null || pwd)"

echo "Dumping the database ..."
docker compose exec -T db sh -c 'exec pg_dump --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --format=custom' >"$work/db.dump"
[ -s "$work/db.dump" ] || { echo "the database dump is empty" >&2; exit 1; }

echo "Packing the dump and the files ..."
docker compose run --rm -T --no-deps -v "$here/$work:/dump:ro" --entrypoint tar vectr \
	-czf - -C / dump/db.dump data/files data/thumbs data/previews >"$out.partial"
mv -- "$out.partial" "$out"
echo "Wrote $out"

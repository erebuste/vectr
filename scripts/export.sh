#!/usr/bin/env bash
# Whole-server export for moving hosts: one .tar.gz holding dump/db.dump (pg_dump, custom format,
# taken inside the db service) and the data/files, data/thumbs, data/previews folders.
# Usage: bash scripts/export.sh <out.tar.gz>   (the stack must be up; run from anywhere)
# The vectr service is stopped while the dump and the archive are made (so no upload or delete can
# make the two disagree) and started again afterwards, even on failure, if it was running before.
# The archive is private (mode 600), never overwrites an existing file, and is written under a
# temporary name that is removed on failure. Needs nothing on the host but docker and bash.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments
umask 077

[ "$#" -eq 1 ] || { echo "usage: $0 <out.tar.gz>" >&2; exit 2; }
if [ -e "$1" ] || [ -L "$1" ]; then
	echo "$1 already exists; not overwriting it" >&2
	exit 1
fi
destdir="$(cd -- "$(dirname -- "$1")" && pwd)"
out="$destdir/$(basename -- "$1")" # absolute: we cd below
cd -- "$(dirname -- "$0")/.."

tmp=""
work=""
was_running=0
cleanup() {
	local rc=$?
	trap - EXIT
	[ -z "$tmp" ] || rm -f -- "$tmp"
	[ -z "$work" ] || rm -rf -- "$work"
	if [ "$was_running" = 1 ] && ! docker compose start vectr >/dev/null; then
		echo "WARNING: could not start vectr again; run: docker compose up -d" >&2
		[ "$rc" -ne 0 ] || rc=1
	fi
	exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

tmp="$(mktemp "$destdir/.vectr-export.XXXXXX")" # created exclusively, mode 600
work="$(mktemp -d ".export-work.XXXXXX")"
# Docker wants a native path for the bind mount; Git Bash's `pwd -W` gives one (plain `pwd` elsewhere).
here="$(pwd -W 2>/dev/null || pwd)"

if docker compose ps --status running --services | grep -qx vectr; then
	was_running=1
	echo "Stopping vectr for the export (it starts again afterwards) ..."
	docker compose stop vectr >/dev/null
fi

echo "Dumping the database ..."
docker compose exec -T db sh -c 'exec pg_dump --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --format=custom' >"$work/db.dump"
[ -s "$work/db.dump" ] || { echo "the database dump is empty" >&2; exit 1; }

echo "Packing the dump and the files ..."
docker compose run --rm -T --no-deps -v "$here/$work:/dump:ro" --entrypoint tar vectr \
	-czf - -C / dump/db.dump data/files data/thumbs data/previews >"$tmp"
[ -s "$tmp" ] || { echo "the archive is empty" >&2; exit 1; }

mv -n -- "$tmp" "$out"
if [ -e "$tmp" ]; then # mv -n left it: the destination appeared meanwhile
	echo "$out appeared while exporting; not overwriting it" >&2
	exit 1
fi
tmp=""
echo "Wrote $out"

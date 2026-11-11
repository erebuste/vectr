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

# A failed query must abort: it must never read as "vectr is stopped".
running="$(docker compose ps --status running --services)" || { echo "could not ask Docker which services are running; nothing was done" >&2; exit 1; }
if printf '%s\n' "$running" | grep -qx vectr; then was_running=1; fi

tmp="$(mktemp "$destdir/.vectr-export.XXXXXX")" # created exclusively, mode 600
work="$(mktemp -d ".export-work.XXXXXX")"
# Docker wants a native path for the bind mount; Git Bash's `pwd -W` gives one (plain `pwd` elsewhere).
here="$(pwd -W 2>/dev/null || pwd)"

if [ "$was_running" = 1 ]; then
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

# Publish with a hard link: it fails if the destination exists in any form, unlike mv -n (which would
# move the archive inside a directory that appeared meanwhile). Then check that $out really is our file.
ln_status=0
ln -- "$tmp" "$out" 2>/dev/null || ln_status=$?
if [ "$ln_status" -eq 0 ] && [ -f "$out" ] && [ ! -L "$out" ] && [ "$out" -ef "$tmp" ]; then
	rm -f -- "$tmp"
	tmp=""
	echo "Wrote $out"
else
	kept="$tmp"
	tmp="" # keep the archive first: nothing below may make the EXIT trap delete it
	echo "Could not publish $out (it appeared meanwhile, or hard links are not available here). The archive is kept as $kept" >&2
	if [ -d "$out" ]; then # ln put a link inside a directory that appeared: take it back out
		stray="$out/$(basename -- "$kept")"
		if [ "$stray" -ef "$kept" ]; then
			rm -f -- "$stray" || echo "could not remove the extra link $stray; delete it by hand" >&2
		fi
	fi
	exit 1
fi

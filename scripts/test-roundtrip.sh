#!/usr/bin/env bash
# Round trip of the whole-server export: start a stack, upload a file, export, destroy the stack, import
# into a clean copy, and check the same link serves the same bytes and the admin can sign in.
# Prints "ROUNDTRIP OK" and exits 0, or "ROUNDTRIP FAILED: <check>" and exits 1.
# Needs docker, bash, curl and sha256sum on the host. Builds the image from this checkout; touches
# nothing outside a temp folder and its own two Compose projects (removed at the end).
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows: do not rewrite /paths in arguments

repo="$(cd -- "$(dirname -- "$0")/.." && pwd)"
id="$$-$RANDOM"
tmp="$(mktemp -d)"
cd -- "$tmp" # native programs (docker, curl) get relative paths only: Git Bash paths such as /tmp mean nothing to them
image="vectr-roundtrip:$id"
export VECTR_IMAGE="$image"
password_a="roundtrip-password-a"
password_b="roundtrip-password-b" # a different one in the clean copy: signing in with A proves the database came back

fail() {
	echo "ROUNDTRIP FAILED: $1" >&2
	exit 1
}

# destroy <stack dir> <project name>: stop it, delete its volumes and its root-owned data through Docker.
destroy() {
	[ -f "$1/compose.yml" ] || return 0
	(
		cd -- "$1"
		export COMPOSE_PROJECT_NAME="$2"
		docker compose down -v --remove-orphans >/dev/null 2>&1 || true
		docker compose run --rm --no-deps -T --entrypoint sh vectr -c 'rm -rf /data/* /data/.[!.]*' >/dev/null 2>&1 || true
		docker compose run --rm --no-deps -T --entrypoint sh db -c 'rm -rf /var/lib/postgresql/data/* /var/lib/postgresql/data/.[!.]*' >/dev/null 2>&1 || true
		docker compose down -v --remove-orphans >/dev/null 2>&1 || true
	)
}
cleanup() {
	cd / # Windows cannot delete the folder it is standing in
	destroy "$tmp/a" "vectr-rt-a-$id"
	destroy "$tmp/b" "vectr-rt-b-$id"
	destroy "$tmp/c" "vectr-rt-c-$id"
	rm -rf -- "$tmp"
	docker rmi -f -- "$image" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# new_stack <dir> <project> <port> <admin password>: a copy of compose.yml and scripts/ with its own .env.
new_stack() {
	mkdir -p -- "$1"
	cp -- "$repo/compose.yml" "$1/"
	cp -r -- "$repo/scripts" "$1/scripts"
	cat >"$1/.env" <<EOF
POSTGRES_PASSWORD=roundtrip$RANDOM$RANDOM
VECTR_ADMIN_USER=admin
VECTR_ADMIN_PASSWORD=$4
VECTR_PORT=$3
EOF
}

free_port() {
	local p
	while :; do
		p=$((20000 + RANDOM % 20000))
		curl -s -o /dev/null --max-time 1 "http://localhost:$p/" || { echo "$p"; return; } # nothing answers: free
	done
}

# login <base url> <password>: prints the session cookie ("vectr_session=..."), or nothing on refusal.
# The cookie is Secure, so it is read from the reply and sent by hand instead of through a cookie jar.
login() {
	curl -sS -i -H 'X-Requested-With: vectr' -H 'Content-Type: application/json' \
		--data "{\"username\":\"admin\",\"password\":\"$2\"}" "$1/api/login" |
		tr -d '\r' | sed -n 's/^[Ss]et-[Cc]ookie: \(vectr_session=[^;]*\).*/\1/p'
}

sha_of_link() { # sha_of_link <base url> <link path>
	curl -fsS -- "$1$2" | sha256sum | cut -d' ' -f1
}

port_a="$(free_port)"
port_b="$(free_port)"
while [ "$port_b" = "$port_a" ]; do port_b="$(free_port)"; done
port_c="$(free_port)"
while [ "$port_c" = "$port_a" ] || [ "$port_c" = "$port_b" ]; do port_c="$(free_port)"; done
base_a="http://localhost:$port_a"
base_b="http://localhost:$port_b"
base_c="http://localhost:$port_c"

echo "Building the image ..."
(cd -- "$repo" && docker build --quiet --tag="$image" . >/dev/null) || fail "docker build"

echo "Starting stack A ..."
new_stack "$tmp/a" "vectr-rt-a-$id" "$port_a" "$password_a"
(cd -- "$tmp/a" && COMPOSE_PROJECT_NAME="vectr-rt-a-$id" docker compose up -d --wait >/dev/null) || fail "stack A did not start healthy"

echo "Uploading a file ..."
cookie="$(login "$base_a" "$password_a")"
[ -n "$cookie" ] || fail "sign in on stack A"
token="$(curl -fsS -X POST -H 'X-Requested-With: vectr' -H 'Content-Type: application/json' -H "Cookie: $cookie" \
	--data '{"name":"roundtrip"}' "$base_a/api/me/uploaders" |
	sed -n 's/.*"token":"\([^"]*\)".*/\1/p')"
[ -n "$token" ] || fail "get an upload token"
head -c 3000000 /dev/urandom >sample.bin
want_sha="$(sha256sum sample.bin | cut -d' ' -f1)"
reply="$(curl -fsS -H "Authorization: $token" -F "file=@sample.bin" "$base_a/api/upload")" || fail "upload"
name="$(printf '%s' "$reply" | sed -n 's/.*"name":"\([^"]*\)".*/\1/p')"
[ -n "$name" ] || fail "upload reply has no file name"
link_path="/i/$name"
[ "$(sha_of_link "$base_a" "$link_path")" = "$want_sha" ] || fail "stack A serves different bytes before export"

echo "Exporting ..."
(cd -- "$tmp/a" && COMPOSE_PROJECT_NAME="vectr-rt-a-$id" bash scripts/export.sh "$tmp/backup.tar.gz") || fail "export"
[ -s "$tmp/backup.tar.gz" ] || fail "export wrote no archive"
(cd -- "$tmp/a" && COMPOSE_PROJECT_NAME="vectr-rt-a-$id" docker compose ps --status running --services | grep -qx vectr) || fail "export did not start vectr again"
[ "$(sha_of_link "$base_a" "$link_path")" = "$want_sha" ] || fail "stack A does not serve the file after export"
if (cd -- "$tmp/a" && COMPOSE_PROJECT_NAME="vectr-rt-a-$id" bash scripts/export.sh "$tmp/backup.tar.gz") >/dev/null 2>&1; then
	fail "export overwrote an existing archive"
fi

echo "Removing stack A ..."
destroy "$tmp/a" "vectr-rt-a-$id"

echo "Importing into a clean copy ..."
new_stack "$tmp/b" "vectr-rt-b-$id" "$port_b" "$password_b"
(cd -- "$tmp/b" && COMPOSE_PROJECT_NAME="vectr-rt-b-$id" bash scripts/import.sh "$tmp/backup.tar.gz") || fail "import"

[ "$(sha_of_link "$base_b" "$link_path")" = "$want_sha" ] || fail "the link $link_path does not serve the same bytes after import"
[ -n "$(login "$base_b" "$password_a")" ] || fail "the admin cannot sign in with the old password after import"
[ -z "$(login "$base_b" "$password_b")" ] || fail "the clean copy's .env password works, so the database was not restored"

echo "Importing again must refuse and change nothing ..."
if (cd -- "$tmp/b" && COMPOSE_PROJECT_NAME="vectr-rt-b-$id" bash scripts/import.sh "$tmp/backup.tar.gz") >/dev/null 2>&1; then
	fail "a second import into a used stack was not refused"
fi
[ "$(sha_of_link "$base_b" "$link_path")" = "$want_sha" ] || fail "the link changed after the refused import"

echo "Importing into a stack that has a user but no files must refuse and change nothing ..."
new_stack "$tmp/c" "vectr-rt-c-$id" "$port_c" "$password_b"
(cd -- "$tmp/c" && COMPOSE_PROJECT_NAME="vectr-rt-c-$id" docker compose up -d --wait >/dev/null) || fail "stack C did not start healthy"
if refusal="$(cd -- "$tmp/c" && COMPOSE_PROJECT_NAME="vectr-rt-c-$id" bash scripts/import.sh "$tmp/backup.tar.gz" 2>&1)"; then
	fail "import into a stack that already has users was not refused"
fi
printf '%s' "$refusal" | grep -q "already has users" || fail "the refusal does not say the database has users"
[ -n "$(login "$base_c" "$password_b")" ] || fail "stack C's own admin cannot sign in after the refused import"
[ -z "$(login "$base_c" "$password_a")" ] || fail "the refused import changed stack C's database"

echo "ROUNDTRIP OK"

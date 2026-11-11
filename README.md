# Vectr

Vectr is a self-hosted file upload server for one person or a few: upload from ShareX or the web panel, get a short link.
Links look like `https://i.tagged.icu/i/<name>.<ext>`; images, video and text open in the browser, everything else downloads.
It is a Go server with an embedded React panel and Postgres, run with one Docker Compose file (services `vectr` and `db`).

## First start

```bash
cp .env.example .env      # then edit it: set POSTGRES_PASSWORD, VECTR_ADMIN_USER, VECTR_ADMIN_PASSWORD
docker compose up -d --build
```

Open `http://<server>:8200` over `https` (see below) and sign in as the admin from `.env`. The admin is created only while the
database has no users; changing `.env` later does not change the password (use the panel). Data lives in `./data` (files) and
`./pgdata` (database) next to `compose.yml`. Check it any time with `curl http://localhost:8200/healthz`.

Settings (all optional, in `.env`):

| Variable | Default | Meaning |
|---|---|---|
| `VECTR_PORT` | `8200` | Host port Vectr is published on. |
| `VECTR_TRUSTED_PROXIES` | loopback and private ranges: `127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128,fc00::/7` | Comma-separated CIDRs whose `X-Forwarded-For` is believed (sign-in throttling uses the real client address). The default fits Nginx Proxy Manager on the Docker bridge. Keep Vectr's port unreachable from untrusted networks (firewall it, or publish it as `127.0.0.1:8200:8200`), or narrow this list to the proxy's address. |
| `VECTR_CHUNK_BYTES` | `16777216` (16 MiB) | Size of the pieces the panel uses for big uploads. Lower it if a proxy rejects 16 MiB requests. |

The session cookie is `Secure`, so signing in works only over `https` (or `http://localhost`). To use the panel before the
proxy is set up, tunnel: `ssh -L 8200:localhost:8200 <server>` and open `http://localhost:8200`.

## Nginx Proxy Manager

One proxy host carries both names: `share.tagged.icu` (panel and uploads) and `i.tagged.icu` (links). Forward to
`http://172.17.0.1:8200` (the Docker host as seen from NPM's container; use the server's LAN address if that does not
answer), scheme `http`, with a Let's Encrypt certificate and Force SSL. In the host's **Advanced** box put:

```nginx
client_max_body_size 10g;        # at least as large as the biggest file ShareX should send in one request
proxy_request_buffering off;     # stream the upload to Vectr instead of spooling it in NPM first
proxy_read_timeout 300s;         # joining a multi-GB split upload can take longer than the default 60 s
proxy_send_timeout 300s;         # (completes are retry-safe anyway)
```

Uploads from the panel are split into pieces (see `VECTR_CHUNK_BYTES`) and do not depend on `client_max_body_size`.
ShareX sends each file in one request, so it does. A ShareX upload over the proxy's body limit may show a connection reset
instead of Vectr's own "File is larger than the limit" (413) message; the limit Vectr applies itself is the admin setting
"Maximum upload size" on the Admin page.

## ShareX

Sign in, open **Settings**, and press **Download ShareX config**; import the `.sxcu` file in ShareX (Destinations, Custom
uploader settings). It posts `multipart/form-data` field `file` to `https://share.tagged.icu/api/upload` with your upload
token in the `Authorization` header and reads the link from `url` in the JSON reply. Regenerating the token on the same page
invalidates the old config. Optional request headers: `X-Vectr-Expires` (for example `7d`), `X-Vectr-Max-Views`,
`X-Vectr-Password`.

## Updating

```bash
git pull                              # when building locally
docker compose up -d --build          # or, with VECTR_IMAGE pointing at a registry: docker compose pull && docker compose up -d
```

Database changes apply by themselves at start, forward only. There are no manual steps.

## Moving hosts

On the old host, with the stack running:

```bash
bash scripts/export.sh vectr-backup.tar.gz
```

The export briefly takes Vectr offline (the `vectr` service is stopped while the dump and archive are made, so no upload or
delete can make them disagree, and started again afterwards even if the export fails; the database service stays up). The
archive is private (mode 600), holds a `pg_dump` of the database plus `data/files`, `data/thumbs` and `data/previews`, and
the script never overwrites an existing file. On the new host, `git clone` Vectr (or copy the whole checkout: the image is
built from its `Dockerfile`; alternatively set `VECTR_IMAGE` in `.env` to an image you can pull), put your `.env` in it,
copy the archive over, then:

```bash
bash scripts/import.sh vectr-backup.tar.gz
```

It first makes sure the vectr image exists (building it from the checkout if needed) and refuses, changing nothing, if
there is none, if `data/files` already holds files or cannot be inspected, or if the database already has users; otherwise
it restores both and starts the stack. Users, settings and every link come back as they were (sign in with the old passwords).
`bash scripts/test-roundtrip.sh` runs the whole thing on a throwaway stack and prints `ROUNDTRIP OK`. The scripts need only
docker and bash (the test also curl and sha256sum).

## Moving from Zipline v4.3.2

Zipline's data is only ever read. Links made with Zipline's URL shortener will not work in Vectr.

1. Leave Zipline running.
2. Set `VECTR_PORT=8201` in `.env` and start Vectr (`docker compose up -d --build`).
3. Check that it is up: `curl http://<server>:8201/healthz` (do not sign in over plain `http`: the cookie is `Secure`; an SSH tunnel to `localhost:8201` works for signing in).
4. `bash scripts/zipline-import.sh <zipline db container> <zipline uploads folder> <your username> --dry-run` and read the report.
5. Run it again without `--dry-run`.
6. Check five old links against port 8201, for example `curl -I http://<server>:8201/i/<name>`.
7. Stop uploading, then run the import once more to pick up anything new.
8. In Nginx Proxy Manager change the forward port from 8200 to 8201.
9. Check an old link on `https://i.tagged.icu`, and upload from ShareX with the new config.
10. To go back, change the port back to 8200.

Leave Zipline's containers stopped but not removed, and its data untouched, until you are satisfied. The script dumps
Zipline's database (user and database `zipline`; override with `ZIPLINE_DB_USER` and `ZIPLINE_DB_NAME`) into a database named
`zipline` on Vectr's own Postgres and imports from that copy; the uploads folder is mounted read-only.

## Map of the code

- `cmd/vectr/main.go`: entry point, subcommands `serve` (default) and `import-zipline`.
- `internal/config`: environment parsing. `internal/db`: connection and the embedded forward-only migrations in `internal/db/migrations`.
- `internal/store`: all SQL. `internal/storage`: the data folder (files, thumbs, previews, tmp).
- `internal/httpapi`: routes, auth, uploads (single and split), serving links, text viewer, files, stats, admin, per-user export.
- `internal/thumb`: ffmpeg thumbnails and previews. `internal/janitor`: expiry and stale-upload cleanup. `internal/zipline`: the importer.
- `web/`: the React panel (`npm run build` writes `web/dist`, which `web/embed.go` embeds into the binary).
- `Dockerfile` (panel, then Go binary, then Alpine runtime with ffmpeg), `scripts/docker-entrypoint.sh` (chowns `/data`, drops to the `vectr` user), `compose.yml`.
- Tests: `bash scripts/test.sh ./...` runs the Go tests in Docker (Postgres and ffmpeg included); `cd web && npm test` for the panel.

<img src="web/public/favicon.svg" width="72" alt="Vectr logo">

# Vectr

Vectr is a self-hosted file upload server for one person or a few: upload from VectrCap, ShareX or the web panel, get a short link.
Links look like `https://i.example.com/i/<name>.<ext>`; images, video and text open in the browser, everything else downloads.
It is a Go server with an embedded React panel and Postgres, run with one Docker Compose file (services `vectr` and `db`).

## Best with VectrCap

Vectr and [VectrCap](https://github.com/erebuste/VectrCap) are designed to work together and work best as a pair: VectrCap is
the Windows tray app for capturing, annotating and recording, built to upload straight to Vectr. Create an uploader, press
**Download VectrCap config** and open the file in VectrCap; it verifies the token with `GET /api/uploader` and picks up
your link domains and upload settings. ShareX still works, but VectrCap is the client Vectr is built around.

## First start

```bash
cp .env.example .env      # then edit it: set POSTGRES_PASSWORD, VECTR_ADMIN_USER, VECTR_ADMIN_PASSWORD
docker compose up -d      # pulls ghcr.io/erebuste/vectr:latest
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

One proxy host carries both names: `share.example.com` (panel and uploads) and `i.example.com` (links). Forward to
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

Sign in, open **Uploaders**, create an uploader, and press **Download ShareX config**. Import the `.sxcu` file in ShareX
(Destinations, Custom uploader settings). For VectrCap, press **Download VectrCap config** instead and open the
`.vectrcap` file (JSON: `format`, `version`, `name`, `origin`, `token`) in VectrCap. It posts `multipart/form-data` field `file` to `/api/upload` with that uploader's
token in the `Authorization` header and reads the link from `url` in the JSON reply. You can keep several uploaders. Editing
an uploader changes it immediately; no need to re-import into ShareX. Deleting an uploader stops its token.

### Checking a token: `GET /api/uploader`

An uploader app can check its token with `GET /api/uploader`, sending the raw token in `Authorization` as the upload routes
take it (no `Bearer`). Only a token works: no token, a wrong one, or a panel session gets 401
`{"error":"Upload token is missing or wrong."}`. The reply is `Cache-Control: no-store` and changes nothing:

```json
{"name":"Phone","domains":["https://i.example.com","https://share.example.com"],"domain":"https://i.example.com",
 "settings":{"expires":"never","maxViews":null,"nameFormat":"random","convert":"off","keepName":false,"passwordProtected":false}}
```

`domains` are the allowed link domains, `domain` the one a link uses without `X-Vectr-Domain`, and `settings` what an upload
with no `X-Vectr-*` headers gets (uploader, then App uploads defaults, then the server). `expires` is `never` or a saved
duration such as `7d`; the password itself is never sent, only whether one is set.

## Upload options

An upload can set its own name format, image conversion, whether a download keeps the original file name, and which domain
the link uses. From ShareX or any other client, send these headers on the single `POST /api/upload` or on the split upload's
create request (`POST /api/uploads`). The complete request does not carry them.

| Header | Values |
|---|---|
| `X-Vectr-Name-Format` | `random`, `date`, `filename`, or `gfycat` |
| `X-Vectr-Convert` | `off`, `png`, `jpg`, or `webp` |
| `X-Vectr-Keep-Name` | `on` or `off` |
| `X-Vectr-Domain` | one of this server's domains, such as `https://i.example.com` |
| `X-Vectr-Expires` | a duration such as `7d` or `12h`, or `never` |
| `X-Vectr-Max-Views` | a whole number of at least 1 (such links ignore `Range`: every GET sends the whole file and counts) |
| `X-Vectr-Password` | the password a viewer must enter |

Leave a header off to use the next default below. An empty header is refused.

The first value that is set wins:

1. The upload itself (the Upload page for that batch, or the headers above).
2. For a token upload, that uploader's own settings. A setting left on Default is not set.
3. The user's defaults. Token uploads use **App uploads**. The Upload page uses **Manual uploads**. Name format, convert, and keep original name are saved separately for those two. The default domain is one choice for the account.
4. The server's file settings (Admin → Files), and the primary domain.

The Upload page starts from the Manual defaults. Server default on Settings means "use step 4".

HEIC and AVIF convert, including tiled ones such as most phone photos: the image decodes those whole with libheif (`heif-dec`) before converting, since ffmpeg alone sees only their first tile. A build without `heif-dec` stores tiled images as uploaded. At most two conversions run at once (each waits up to 60 seconds for a turn), and images over 100 megapixels are stored as uploaded, unconverted. Each media process (ffprobe, ffmpeg, heif-dec, for conversion, thumbnails and video previews) runs under a 2 GiB memory limit, and images over 100 megapixels get no thumbnail; a process that needs more fails, and the upload is kept as uploaded (without a thumbnail).

## Files settings

Admins, on **Admin → Files**. Changes apply to the next upload; no restart.

- **Remove GPS metadata** (off by default). When on, location data is removed from JPEG, PNG and WebP uploads before they are stored. Only the GPS data goes; other metadata and the image itself are not changed (no re-encode). Other file types are never changed. If the removal fails, the file is stored as uploaded.
- **Disabled extensions**, a list such as `exe, bat, sh`. Case and a leading dot don't matter. A matching upload, single or split, is refused with 400 "Files ending in .exe are not allowed on this server."
- **Assume MIME types** (on by default). On: the file's extension decides its type, and the content is checked only when the extension says nothing. Off: the content is checked first, and the extension is used only when the content isn't recognised. Off is stricter with misleadingly named files. The type the client sends is never used either way.
- **Default expiration**, empty by default (files don't expire). When set, in the same form as `X-Vectr-Expires` (for example `30d` or `12h`), it applies to every upload that doesn't set its own. An upload can send `X-Vectr-Expires: never` to opt out.
- **Name defaults**: the name format (`random` by default), random name length (8; 4 to 32), the date pattern (`YYYY-MM-DD_HH-mm-ss`; tokens `YYYY MM DD HH mm ss`, other characters from `A-Z a-z 0-9 . _ -`), the Gfycat word count (2; 1 to 5) and separator (`-`, `_`, `.` or none for CamelCase), and the default conversion (`png`; or `jpg`, `webp`, or `off` to keep images as uploaded), used when the upload, uploader and user defaults leave it unset.

Date names use the server's time zone, UTC unless you set `TZ` on the `vectr` service in `compose.yml`, for example `TZ: Europe/Berlin`. The image includes the time zone data.

## Uploaders

Each uploader has a name, a token, and its own settings: name format, convert, max views, domain, keep original name, expiry, and password. Default on any of those falls back to the user's App uploads defaults (and then to the server). The token is shown once, with Copy and Download ShareX config. The list shows when each uploader was last used. Rename, edit, and delete are on the same page. Editing an uploader changes it immediately; no need to re-import into ShareX. An admin password reset signs the user out everywhere and deletes their uploaders, so leaked tokens stop working; they create new ones. Changing your own password signs out your other sessions but keeps your uploaders (delete one to revoke its token). Wrong current passwords on a password change are throttled like sign-in.

## Domains

An admin keeps a list of domains (full origins such as `https://i.example.com`) and marks one primary. A user can pick a default domain; otherwise links use the primary. An uploader and an Upload-page batch can pick one too. Files are served on every domain that reaches the server, so changing the domain of new uploads does not break old links. Removing a domain sends users and uploaders that chose it back to the primary for new uploads. The primary cannot be removed while it is primary.

## File route

The admin file route (the `/i` in `https://i.example.com/i/<name>`) is the path of every link. Changing the file route makes every existing link on the old route stop working (404). New uploads use the new route. The Admin page asks you to confirm before it saves a new route.

## Rate limits

Upload limiting is on by default: 10 uploads per 60 seconds, counted per user. Admins bypass it. A split upload counts once, when it is created. An address on the allow list skips the upload limit. Over the limit, Vectr answers 429 with "Too many uploads. Try again in N seconds."

Link guessing is separate. After 60 misses on file links (the file route and `/raw/`) in a minute, that address gets 429 on both for the rest of the minute. Only names that don't exist count as misses. A real link that has expired or used up its views answers 404 without counting while its file record still exists; once cleanup has deleted the record, requests for it count like any unknown name. The client address comes from the trusted-proxy rule in `.env`.

Sign-in is limited too. After 5 wrong passwords for one username from one address, that pair waits 1 minute, doubling up to 15 minutes. After 10 wrong passwords for one username from any addresses, that username waits 1 minute, doubling up to 5 minutes (short, so guessing from many addresses cannot lock the owner out for long). After 20 failed sign-ins from one address in a minute (any usernames), that address waits out the minute. IPv6 clients are counted per /64 here, for file unlock and registration, and for link guessing. Password checks run a few at a time (one per CPU); when all are busy for a second, sign-in, registration, file unlock and password change answer 429 "Too many sign-in attempts. Try again in a moment." Registration checks the invite before hashing the password. Invite links use the primary domain (Admin → Domains), not the address the admin happened to use.

A request body that stops arriving for 2 minutes is cut off (a slow but steady upload of any size is not), and an idle keep-alive connection closes after 2 minutes.

## Exports

**Exports** builds a zip of your files in the background. You can leave the page. The list shows Queued, Building, Ready, or Failed, plus the size, the date, and any error. Download and Delete are on that row. One export runs at a time; starting another answers "An export is already running." Deleting one that is still running answers "An export is still running." A finished export is kept for 7 days, then removed. The zip holds the files and `files.json`, including each file's expiry, view limit, view count, password hash, and keep-original-name flag.

## Server actions

Admins, on **Admin → Actions**:

- **Clear zero-byte files** deletes files recorded as 0 bytes that are also empty (or gone) on disk, after you confirm. A file whose record says 0 bytes but whose disk copy is not empty is kept and listed; run **Re-check file sizes** to correct its record.
- **Clear temp files** deletes leftovers in the temp folder older than one hour. An upload in progress and a building export are left alone.
- **Re-check file sizes** reads each file's size from disk and corrects the record. Files missing from disk can be listed, and their records can be deleted.
- **Generate thumbnails** queues missing or failed thumbnails, or redoes all of them, in the background.

## Imports

**From Vectr.** On **Exports → Import**, choose a Vectr export zip. The zip size is not limited, but the size of each file inside it is. Files over the limit, with a disabled extension, already present, or already expired are skipped and listed with the reason. The page shows the upload's progress, then the job: imported count, skipped items, and any note. One import at a time. If one is already unfinished, or there is not enough disk space, the page shows the server's refusal, including "too many files" when the zip is over the entry limit. If the unpacked files would take more than the free disk space (leaving 1 GiB spare), the job stops there with "There isn't enough free disk space to finish this import." and keeps the files imported so far.


Importing is for moving between servers. File names are unique across the whole server, so importing an export into another account on the same server skips every file as already present.

**From Zipline.** Admins use **Admin → Imports**. The uploads folder must be inside `/import` in the container, or inside `VECTR_IMPORT_ROOT` when that is set (the default is `/import`). Mount it read-only, for example under the `vectr` service:

```yaml
- /path/to/zipline/uploads:/import/zipline:ro
```

Run a dry run first, then the real import. Zipline's data is not modified. The same import is also available as `bash scripts/zipline-import.sh` (see below).

## Updating

Every push to `main` is tested on GitHub and, when the tests pass, published as `ghcr.io/erebuste/vectr:latest`
(plus `sha-<commit>`; a git tag `v1.2.3` also publishes `1.2.3` and `1.2`). `compose.yml` uses that image by default:

```bash
docker compose pull && docker compose up -d   # or Dockge's Update button
```

Building on the server instead (`VECTR_IMAGE=vectr:local`): `git pull && docker compose up -d --build`. To pin a version, set
`VECTR_IMAGE` to a `sha-…` or version tag; to roll back, set it to the previous one and run the same two commands.

The image is public (the repo is not), so pulling needs no `docker login`. If the package is ever made private, sign in
once with a classic token that has only `read:packages`; under Dockge, that login must reach Dockge's own container.

Database changes apply by themselves at start, forward only, so a rollback across a database change needs the backup
from before the update (`bash scripts/export.sh`). There are no other manual steps.

## Moving hosts

On the old host, with the stack running:

```bash
bash scripts/export.sh vectr-backup.tar.gz
```

The export briefly takes Vectr offline (the `vectr` service is stopped while the dump and archive are made, so no upload or
delete can make them disagree, and started again afterwards even if the export fails; the database service stays up). The
archive is private (mode 600), holds a `pg_dump` of the database plus `data/files`, `data/thumbs` and `data/previews`, and
the script never overwrites an existing file. On the new host, `git clone` Vectr (or copy the checkout; the image is
pulled from ghcr.io, or built from the `Dockerfile` with `VECTR_IMAGE=vectr:local`), put your `.env` in it,
copy the archive over, then:

```bash
bash scripts/import.sh vectr-backup.tar.gz
```

It first makes sure the vectr image exists (building it from the checkout if needed) and refuses, changing nothing, if
there is none, if `data/files` already holds files or cannot be inspected, or if the database already has users; otherwise
it restores both and starts the stack. Users, settings and every link come back as they were (sign in with the old passwords).
`bash scripts/test-roundtrip.sh` runs the whole thing on a throwaway stack and prints `ROUNDTRIP OK`. The scripts need only
docker and bash (the test also curl and sha256sum).

## Moving from Zipline v4 (tested with 4.3.2 and 4.8.3)

Zipline's data is only ever read. Links made with Zipline's URL shortener will not work in Vectr.

1. Leave Zipline running.
2. Set `VECTR_PORT=8201` in `.env` and start Vectr (`docker compose up -d`).
3. Check that it is up: `curl http://<server>:8201/healthz` (do not sign in over plain `http`: the cookie is `Secure`; an SSH tunnel to `localhost:8201` works for signing in).
4. `bash scripts/zipline-import.sh <zipline db container> <zipline uploads folder> <your username> --dry-run` and read the report.
5. Run it again without `--dry-run`.
6. Check five old links against port 8201, for example `curl -I http://<server>:8201/i/<name>`.
7. Stop uploading, then run the import once more to pick up anything new.
8. In Nginx Proxy Manager change the forward port from 8200 to 8201.
9. Check an old link on `https://i.example.com`, and upload from ShareX with the new config.
10. To go back, change the port back to 8200.

Leave Zipline's containers stopped but not removed, and its data untouched, until you are satisfied. The script dumps
Zipline's database (user and database `zipline`; override with `ZIPLINE_DB_USER` and `ZIPLINE_DB_NAME`) into a database named
`zipline` on Vectr's own Postgres and imports from that copy; the uploads folder is mounted read-only.

## Map of the code

- `cmd/vectr/main.go`: entry point, subcommands `serve` (default) and `import-zipline`.
- `internal/config`: environment parsing. `internal/db`: connection and the embedded forward-only migrations in `internal/db/migrations`.
- `internal/store`: all SQL. `internal/storage`: the data folder (files, thumbs, previews, tmp).
- `internal/httpapi`: routes, auth, uploads (single and split), serving links, text viewer, files, stats, admin, uploaders, background exports and imports.
- `internal/thumb`: ffmpeg thumbnails and previews. `internal/janitor`: expiry and stale-upload cleanup. `internal/zipline`: the importer.
- `web/`: the React panel (`npm run build` writes `web/dist`, which `web/embed.go` embeds into the binary).
- `Dockerfile` (panel, then Go binary, then Alpine runtime with ffmpeg), `scripts/docker-entrypoint.sh` (chowns `/data`, drops to the `vectr` user), `compose.yml`.
- Tests: `bash scripts/test.sh ./...` runs the Go tests in Docker (Postgres and ffmpeg included); `cd web && npm test` for the panel.

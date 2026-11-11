# Zipline Parity Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add upload options, live server settings, domains, per-uploader configs, rate limits, background exports, server actions and panel imports to Vectr.

**Architecture:** A cached, database-backed `ServerSettings` read on every request makes admin settings live. Uploads resolve their options through one function (upload → uploader → user defaults → server defaults) and `finalize` applies naming, filtering, GPS removal and conversion in a fixed order. A small in-process job runner handles exports, server actions and imports, with state in Postgres so the panel can list it.

**Tech Stack:** Go (net/http, pgx/v5), Postgres 17, ffmpeg, React + TypeScript + shadcn, Vitest — no new dependencies unless a task says why.

**Spec:** `docs/superpowers/specs/2026-11-11-zipline-parity-design.md` (on top of `docs/superpowers/specs/2026-11-10-vectr-design.md`).

## Global Constraints

- An option or setting never makes an upload fail unexpectedly: failed conversion or GPS removal stores the file as uploaded. Admin-configured refusals explain themselves in JSON `error`.
- Existing links keep working, except after an admin changes the route (old route then 404s, as the owner decided). Zipline's data is never modified.
- Admin settings take effect without a restart. Env vars only seed first start.
- Name formats `random|date|filename|gfycat`; convert `off|png|jpg|webp`; keep-name `on|off`. Defaults: route `/i`, random length 8 (4–32), date pattern `YYYY-MM-DD_HH-mm-ss`, Gfycat 2 adjectives (1–5) with separator `-` (one of `""`, `-`, `_`, `.`), default convert target `png`, assume MIME on, GPS removal off, rate limit on at 10 per 60 s with admin bypass, link-guess limit 60 misses per minute.
- Option resolution order: upload (form or headers) → uploader settings (token uploads) → user defaults (App for token, Manual for session) → server defaults.
- Headers: `X-Vectr-Name-Format`, `X-Vectr-Convert`, `X-Vectr-Keep-Name`, `X-Vectr-Domain`, and `X-Vectr-Expires: never`. A bad value → 400 `"<Header> is not valid."` (e.g. `"X-Vectr-Domain is not valid."`).
- Exact refusal texts: `"Files ending in .<ext> are not allowed on this server."` (400), `"Too many uploads. Try again in N seconds."` (429), `"Too many requests. Try again in N seconds."` (429, link guessing).
- Forward-only migrations numbered from `0003_`; Go tests via `bash scripts/test.sh`, web via `cd web && npm test && npm run build` (restore `web/dist/.gitkeep` afterwards).

## Review Focus

1. A setting changed while uploads are in flight: each upload uses one consistent settings snapshot from start to finish. (Task 1)
2. The owner's existing ShareX token after the upgrade keeps uploading with today's behaviour (random names, no conversion, primary domain). (Task 4)
3. A route change that collides with a panel page or `/api` is refused; old-route requests 404 and are never served as the panel. (Task 3)
4. GPS removal on a JPEG with no EXIF, a PNG with an eXIf chunk, and a truncated JPEG: files stay byte-identical apart from the GPS block; a malformed file is stored untouched. (Task 7)
5. Two exports for one user at once → the second is refused; a crash mid-export leaves a "failed" row after restart, not "building" forever. (Task 11)

---

### Task 1: Live server settings

**Files:** Create `internal/store/serversettings.go`. Modify `internal/httpapi/admin.go` (`getSettings`/`putSettings`), `internal/httpapi/server.go`, callers of `Setting("max_upload_bytes")`. Test `internal/httpapi/serversettings_test.go`.

**Interfaces:**
- `store.ServerSettings{Route string; RandomLength int; AssumeMime, StripGPS bool; DisabledExt []string; MaxUploadBytes int64; DefaultExpiration, NameFormat, DatePattern string; WordCount int; WordSeparator, Convert string; RateLimit RateLimitSettings}` and `RateLimitSettings{Enabled, AdminBypass bool; Max, WindowSeconds, GuessMax int; AllowList []string}`, JSON camelCase, stored in the existing `settings` table. `(*Store) ServerSettings(ctx) (ServerSettings, error)` (Global Constraints defaults for missing keys), `(*Store) SetServerSettings(ctx, ServerSettings) error`.
- `(s *server) settings(ctx) store.ServerSettings`: in-memory cache, invalidated by `putSettings`; handlers read it once per request. `validateServerSettings(store.ServerSettings) string` returns the first problem text or "".
- `GET/PUT /api/admin/settings` carry every field; `linkBaseUrl` moves to Task 2.
- [ ] **Step 1: Failing tests:** `TestServerSettingsDefaults` (fresh server → Global Constraints defaults), `TestServerSettingsRoundTrip`, `TestServerSettingsValidation` (random length 3 and 33, word count 0 and 6, separator `x`, date pattern containing `/`, convert `jxl`, name format `uuid`, window 0, allow-list entry `nope` → 400 each, nothing saved), `TestServerSettingsLive` (PUT max size 5 → next 6-byte upload 413 without restart), `TestServerSettingsAdminOnly`.
- [ ] **Step 2:** `bash scripts/test.sh ./internal/httpapi/ -run ServerSettings` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bash scripts/test.sh ./...` → PASS.
- [ ] **Step 5:** Commit `feat: live server settings`.

### Task 2: Domains

**Files:** Create `internal/store/domains.go`, migration `0003_domains.sql`, `internal/httpapi/domains.go`. Modify every `Setting("link_base_url")` caller (`upload.go`, `chunked.go`, `files.go`, `auth.go`, `admin.go`). Test `internal/httpapi/domains_test.go`.

**Interfaces:**
- Migration: `CREATE TABLE domains (origin text PRIMARY KEY, is_primary boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now()); CREATE UNIQUE INDEX domains_one_primary ON domains (is_primary) WHERE is_primary; ALTER TABLE users ADD COLUMN default_domain text REFERENCES domains ON DELETE SET NULL;` then insert the existing `link_base_url` setting as the primary and delete that key. `SeedSettings` seeds the primary domain instead of `link_base_url`.
- `(*Store) Domains`, `AddDomain`, `RemoveDomain` (refuses the primary with `store.ErrPrimary`), `SetPrimary`, `SetUserDomain`. `(s *server) linkBase(ctx, user store.User, override string) (string, error)`: override if listed, else the user's default if listed, else the primary. Link = `linkBase + settings.Route + "/" + name`.
- Routes: admin `GET /api/admin/domains`, `POST /api/admin/domains {origin}`, `DELETE /api/admin/domains/{origin}` (URL-encoded), `POST /api/admin/domains/primary {origin}`; session `PUT /api/me/domain {origin|null}`; `/api/me` returns `domains` and `domain` (effective) instead of `linkBaseUrl`. Origin validation = today's linkBaseUrl rule.
- [ ] **Step 1: Failing tests:** `TestDomainsUpgradeKeepsLinkBase`, `TestUploadUsesUserDefaultDomain`, `TestUploadDomainHeaderOverride` (listed → used; unlisted → 400 `"X-Vectr-Domain is not valid."`), `TestRemoveDomainFallsBackToPrimary`, `TestCannotRemovePrimary`, `TestDomainValidation`, `TestFilesListUrlUsesUserDomain`.
- [ ] **Steps 2–5:** run → FAIL; implement; `bash scripts/test.sh ./...` → PASS; commit `feat: multiple domains`.

### Task 3: Configurable route

**Files:** Modify `internal/httpapi/server.go`, `internal/httpapi/panel.go` (`panelExcluded`), `internal/httpapi/serve.go`, `internal/httpapi/admin.go` (route validation). Test `internal/httpapi/route_test.go`.

**Interfaces:**
- The file routes stop being registered as `/i/{name}`: an outer handler (beside `panelFallback`) matches `GET|HEAD|POST <route>/<name>` against the current `settings.Route` and calls the existing `serveFile` / `unlockFile` with that name (pass the name explicitly instead of `r.PathValue`). `panelExcluded(p, route string)`. Validation refuses `/api`, `/raw`, `/assets`, `/healthz`, `/login`, `/register`, `/files`, `/upload`, `/stats`, `/settings`, `/admin`, `/exports`, `/uploaders`.
- The unlock cookie's `Path` follows the route.
- [ ] **Step 1: Failing tests:** `TestRouteChangeServesNewRoute` (PUT route `/f` → a new upload's link is `/f/<name>` and works; `/i/<name>` → 404 "Not found."), `TestRouteChangeOldRouteNotPanel`, `TestRouteReservedRefused`, `TestRoutePasswordCookiePath`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: configurable file route`.

### Task 4: Uploaders

**Files:** Create `internal/store/uploaders.go`, migration `0004_uploaders.sql`, `internal/httpapi/uploaders.go`. Modify `internal/httpapi/auth.go` (`requireUploader`), `internal/testutil/testutil.go` (`AdminToken`, `NewUser` use the Default uploader). Test `internal/httpapi/uploaders_test.go`.

**Interfaces:**
- Migration: `CREATE TABLE uploaders (id bigserial PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, name text NOT NULL, token_hash bytea NOT NULL UNIQUE, settings jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now(), last_used_at timestamptz); INSERT INTO uploaders (user_id, name, token_hash) SELECT id, 'Default', token_hash FROM users WHERE token_hash IS NOT NULL; ALTER TABLE users DROP COLUMN token_hash;`
- `store.UploaderSettings{NameFormat, Convert, Domain, Expires, PasswordHash string; KeepName *bool; MaxViews *int}` (empty or nil = "Default"). `(*Store) CreateUploader(ctx, userID int64, name string, s UploaderSettings) (Uploader, string, error)` (returns the token once), `UploaderByToken(ctx, token string, now time.Time) (Uploader, User, error)` (also sets `last_used_at`), `ListUploaders`, `UpdateUploader`, `DeleteUploader` — all scoped to the user.
- `requireUploader` stores the uploader in the request context; `uploaderFrom(r) (store.Uploader, bool)`.
- Routes (session): `GET /api/me/uploaders`, `POST /api/me/uploaders {name, settings}` → 201 `{uploader, token}`, `PATCH /api/me/uploaders/{id}`, `DELETE /api/me/uploaders/{id}`. `POST /api/me/token` is removed. A password in settings arrives as plain text and is stored hashed.
- [ ] **Step 1: Failing tests:** `TestUpgradeTokenBecomesDefaultUploader` (apply migrations up to 0003 on a fresh DB, set a token the old way, apply 0004 → that token still uploads), `TestUploaderTokensIndependent`, `TestUploaderLastUsed`, `TestUploaderOtherUser404`, `TestUploaderPasswordStoredHashed`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: uploaders with their own tokens`.

### Task 5: Option resolution and user defaults

**Files:** Create `internal/store/prefs.go`, migration `0005_user_defaults.sql` (`ALTER TABLE users ADD COLUMN upload_defaults jsonb NOT NULL DEFAULT '{}'; ALTER TABLE files ADD COLUMN keep_name boolean NOT NULL DEFAULT false;`), `internal/httpapi/options.go`. Modify `upload.go` (`UploadOptions`, `parseOptions`), `chunked.go`. Test `internal/httpapi/options_test.go`, `internal/httpapi/options_internal_test.go`.

**Interfaces:**
- `store.UploadDefaults{NameFormat, Convert string; KeepName *bool}` ("" / nil = server default); `store.UploadPrefs{App, Manual UploadDefaults}`; `(*Store) UploadPrefs`, `SetUploadPrefs`. Routes `GET/PUT /api/me/upload-defaults`; invalid → 400 `"Those upload defaults are not valid."`.
- `UploadOptions` gains `NameFormat, Convert, Domain string; KeepName bool`. `(s *server) resolveOptions(r *http.Request, st store.ServerSettings) (UploadOptions, string)` applies the Global Constraints order field by field (uploader also supplies expiry, max views, password); the server's `DefaultExpiration` applies when no layer set an expiry and the upload did not send `never`. `POST /api/upload` and split create both use it; split create stores the resolved options.
- [ ] **Step 1: Failing tests:** `TestResolveOrder` (table: each field set at only one of the four layers wins accordingly), `TestResolveManualVsApp`, `TestDefaultExpirationApplied`, `TestExpiresNeverOverridesDefault`, `TestBadOptionHeaders`, `TestSplitUploadCapturesOptions` (change defaults between create and complete → created values used), `TestUploadDefaultsRoutes`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: option resolution and user defaults`.

### Task 6: Name formats

**Files:** Create `internal/httpapi/naming.go`, `internal/httpapi/words.go` (≥ 100 adjectives and ≥ 100 animals, lowercase ASCII). Modify `finalize`. Test `internal/httpapi/naming_test.go`.

**Interfaces:**
- `fileNameStem(original string) (string, bool)`: spaces → `-`; reject any rune outside `[A-Za-z0-9._-]`; collapse `-`; trim `-`, `_`, `.`; cut to 64 bytes; empty → false.
- `formatDate(t time.Time, pattern string) string` with tokens `YYYY MM DD HH mm ss`, `t` in `time.Local` (follows `TZ`).
- `gfycatName(n int, sep string) string`: n distinct adjectives + an animal; empty sep → CamelCase.
- `(s *server) candidateName(format, original, ext string, try int, st store.ServerSettings) string`: random uses `RandomLength`; date and filename append `-` + 4 random `[A-Za-z0-9]` when `try > 0`; random and gfycat pick anew; filename falls back to random. `finalize` allows 10 tries.
- [ ] **Step 1: Failing tests:** `TestFileNameStem` (`My Trip.mp4`→`My-Trip`; `снимок.png`→false; `  .png`→false; `---.jpg`→false; 100 chars→64), `TestFormatDate` (2026-11-11T13:04:05Z, default pattern → `2026-11-11_13-04-05`), `TestGfycatShapes` (`-`, n=2 → `^[a-z]+(-[a-z]+){2}$`; `""` → `^([A-Z][a-z]+){3}$`), `TestRandomLengthSetting`, `TestUploadFilenameClash`, `TestUploadDateClash`, `TestUploadNonEnglishFallsBack`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: name formats`.

### Task 7: Upload filters — disabled extensions, MIME rule, GPS removal

**Files:** Create `internal/gps/gps.go` and `internal/gps/testdata/` (JPEG with GPS EXIF, JPEG without EXIF, PNG with an eXIf GPS chunk, WebP with EXIF GPS, truncated JPEG). Modify `upload.go` (`DetectMime`, `finalize`), `chunked.go` (extension check at create). Test `internal/gps/gps_test.go`, `internal/httpapi/filters_test.go`.

**Interfaces:**
- `gps.Strip(path string) (changed bool, err error)`: rewrites the file (temp + rename) with the GPS IFD pointer and entries removed or zeroed in JPEG APP1 Exif, PNG eXIf and WebP EXIF; every byte outside the EXIF block unchanged; no EXIF → `false, nil`; malformed → error and the file untouched. Standard library only (a small TIFF walk).
- `DetectMime(path, name string, assumeMime bool) (string, error)`: true = today's order (extension first); false = sniff first, extension only when sniffing returns `application/octet-stream`.
- Disabled extensions (case-insensitive, leading dot ignored) checked on `POST /api/upload` as soon as the part's file name is read, and on split create.
- [ ] **Step 1: Failing tests:** `TestStripJPEG` (GPS gone on re-parse; bytes outside the EXIF segment equal; still decodes), `TestStripNoExif`, `TestStripPNG`, `TestStripWebP`, `TestStripTruncated` (error; file byte-identical), `TestUploadStripsGPSWhenOn`, `TestUploadKeepsGPSWhenOff`, `TestDisabledExtension` (list `EXE, .bat` refuses `a.Exe` and `b.BAT` with the exact text; split create refused too), `TestAssumeMimeOff` (PNG bytes named `a.txt` → kind image when off, text when on).
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: upload filters and GPS removal`.

### Task 8: Image conversion

**Files:** Create `internal/convert/convert.go` and `internal/convert/testdata/` (`photo.webp`, `broken.webp` = text bytes). Modify `finalize`, `server.go` (`Deps.Convert`). Test `internal/convert/convert_test.go`, additions to `upload_test.go`.

**Interfaces:**
- `convert.Image(ctx context.Context, src, dstDir, target string) (string, error)`: ffmpeg `-nostdin -hide_banner -loglevel error -i <src> -frames:v 1` (+ `-q:v 2` for jpg, `-quality 90` for webp) into a temp file in `dstDir`; 60 s timeout with `WaitDelay`; temp removed on error. `Deps.Convert` seam (nil → `convert.Image`).
- `finalize` order: detect MIME → GPS strip (if on, images) → convert (target not off, kind image, MIME ≠ target) → on success swap temp, extension, MIME, size and `OriginalName`'s extension → name → insert.
- [ ] **Step 1: Failing tests:** `TestImageWebpToPNG`, `TestImageBroken`, `TestImageTimeout`, `TestUploadConvertsWebp` (link `.png`, GET `image/png`, original name `photo.png`), `TestUploadConvertFailureKeepsOriginal` (seam errors → 200, `.webp`, same bytes), `TestUploadConvertSkips` (gif, mp4, already-png: seam not called).
- [ ] **Step 3 addition:** build the production image (`docker compose build`) and run a real HEIC and AVIF through the same ffmpeg command inside it; record which work in the task report for Task 15's README.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: convert images on upload`.

### Task 9: Keep original name

**Files:** Modify `internal/store/files.go` (`KeepName` on `File` and `NewFile`, columns), `finalize`, `internal/httpapi/serve.go`. Test additions to `serve_test.go`.

**Interfaces:** `contentDisposition(disposition, name string) string` via `mime.FormatMediaType`. `serveBytes`: `KeepName` → `inline` with the original name on the file route and `/raw/`; `?download=1` → `attachment` with the original name; otherwise unchanged.
- [ ] **Step 1: Failing tests:** `TestKeepNameHeader`, `TestKeepNameNonASCII` (`снимок "1".png` round-trips through `mime.ParseMediaType`; no CR/LF), `TestKeepNameOff`, `TestKeepNameRawDownload`, `TestKeepNameConverted` (`photo.png`).
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: keep original name`.

### Task 10: Rate limits

**Files:** Create `internal/httpapi/ratelimit.go`. Modify `upload.go`, `chunked.go` (create only), the file-route handler from Task 3. Test `internal/httpapi/ratelimit_test.go`.

**Interfaces:** `windowLimiter` (fixed window per key, in memory, mutex, idle keys swept; clock from `Deps.Now`) with `Allow(key string, max int, window time.Duration) (bool, time.Duration)`. Upload key = user id; bypass for admins when `AdminBypass`, and for a client IP (existing `clientIP`) inside `AllowList` (IPs or CIDRs). Link guessing counts only 404 replies on the file route per client IP; after `GuessMax` misses within 60 s every file-route request from that IP gets 429 until the window ends. Settings read live.
- [ ] **Step 1: Failing tests:** `TestUploadRateLimit` (max 2 per 60 s: third → 429 with the exact text and N; clock +61 s → allowed), `TestUploadRateLimitAdminBypass`, `TestUploadRateLimitAllowList` (CIDR), `TestSplitCountsOnce`, `TestRateLimitDisabled`, `TestLinkGuessLimit` (60 misses → the next request, even for a real file, 429; real-file hits don't count), `TestRateLimitLiveChange`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: rate limits`.

### Task 11: Background jobs and exports

**Files:** Create `internal/jobs/jobs.go`, `internal/store/jobs.go`, migration `0006_jobs.sql`, `internal/httpapi/exports.go`. Modify `export.go` (zip writer reused, `files.json` extended), `internal/janitor/janitor.go` (expire exports), `cmd/vectr/main.go` (start the runner; mark stale `queued`/`running` jobs failed at start). Test `internal/jobs/jobs_test.go`, `internal/httpapi/exports_test.go`.

**Interfaces:**
- Migration: `CREATE TABLE jobs (id bigserial PRIMARY KEY, user_id bigint REFERENCES users ON DELETE CASCADE, kind text NOT NULL, state text NOT NULL CHECK (state IN ('queued','running','done','failed')), params jsonb NOT NULL DEFAULT '{}', result jsonb NOT NULL DEFAULT '{}', error text, file text, size bigint, created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz);`
- `jobs.Runner`: `Register(kind string, fn func(ctx context.Context, j store.Job) (any, error))`, `Start(ctx, kind string, userID *int64, params any) (store.Job, error)` (`jobs.ErrBusy` when that user already has a queued or running job of that kind), `Run(ctx)`, `Wait()` (tests).
- Export job writes `DATA_DIR/exports/<job id>.zip` with the existing zip code; `files.json` entries gain `expiresAt, maxViews, views, passwordHash, keepName`. Routes (session): `POST /api/exports` → 202 job (409 `"An export is already running."`), `GET /api/exports`, `GET /api/exports/{id}/download` (attachment `vectr-export-<user>-<date>.zip`), `DELETE /api/exports/{id}`. `GET /api/export` is removed. The janitor deletes finished exports older than 7 days.
- [ ] **Step 1: Failing tests:** `TestRunnerOneAtATimePerUser`, `TestRunnerStaleJobsMarkedFailed`, `TestExportLifecycle` (start → Wait → listed done with size → download has files and `files.json` with protections → delete removes the file), `TestExportDiskFull` (seam: write fails with ENOSPC → failed with "The server is out of disk space.", no partial file), `TestExportExpiresAfter7Days`, `TestExportOtherUser404`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: background exports`.

### Task 12: Server actions

**Files:** Create `internal/actions/actions.go`, `internal/httpapi/actions.go`. Modify `internal/thumb/thumb.go` if a requeue helper is needed, `internal/janitor/janitor.go` (share the temp rules). Test `internal/actions/actions_test.go`, `internal/httpapi/actions_test.go`.

**Interfaces:** Job kinds `clear-zero`, `clear-temp`, `requery-size` (params `{deleteMissing bool}`), `thumbnails` (params `{all bool}`), each returning `{count int, items []string}`. Routes (admin): `GET /api/admin/actions/zero-files` (count preview), `POST /api/admin/actions/{kind}` → 202 job, `GET /api/admin/actions` (recent jobs with results). Clear-temp removes only `TmpDir` entries older than 1 h that are neither an upload with a row nor a running export.
- [ ] **Step 1: Failing tests:** `TestClearZero` (two 0-byte rows and one normal → 2 removed with their files), `TestClearTempKeepsLiveWork` (old orphan removed; fresh temp file and a live upload folder kept), `TestRequerySize` (wrong size corrected; missing file listed; with deleteMissing its row removed), `TestThumbnailsMissingVsAll`, `TestActionsAdminOnly`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: server actions`.

### Task 13: Imports from the panel

**Files:** Create `internal/vectrimport/import.go`, `internal/httpapi/imports.go`. Modify `internal/zipline/import.go` only if a report sink is needed (no behaviour change). Test `internal/vectrimport/import_test.go`, `internal/httpapi/imports_test.go`.

**Interfaces:**
- Vectr import: the zip goes up through the existing split-upload routes with `X-Vectr-Purpose: import` at create, which skips the size limit for the zip and naming/conversion, and on complete starts job `import-vectr` instead of creating a file. `vectrimport.Import(ctx, zipPath string, userID int64, st *store.Store, sg *storage.Storage, settings store.ServerSettings) (Report, error)`: each entry is skipped with a reason when its name is taken or unsafe, it is over `MaxUploadBytes`, its extension is disabled, or it is already expired; otherwise copied (temp + rename) and inserted with its `CreatedAt`, protections and `KeepName` from `files.json` (absent fields → none). The uploaded zip is deleted after the job.
- Zipline import: `POST /api/admin/imports/zipline {databaseUrl, uploadsDir, user, dryRun}` → 202 job `import-zipline` calling `zipline.Import` (its lock still applies); `GET /api/admin/imports` lists import jobs with their reports. The database URL is never echoed back or logged.
- [ ] **Step 1: Failing tests:** `TestVectrImportRoundTrip` (export a user with a password-protected and an expiring file → import into a fresh user on another DB → same names, dates and protections), `TestVectrImportSkips` (taken, over limit, disabled extension, expired → listed reasons), `TestVectrImportOldZipNoProtections`, `TestImportZipNotSizeLimited`, `TestZiplineImportFromPanel` (uses the zipline test schema; dry run writes nothing; real run imports), `TestZiplineImportAdminOnly`, `TestZiplineImportUrlNotEchoed`.
- [ ] **Steps 2–5:** FAIL; implement; full suite → PASS; commit `feat: imports from the panel`.

### Task 14: Panel — admin pages

**Files:** Modify `web/src/pages/Admin.tsx` (sections), create `web/src/pages/admin/{FilesSettings,Domains,RateLimit,ServerActions,Imports}.tsx`, `web/src/lib/settings.ts`. Test `web/src/lib/settings.test.ts`.

**Interfaces:** `parseExtList(s: string): string[]` (comma split, trim, lowercase, strip a leading dot, drop empties) and `formatExtList(list: string[]): string`. Pages use the Task 1–3, 10, 12 and 13 routes; the route field shows "Changing this breaks every existing link." and asks for confirmation before saving a changed route; server `error` texts appear beside fields; running jobs are polled every 2 s.
- [ ] **Step 1: Failing tests:** `parseExtList(" .EXE, bat ,,sh")` → `["exe","bat","sh"]`; `formatExtList(["exe","bat"])` → `"exe, bat"`.
- [ ] **Steps 2–5:** `npm test` → FAIL; implement; `npm test && npm run build` and `bash scripts/test.sh ./...` → PASS; commit `feat(web): admin settings, domains, rate limit, actions, imports` with owner-to-check items in the body.

### Task 15: Panel — user pages, uploaders, exports, README

**Files:** Modify `web/src/pages/Settings.tsx` (upload defaults in two groups, default domain), `web/src/pages/Upload.tsx` (name format, convert, keep name, domain per batch, initialised from the Manual defaults), `web/src/lib/upload.ts`, `web/src/App.tsx`, `web/src/components/Layout.tsx`; create `web/src/pages/Uploaders.tsx`, `web/src/pages/Exports.tsx`. Modify `README.md` (options, headers, uploaders, domains, route warning, rate limits, exports, actions, imports incl. the Zipline uploads volume line, the HEIC/AVIF result from Task 8). Test additions to `web/src/lib/upload.test.ts`.

**Interfaces:** `uploadFile` opts gain `nameFormat?, convert?, keepName?, domain?`, sent as the four headers on `POST /api/upload` and split create; the Upload page always sends them. Uploaders page: list (name, last used), create (name + settings) showing the token once with Copy and "Download ShareX config" (existing `buildSxcu`), edit, delete with confirmation. Exports page: start, list with status, download, delete, polling while building. Settings no longer has the single-token section.
- [ ] **Step 1: Failing test:** `uploadFile sends option headers` (single POST and split create both carry `X-Vectr-Name-Format`, `X-Vectr-Convert`, `X-Vectr-Keep-Name`, `X-Vectr-Domain` with the given values).
- [ ] **Steps 2–5:** `npm test` → FAIL; implement; web tests, build and Go suite → PASS; commit `feat(web): upload options, uploaders and exports` with owner-to-check items in the body (ShareX with two uploaders, a WebP converted to PNG, a "use file name" upload, a keep-name download, a background export).

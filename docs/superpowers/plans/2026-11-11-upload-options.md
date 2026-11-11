# Upload Options Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add name format, image conversion and keep-original-name options to Vectr uploads, with separate saved defaults for app (token) uploads and manual (panel) uploads.

**Architecture:** Per-user defaults live in a jsonb column on `users`; the upload handlers resolve the effective options (defaults for the upload's kind, then `X-Vectr-*` header overrides) and pass them through the existing `UploadOptions` into `finalize`, which picks the name, optionally converts the stored temp file with ffmpeg, and records `keep_name` on the file row. Serving adds `Content-Disposition` for `keep_name` files. The panel edits both defaults on Settings and sends explicit headers from the Upload page.

**Tech Stack:** Go, Postgres (pgx/v5), ffmpeg, React + TypeScript + shadcn, Vitest — all already in the repo.

**Spec:** `docs/superpowers/specs/2026-11-11-upload-options-design.md` (extends `docs/superpowers/specs/2026-11-10-vectr-design.md`).

## Global Constraints

- An option must never make an upload fail; a failed or timed-out conversion stores the original as uploaded.
- Names built from file names are URL-safe: only `[A-Za-z0-9._-]` after spaces become `-`; anything else falls back to random. No transliteration.
- Existing and imported links never change; the Zipline importer is not touched.
- Name formats: `random` (default), `filename`, `gfycat`. Convert: `off` (default), `png`, `jpg`, `webp`. Keep name: default off.
- Header overrides: `X-Vectr-Name-Format: random|filename|gfycat`, `X-Vectr-Convert: off|png|jpg|webp`, `X-Vectr-Keep-Name: on|off`. Bad values → 400 with `"X-Vectr-Name-Format is not a valid name format."`, `"X-Vectr-Convert is not a valid conversion."`, `"X-Vectr-Keep-Name must be on or off."`.
- App uploads = authenticated by the `Authorization` upload token; manual uploads = session cookie. Expiry, view limit and password stay per upload with no saved default.
- Conversion: still images only (kind `image`), ffmpeg, 60 s timeout, JPG/WebP quality ≈ 90, no quality field; an image already in the target format is left alone.
- Schema changes as a new forward-only migration; Go tests via `bash scripts/test.sh`, web tests via `cd web && npm test`.

## Review Focus

1. A file name of only spaces/dots/dashes (`  .png`, `---.jpg`) under `filename` → falls back to random, upload succeeds. (Task 3)
2. Two uploads of `My Trip.mp4` under `filename` → second gets `My-Trip-xxxx.mp4`; the first file is untouched. (Task 3)
3. A corrupt `.webp` with convert=png → upload succeeds, stored as the original `.webp`. (Task 4)
4. `keep_name` with a non-ASCII or quote-containing original name (`снимок "1".png`) → valid `Content-Disposition` with `filename*=UTF-8''…`, no header injection. (Task 5)
5. A split upload created with a token and completed later → uses the app defaults captured at creation. (Task 2)

---

### Task 1: Saved upload defaults (store, migration, API)

**Files:**
- Create: `internal/db/migrations/0003_upload_options.sql`, `internal/store/prefs.go`
- Modify: `internal/httpapi/auth.go` (routes beside `/api/me`), `internal/httpapi/server.go`
- Test: `internal/httpapi/prefs_test.go`

**Interfaces:**
- Produces:
  - Migration: `ALTER TABLE users ADD COLUMN upload_defaults jsonb NOT NULL DEFAULT '{}'; ALTER TABLE files ADD COLUMN keep_name boolean NOT NULL DEFAULT false;`
  - `store.UploadDefaults{NameFormat string (json "nameFormat"); Convert string (json "convert"); KeepName bool (json "keepName")}`; `store.UploadPrefs{App, Manual UploadDefaults}` (json `app`, `manual`).
  - `(*Store) UploadPrefs(ctx, userID int64) (UploadPrefs, error)` — missing fields filled with `random` / `off` / `false`. `(*Store) SetUploadPrefs(ctx, userID int64, p UploadPrefs) error`.
  - Routes (session): `GET /api/me/upload-defaults` → `{"app":{…},"manual":{…}}`; `PUT` same shape → 204; any invalid value → 400 `{"error":"Those upload defaults are not valid."}` and nothing saved.

- [ ] **Step 1: Write the failing tests**
```go
func TestUploadDefaultsStartAsDefaults(t *testing.T) // fresh user GET -> both {"nameFormat":"random","convert":"off","keepName":false}
func TestUploadDefaultsRoundTrip(t *testing.T)       // PUT app {gfycat,png,true}, manual {filename,off,false} -> GET returns exactly that
func TestUploadDefaultsValidation(t *testing.T)      // nameFormat "date" -> 400; convert "jxl" -> 400; previous values unchanged
func TestUploadDefaultsPerUser(t *testing.T)         // user B's GET unaffected by user A's PUT
func TestUploadDefaultsNeedSession(t *testing.T)     // upload token only, no session -> 401
```
- [ ] **Step 2:** Run `bash scripts/test.sh ./internal/httpapi/ -run UploadDefaults`. Expected: FAIL.
- [ ] **Step 3:** Implement the migration, `prefs.go` and the two routes.
- [ ] **Step 4:** Run `bash scripts/test.sh ./...`. Expected: PASS (the migration test counts files in `migrations/`, so 0003 is picked up).
- [ ] **Step 5:** Commit `feat: saved upload defaults`.

### Task 2: Resolve options per upload kind

**Files:**
- Modify: `internal/httpapi/upload.go` (`UploadOptions`, `parseOptions`, upload handler), `internal/httpapi/auth.go` (`requireUploader` marks token uploads), `internal/httpapi/chunked.go` (create)
- Test: `internal/httpapi/options_internal_test.go`, `internal/httpapi/options_test.go`

**Interfaces:**
- Consumes: Task 1 `UploadPrefs`.
- Produces:
  - `UploadOptions` gains `NameFormat string (json "nameFormat,omitempty")`, `Convert string (json "convert,omitempty")`, `KeepName bool (json "keepName,omitempty")`.
  - `parseOptions` also parses the three headers (error texts in Global Constraints); an absent header means no override.
  - `viaToken(r *http.Request) bool` — true when `requireUploader` authenticated by the `Authorization` header (a flag in the request context).
  - `(s *server) resolveOptions(r *http.Request) (UploadOptions, string)` — parse headers, load `UploadPrefs`, start from `App` when `viaToken(r)` else `Manual`, apply overrides; the three fields are always set in the result. `POST /api/upload` and `POST /api/uploads` both use it; the split create stores the resolved options in `uploads.options` as today, so completion uses them.

- [ ] **Step 1: Write the failing tests**
```go
// options_internal_test.go (package httpapi): call resolveOptions with requests built for each auth kind
func TestResolveTokenUsesAppDefaults(t *testing.T)      // app {gfycat,png,true}, manual {filename,off,false}; token -> gfycat,png,true
func TestResolveSessionUsesManualDefaults(t *testing.T) // same prefs; session -> filename,off,false
func TestResolveHeaderOverrides(t *testing.T)           // X-Vectr-Convert: off on a token request -> convert off, others from app
// options_test.go
func TestResolveBadHeaders(t *testing.T)                // each bad header via POST /api/upload -> its exact 400 text, no row
func TestSplitUploadKeepsDefaultsFromCreate(t *testing.T) // token create with app nameFormat filename; change app to random; uploads.options still has filename
```
- [ ] **Step 2:** Run `bash scripts/test.sh ./internal/httpapi/ -run 'Resolve|SplitUploadKeepsDefaults'`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `bash scripts/test.sh ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: resolve upload options per upload kind`.

### Task 3: Name formats

**Files:**
- Create: `internal/httpapi/naming.go`, `internal/httpapi/words.go` (≥ 100 adjectives, ≥ 100 animals; single capitalised ASCII words)
- Modify: `internal/httpapi/upload.go` (`finalize` name loop)
- Test: `internal/httpapi/naming_test.go`, additions in `upload_test.go`

**Interfaces:**
- Consumes: `UploadOptions.NameFormat` (Task 2), `Deps.NewName` (existing random).
- Produces:
  - `fileNameStem(original string) (stem string, ok bool)` — strip the extension per the existing `fileExt` rule; spaces → `-`; reject on any rune outside `[A-Za-z0-9._-]`; collapse runs of `-`; trim leading/trailing `-`, `_`, `.`; cut to 64 bytes; `ok=false` when rejected or empty.
  - `(s *server) candidateName(format, original, ext string, try int) string` — `random`: `s.NewName()+ext`; `filename`: stem+ext on try 0, then stem+`-`+4 random `[A-Za-z0-9]`+ext, random when `!ok`; `gfycat`: two different adjectives + an animal + ext, fresh each try. `finalize` uses it with up to 10 tries.

- [ ] **Step 1: Write the failing tests**
```go
func TestFileNameStem(t *testing.T) // "My Trip.mp4"->"My-Trip"; "a  b.png"->"a-b"; "снимок.png"->!ok; "x y_z.v2.tar.gz"->"x-y_z.v2.tar"; "  .png"->!ok; "---.jpg"->!ok; "Ä.png"->!ok; 100-char stem -> 64 bytes
func TestUploadFilenameFormat(t *testing.T)             // X-Vectr-Name-Format filename, "My Trip.mp4" -> url ends "/i/My-Trip.mp4"
func TestUploadFilenameClash(t *testing.T)              // same upload twice -> second ^…/i/My-Trip-[A-Za-z0-9]{4}\.mp4$; first file's bytes unchanged
func TestUploadFilenameNonEnglishFallsBack(t *testing.T) // "снимок экрана.png" -> /i/[A-Za-z0-9]{8}\.png$
func TestUploadGfycatFormat(t *testing.T)               // -> /i/([A-Z][a-z]+){3}\.png$
```
- [ ] **Step 2:** Run `bash scripts/test.sh ./internal/httpapi/ -run 'Stem|Filename|Gfycat'`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `bash scripts/test.sh ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: name formats`.

### Task 4: Image conversion

**Files:**
- Create: `internal/convert/convert.go`, `internal/convert/testdata/` (small `photo.webp`; `broken.webp` = text bytes; generate with ffmpeg in the test container)
- Modify: `internal/httpapi/upload.go` (`finalize`), `internal/httpapi/server.go` (optional `Deps.Convert`)
- Test: `internal/convert/convert_test.go`, additions in `upload_test.go`

**Interfaces:**
- Produces:
  - `convert.Image(ctx context.Context, src, dstDir, target string) (path string, err error)` — target `png|jpg|webp`; ffmpeg `-nostdin -hide_banner -loglevel error -i <src> -frames:v 1` (+ `-q:v 2` for jpg, `-quality 90` for webp) into a new temp file in `dstDir`; 60 s timeout with `exec.CommandContext` and `WaitDelay`; temp removed on any error.
  - Optional `Deps.Convert func(ctx context.Context, src, dstDir, target string) (string, error)`; nil → `convert.Image`.
  - `finalize`: when `opts.Convert != "off"`, kind is `image`, and the detected MIME isn't already the target (`image/png`, `image/jpeg`, `image/webp`): convert into `Storage.TmpDir()`; on success remove the old temp, continue with the new path, set `ext` to `.png|.jpg|.webp`, re-detect MIME, re-stat size, and replace `OriginalName`'s extension with the new one (so the Files page and keep-name downloads show the real type); on error log and continue with the original untouched.

- [ ] **Step 1: Write the failing tests**
```go
func TestImageWebpToPNG(t *testing.T)                    // output decodes as PNG via image.DecodeConfig; src untouched
func TestImageBrokenInput(t *testing.T)                  // broken.webp -> error; dstDir has no leftover file
func TestImageTimeout(t *testing.T)                      // already-expired ctx -> error promptly
func TestUploadConvertsWebp(t *testing.T)                // convert png, upload photo.webp -> url ends .png; GET Content-Type image/png; original_name "photo.png"
func TestUploadConvertFailureKeepsOriginal(t *testing.T) // Deps.Convert errors -> 200, url ends .webp, bytes equal the upload
func TestUploadConvertSkipsNonImages(t *testing.T)       // convert png on .gif and .mp4 -> Deps.Convert never called
func TestUploadConvertSkipsSameFormat(t *testing.T)      // convert png on .png -> Deps.Convert never called
```
- [ ] **Step 2:** Run `bash scripts/test.sh ./internal/convert/ ./internal/httpapi/ -run 'Image|Convert'`. Expected: FAIL.
- [ ] **Step 3:** Implement. Then check which inputs the production image's ffmpeg decodes: build the image (`docker compose build`) and run a real HEIC and AVIF sample through `convert.Image`'s ffmpeg command inside it; record the result for Task 6's README line.
- [ ] **Step 4:** Run `bash scripts/test.sh ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: convert images on upload`.

### Task 5: Keep original name

**Files:**
- Modify: `internal/store/files.go` (`NewFile.KeepName`, `File.KeepName`, column list and scan), `internal/httpapi/upload.go` (`finalize` sets it from `opts.KeepName`), `internal/httpapi/serve.go` (`serveBytes`)
- Test: additions in `internal/httpapi/serve_test.go`

**Interfaces:**
- Produces: `contentDisposition(disposition, name string) string` via `mime.FormatMediaType` (emits `filename*=utf-8''…` for non-ASCII). `serveBytes`: when `f.KeepName`, `Content-Disposition: inline; <original name>` on `/i/` and `/raw/`, and `?download=1` uses `attachment` with the original name; when not KeepName, behaviour is unchanged.

- [ ] **Step 1: Write the failing tests**
```go
func TestKeepNameHeader(t *testing.T)      // keep on, "Holiday photo.png" -> header disposition "inline", filename "Holiday photo.png" (via mime.ParseMediaType)
func TestKeepNameNonASCII(t *testing.T)    // `снимок "1".png` -> ParseMediaType returns that exact filename; no CR/LF in the header
func TestKeepNameOffNoHeader(t *testing.T) // keep off -> no Content-Disposition on /i/
func TestKeepNameRawDownload(t *testing.T) // text file, keep on, /raw/<name>?download=1 -> "attachment" with the original name
func TestKeepNameConverted(t *testing.T)   // keep on + convert png on photo.webp -> filename "photo.png"
```
- [ ] **Step 2:** Run `bash scripts/test.sh ./internal/httpapi/ -run KeepName`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `bash scripts/test.sh ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: keep original name for downloads`.

### Task 6: Panel and docs

**Files:**
- Modify: `web/src/pages/Settings.tsx` (two groups: "App uploads (ShareX and apps)" and "Manual uploads (this panel)"), `web/src/pages/Upload.tsx` (the three options in the batch form, initialised from the Manual defaults), `web/src/lib/upload.ts`, `README.md` (the options, the header overrides, which convert inputs work per Task 4)
- Test: `web/src/lib/upload.test.ts` additions

**Interfaces:**
- Consumes: Task 1 routes; Task 2 header names and values.
- Produces: `uploadFile` opts gain `nameFormat?: "random"|"filename"|"gfycat"`, `convert?: "off"|"png"|"jpg"|"webp"`, `keepName?: boolean`, sent as `X-Vectr-Name-Format`, `X-Vectr-Convert`, `X-Vectr-Keep-Name` (`on`/`off`) on `POST /api/upload` and `POST /api/uploads`. The Upload page always sends all three.

- [ ] **Step 1: Write the failing test**
```ts
test("uploadFile sends the naming and conversion headers") // {nameFormat:"gfycat",convert:"png",keepName:true}: single POST and split create both carry the three headers with those values
```
- [ ] **Step 2:** Run `cd web && npm test`. Expected: FAIL.
- [ ] **Step 3:** Implement both pages and `upload.ts` with shadcn controls (Select for name format and convert, Switch for keep name); Settings saves with `PUT /api/me/upload-defaults` and shows the server's `error` text. Update the README.
- [ ] **Step 4:** Run `cd web && npm test && npm run build` and `bash scripts/test.sh ./...`. Expected: PASS, build exits 0. Restore `web/dist/.gitkeep` if the build removed it.
- [ ] **Step 5:** Commit `feat: upload options in the panel`, listing in the body as "owner to check": set app defaults to gfycat + png and upload a WebP from ShareX; upload `My Trip.mp4` from the panel with "use file name"; download a keep-name file and check its saved name.

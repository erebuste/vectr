# Vectr — upload options and Zipline's admin features (design)

Date: 2026-11-11. Status: draft, awaiting the owner's approval.
Builds on `docs/superpowers/specs/2026-11-10-vectr-design.md` (the "main design"), built on branch `build/v1`.
**Supersedes** `docs/superpowers/specs/2026-11-11-upload-options-design.md`: everything in that document is
carried over here (sections 3–5 and 7), with the changes the owner asked for afterwards.

Every statement is the owner's decision unless marked **(call)**, meaning the assistant chose it.

## 1. Why

After using the first build, the owner wants the Zipline features they rely on, and settings other
people running Vectr would expect, because Vectr is meant to serve more than one user:

- upload options (name format, convert images, keep original name) with saved defaults;
- several domains, one primary, each user and each uploader able to pick;
- a ShareX uploader generator where every uploader carries its own settings;
- the admin "Files" settings, a rate limit, background exports, server actions and an import page.

Zipline v4.3.2's source was read for what each feature does; where Zipline is buggy or unsafe, Vectr does
the sensible thing instead (noted per section).

## 2. Goals, non-goals, anti-goals

Goals: the features in sections 3–13, each usable from the panel.

Non-goals
- Override file name, folders, URL shortener, Xshare compatibility, UUID names, quality-only compression.
- Importing Zipline v3 exports (Zipline's own "Import Data" format).

Anti-goals (binding, from the main design)
- An option or setting must never make an upload fail unexpectedly. A failed conversion or GPS strip
  stores the file as uploaded **(call)**. Refusals the admin configured (disabled extension, rate limit,
  size limit) are expected and explain themselves.
- Links must keep working — with one owner-approved exception: changing the link route (section 6).
- Zipline's data is never modified.

## 3. Name formats

Applies to new uploads only. Formats:

- **Random**: `[A-Za-z0-9]` characters plus the extension; length is a server setting (default 8).
- **Date**: the upload time in a pattern from the server settings (default `YYYY-MM-DD_HH-mm-ss`)
  **(call: Zipline's default uses `:`, which some systems can't save in a file name; Vectr's default
  uses `-`)**. Pattern tokens: `YYYY MM DD HH mm ss`; any other character in the pattern must be from
  `[A-Za-z0-9._-]` **(call)**. Times in the server's time zone (`TZ`, default UTC) **(call)**.
- **Use file name**: the original name's stem, made link-safe: spaces → `-`; any character outside English
  letters, digits, `-`, `_`, `.` → fall back to random (owner). **(call)** collapse repeated `-`, trim
  leading/trailing `-_.`, cut to 64 characters, keep case; empty → random.
- **Gfycat-style**: N adjectives and an animal joined by a separator — N and the separator are server
  settings (defaults 2 and `-`, e.g. `happy-orange-otter.png`); an empty separator gives CamelCase
  (`HappyOrangeOtter.png`) **(call: separator limited to empty, `-`, `_` or `.`; N from 1 to 5)**.
- A name already taken: random and Gfycat pick again; date and file-name add `-` and 4 random characters.

## 4. Convert images

- Targets: PNG, JPG, WebP **(call: no JXL — browsers and Discord don't show it)**. The owner mostly
  converts WebP / AVIF / HEIC images saved from browsers or phones into PNG.
- Still images only (kind `image`); GIFs, videos, other files untouched; an image already in the target
  format untouched. Done with ffmpeg after the bytes are stored and before the link is made.
- The file's name and its stored original name take the new extension (`photo.webp` → `photo.png`) (owner).
- **(call)** JPG/WebP at a fixed quality of about 90; no quality field. 60 s time limit; on failure the
  original is kept and the upload succeeds.
- HEIC/AVIF support depends on the image's ffmpeg; the builder checks and the README states it.

## 5. Keep original name

On/off. When on, file responses send `Content-Disposition: inline` with the original name (UTF-8 aware),
so downloads save under it while Discord and browsers still show the file inline.

## 6. Server file settings (admin)

All take effect without a restart **(call: Zipline needs one for some)**.

- **Route**: the path files are served under, default `/i`. Must match `^/[a-z0-9-]{1,32}$` and not clash
  with Vectr's own paths (`/api`, `/raw`, `/assets`, `/healthz` and the panel's pages) **(call)**.
  Changing it means links on the old route stop working (owner); the setting says so next to the box
  and asks for confirmation when changed **(call: the confirmation)**. Links handed out afterwards use
  the new route.
- **Random name length**: default 8, allowed 4–32 **(call: bounds)**.
- **Assume MIME types** **(call on the meaning; Zipline's version only matters for clients that send
  no type, and Vectr never trusts the client's type)**: **on** by default = today's behaviour, the
  extension's type wins and content is checked only when the extension says nothing; **off** = the file's
  content is checked first and the extension is used only when the content isn't recognised (stricter
  for misleadingly named files).
- **Remove GPS metadata**: off by default. When on, location data is removed from uploaded JPEG, PNG and
  WebP images before they are stored, without re-encoding the image **(call: GPS only, other metadata
  kept, as in Zipline; no re-encode)**.
- **Disabled extensions**: a list such as `exe, bat, sh`; matching ignores case and a leading dot (fixing
  Zipline's case-sensitive check). Refused with 400 "Files ending in .exe are not allowed on this
  server." Checked on single and split uploads.
- **Max file size**: already exists.
- **Default expiration**: empty by default; when set (same format as `X-Vectr-Expires`, e.g. `30d`), applies
  to uploads that don't set their own; an upload can send `never` to opt out.
- **Name defaults**: default name format, date pattern, Gfycat word count and separator, default conversion
  target (default PNG **(call: the owner converts to PNG)**).

## 7. Saved defaults and per-upload choice

Each upload resolves its options in this order, first set value wins:
1. the upload itself (panel form for that batch, or `X-Vectr-*` headers from an app);
2. the uploader's own settings (section 9) for token uploads;
3. the user's defaults — **App uploads** for token uploads, **Manual uploads** for panel uploads (owner);
4. the server's defaults (section 6).

User defaults cover name format, convert, keep original name and domain; each can be "server default"
**(call)**. Expiry, view limit and password stay per upload (or per uploader), with no user default
**(call)**. Split uploads capture their options when created.

Headers for apps: `X-Vectr-Name-Format: random|date|filename|gfycat`, `X-Vectr-Convert: off|png|jpg|webp`,
`X-Vectr-Keep-Name: on|off`, `X-Vectr-Domain: <a listed domain>`, plus the existing ones; `X-Vectr-Expires`
also accepts `never`. Bad values are refused with a plain-words 400 like the existing headers.

## 8. Domains

- The admin keeps a list of domains, each a full origin such as `https://i.tagged.icu`, and marks one
  primary. The existing link-domain setting becomes the first entry and primary on upgrade.
- Each user may choose their own default from the list (otherwise the primary); each uploader and each
  manual batch may choose one too.
- Files are served on every domain that reaches the server (as today), so switching domains never breaks
  a link; only the address handed out changes.
- Removing a domain: users and uploaders that chose it fall back to the primary for new uploads
  **(call)**. The primary can't be removed while it is primary.

## 9. Uploaders (ShareX generator)

Replaces the single upload token **(call — needed so every uploader can have its own settings without
breaking the others)**:

- A user can create several uploaders, each with a name, its own token, and its own settings: name format,
  convert, max views, domain, keep original name (owner's list; "Default" = fall back to the user's App
  uploads defaults). **(call)** Expiry and password per uploader too, since they are per-upload options.
- Creating one shows its token once and offers the `.sxcu` download, as today. The settings live on the
  server against that token **(call)**, so editing an uploader changes its behaviour immediately without
  re-importing the file into ShareX.
- Each uploader can be renamed, edited, or deleted (its token stops working). The list shows when each was
  last used.
- On upgrade, an existing upload token becomes an uploader called "Default" with all settings on
  "Default", so the owner's current ShareX setup keeps working.
- No "destination type" choice: Vectr's config already covers images, text and files.

## 10. Rate limits (admin)

- **Uploads**: on/off, max uploads per window, window in seconds (really seconds — Zipline mixes this up),
  admin bypass, and an allow list of IP addresses or ranges (working, unlike Zipline v4.3.2). Defaults:
  on, 10 per 60 s, admins bypass **(call: Zipline's defaults)**. Counted per user; a split upload counts
  once, at creation, never per piece. Refusal: 429 "Too many uploads. Try again in N seconds."
- **Link guessing**: repeated "not found" replies on file links from one address are slowed: after 60 misses
  in a minute, that address gets 429 on file links for the rest of the minute **(call: numbers; owner said
  fairly generous)**. Real viewers and Discord never hit misses on real links.
- Addresses come from the existing trusted-proxy rule.

## 11. Background exports

- A user starts an export and can leave the page (owner). The export builds in the background into the
  data folder; the page lists the user's exports with status (building / ready / failed with reason),
  size, and date, with Download and Delete.
- Same contents as today's zip: the files plus `files.json` with their details, which now also carry each
  file's expiry, view limit, view count, password hash and keep-original-name flag, so a restore keeps the
  same protections **(call)**.
- One export at a time per user **(call)**; ready exports are deleted automatically after 7 days
  **(call: they take as much space as the files)**. Disk full → the export fails with that reason and its
  partial zip is removed.
- Replaces the immediate download route **(call)**.

## 12. Server actions (admin)

- **Clear zero-byte files**: shows how many files are recorded as 0 bytes, then deletes those files and
  their rows after confirmation.
- **Clear temp files**: deletes leftovers in the temp folder older than one hour, never an upload in
  progress or a building export (safer than Zipline, which deletes everything) **(call)**.
- **Re-check file sizes**: re-reads every file's real size from disk and corrects the records; files missing
  from disk are listed, with an option to delete their records.
- **Generate thumbnails**: queue missing or failed thumbnails, or redo all; runs in the background.
- **Import data**: section 13.

Long-running actions run in the background and show their result on the page **(call)**.

## 13. Import from the panel

- **From Vectr**: a user uploads a Vectr export zip (section 11). Its files go into that user's account with
  the same names, dates and details (including the protections in section 11); names already taken are
  skipped and listed. Large zips upload in pieces like any big file **(call)**. **(call)** The zip itself
  is not held to the max file size (it is a restore, not one file), but each file inside is; files over
  the limit, with a disabled extension, or already expired are skipped and listed. Zips from before this
  change (no protection fields) import with no protections.
- **From Zipline** (admin): a form with Zipline's database address and its uploads folder path inside the
  Vectr container (the README shows the Compose volume line). Dry run first, then the real import, with the
  same report as the command-line import; runs in the background. Same guarantees as the existing importer:
  same link, same date, Zipline untouched, one import at a time.

## 14. Constraints

- Everything in the main design still binds (Go, Postgres, ffmpeg, one Compose file, forward-only migrations
  applied at start, refusals explained in JSON `error`, streamed uploads).
- Settings are stored in the database; the existing env vars stay as first-start seeds only.
- Tests concentrate on: each name format and clash, conversion success/failure, GPS removal keeping the
  image identical apart from location tags, disabled extensions, option resolution order, uploader tokens
  and upgrade of the old token, domain choice and removal, both rate limits, export lifecycle, each server
  action, and both imports.

## 15. Left to the builder

- Storage of settings, uploaders, exports and job state (new migrations).
- How background jobs are run and reported, within one Vectr process.
- Word lists for Gfycat-style names.
- Panel layout for the admin settings, uploaders, exports and server actions, in the existing style.
- The library or code used to strip GPS tags, within the no-re-encode rule.

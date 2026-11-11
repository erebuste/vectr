# Vectr — more upload options (design)

Date: 2026-11-11. Status: draft, awaiting the owner's approval.
Builds on: `docs/superpowers/specs/2026-11-10-vectr-design.md` (the "main design"), implemented on branch `build/v1`.

Every statement is the owner's decision unless marked **(call)**, meaning the assistant chose it.

## 1. Why

The owner used three of Zipline's upload options and wants them in Vectr:

- **Name format**: random, use file name, Gfycat-style.
- **Convert images**: mostly to turn WebP / AVIF / HEIC images (saved from a browser or phone) into PNG
  so they open and embed everywhere. In Zipline this was the "compression" option; the owner uses it
  to change the file type, not to shrink files.
- **Keep original name**: the link follows the name format, but a download saves under the file's
  original name.

Other Zipline options were discussed and are **not** wanted: override file name (Vectr's links already
always work, whatever the file is called — that was the reason the owner used it), override domain,
folders (removed in the main design), date and UUID name formats.

## 2. Goals, non-goals, anti-goals

Goals
1. The three options above, for both kinds of upload (section 6).
2. Two separate sets of saved defaults: one for app uploads (ShareX, the future Rust client), one for
   manual uploads from the panel.

Non-goals
- Override file name, override domain, folders, date / UUID formats, quality-only compression of
  images that keep their type.
- Converting anything that is not a still image (video, GIF animation, text, other files).

Anti-goals (from the main design, still binding)
- An option must never make an upload fail. If converting fails, the original file is stored as
  uploaded **(call)**.
- A link must always work: a name built from the file name is always URL-safe.
- Existing links (including imported Zipline ones) never change.

## 3. Name format

Applies to new uploads only. Default: **random** (today's behaviour).

- **Random**: 8 characters from `[A-Za-z0-9]` plus the extension, as now.
- **Use file name**: the part of the original name before its extension, made link-safe:
  - spaces become `-`;
  - if what is left contains any character other than English letters, digits, `-`, `_` and `.`,
    the name falls back to **random** (owner's decision: no transliteration);
  - **(call)** repeated `-` collapse to one, leading/trailing `-`, `_`, `.` are trimmed, and the stem
    is cut to 64 characters; an empty stem falls back to random;
  - case is kept as uploaded **(call)**;
  - if the name is already taken, a dash and 4 random characters are added (`My-Trip-x7Kp.mp4`),
    retried until free.
- **Gfycat-style** **(call on the exact form)**: two adjectives and an animal in CamelCase,
  e.g. `HappyOrangeOtter.png`, from word lists built into the binary; on a clash, pick again.
- The extension rule from the main design is unchanged (lower-cased, `^[a-z0-9]{1,10}$` or none),
  except that a converted image takes its new extension (section 4).

## 4. Convert images

Setting: **off** (default), **PNG**, **JPG**, **WebP** **(call: JXL from Zipline's list left out —
browsers and Discord don't show it)**.

- Applies only to still images: kind `image` per the main design. GIFs, videos and everything else
  are stored as uploaded. An image already in the target format is stored as uploaded.
- Done with ffmpeg (already in the image), after the bytes are stored and before the link is made, so
  the link carries the new extension and MIME type.
- **(call)** JPG and WebP use a fixed good quality (about 90); there is no quality field. The owner
  converts to change the type, not to tune size.
- **(call)** A conversion has a time limit (60 s, like thumbnails). On failure or timeout the original
  is kept and the upload succeeds; the reply is the same as a normal upload.
- HEIC/AVIF input depends on what the image's ffmpeg can decode; the builder checks this and states
  in the README which inputs work. Inputs ffmpeg can't read are simply stored as uploaded.
- The stored size is the converted size. The original bytes are not kept.

## 5. Keep original name

Setting: on / off, default **off** **(call)**.

- On: file responses on `/i/<name>` (and `/raw/<name>`) send
  `Content-Disposition: inline; filename*=UTF-8''<original name>` (plus an ASCII `filename=`
  fallback), so a browser's "save as" and downloads use the original name, while Discord and
  browsers still show the file inline. When the image was converted, the original name's extension is
  replaced by the new one **(call)**.
- Off: no `Content-Disposition` header, as today.
- The original name is already stored for every upload; this option only records whether to send it.

## 6. Two sets of defaults

- **App uploads**: any upload authenticated by the upload token (today's ShareX, the future Rust
  client). Uses the user's "App uploads" defaults.
- **Manual uploads**: uploads from the panel's Upload page. The form starts from the user's "Manual
  uploads" defaults and can be changed for one batch before uploading.
- Both sets hold the same three settings: name format, convert images, keep original name. Both are
  saved **on the server per user** **(call: so they follow the owner to any browser; Zipline kept them
  in the browser)**, and edited on the Settings page in two clearly labelled groups.
- Expiry, view limit and password stay per upload only, with no saved default **(call)**.
- **(call)** An app upload may override any of the three for that one upload with request headers
  (`X-Vectr-Name-Format: random|filename|gfycat`, `X-Vectr-Convert: off|png|jpg|webp`,
  `X-Vectr-Keep-Name: on|off`), in the same style as the existing `X-Vectr-*` headers; a bad value is
  refused with a plain-words error like the existing ones. The ShareX config Vectr hands out does not
  send them, so ShareX follows the "App uploads" defaults.
- Split uploads follow the same rules (the options are taken when the split upload is created).
- The Zipline import is unaffected: imported files keep their names and get no conversion.

## 7. Constraints

- Everything from the main design still binds: Go server, Postgres, ffmpeg, one Compose file, schema
  changes applied automatically and forward only, refused uploads explain why in JSON `error`.
- The upload path stays streamed; conversion reads the stored file from disk, never from memory.
- Tests cover: each name format (incl. spaces, non-English names falling back to random, clashes),
  conversion of WebP→PNG and a failed conversion still succeeding, keep-original-name headers incl.
  non-ASCII names, both defaults sets applied to the right kind of upload, header overrides and bad
  values.

## 8. Left to the builder

- Where the defaults are stored (columns on users, a settings table, JSON) — a new migration.
- Exact word lists for Gfycat-style names.
- The Settings page and Upload page layout, within the existing panel style.
- How the panel tells the server "this is a manual upload" with these options (e.g. the same headers).

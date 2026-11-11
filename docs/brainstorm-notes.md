# Vectr — brainstorm notes (in progress)

Carried over on 2026-11-10 from a chat that was started in the KazeStream project by mistake.
This is a record of an unfinished conversation, not an approved design. Nothing has been built.

## What it is

A self-hosted file upload server replacing the owner's Zipline (https://github.com/diced/zipline) install.
A Rust rebuild of ShareX (https://github.com/sharex/sharex) is planned as a separate project afterwards
and will be this server's main client.

## Why

- Zipline feels bloated.
- Updating it is a hassle and things break.
- The owner wants to stop depending on other people's projects and be able to add their own features.
- The Files page is the part used every week, and it is badly sorted.

## Decided by the owner

- **Removed:** Discord / GitHub / Google / OIDC sign-in, iOS Shortcuts, Android XShare, Flameshot,
  macOS iShare and iTake, folders, URL shortening.
- **Kept:** stats pages, invites, multi-user admin.
- **Files page:** separate by type (images, GIFs, videos, text, other); group by date
  (week / month / year); group by the application the capture came from.
  Current scale: about 4000 files, 250 pages in Zipline.
- **Thumbnails:** generated on the server.
- **Migration:** existing Zipline files move over and must keep working at the same links
  (decided 2026-11-10). Original upload dates are kept, so old files sort into the right
  weeks/months on the Files page. Users and view counts do not need to carry over.
  (Assistant's reading: "pictures" means every file type, and migrated files all go to the owner's
  account.)
- **Link domain:** the links ShareX gets today are on i.tagged.icu, an alternative name for
  share.tagged.icu. The owner prefers i.tagged.icu for image links. (Assistant's reading: Vectr
  answers on both names, old links on either keep working, and share.tagged.icu is the site you
  sign in to. Assistant's call, since the owner answered only that both names are the same thing:
  every upload link, of any file type, is handed out on i.tagged.icu.)
  Shown by the owner 2026-11-10: one Nginx Proxy Manager host carries both names, forwards to
  http://172.17.0.1:8200, with a Let's Encrypt certificate. (Assistant's reading: Zipline runs in
  Docker on the same machine as the proxy, and Vectr would take its place there.)
- **Database:** Postgres.
- **ShareX rebuild language:** Rust (Windows screenshotting software).
- **Server language:** Go (decided 2026-11-10).
- **Discord embeds:** links are most often pasted in Discord, so they must embed there properly.
  Decided 2026-11-10: keep it simple, only the image or video itself, no card. Links are the
  straight address of the file with its extension, like i.tagged.icu/example.png.
  Existing Zipline links look like https://i.tagged.icu/i/vdVePSLg.png: an /i/ prefix, then a
  random 8-character name and the extension. These must keep working.
  Decided 2026-11-10: new links keep the /i/ prefix, the same shape as the old ones
  (i.tagged.icu/i/vdVePSLg.png). The owner first chose to drop the prefix, then reversed that.
  One link shape, so no reserved-names list is needed.
  (Assistant's notes: the server sends the file itself with the right type and supports partial
  requests so video plays and seeks. Exceptions that open a page instead: password-protected
  files and text/code. Discord fetching a link counts against a view limit. Whether Discord plays
  a video inline also depends on its format and size, which Vectr does not control.)

- **Per-upload options kept:** expiry, view limit, password. Rarely used, but useful at times,
  so they stay as optional settings (off by default is the assistant's reading, not stated).
- **Large files:** the largest upload so far was about 8 GB. In Zipline that needed a Docker Compose
  edit to raise the limit at the time; the owner believes it is now an admin-panel setting there.
  (Assistant's reading, not confirmed: multi-GB uploads must work, sent in pieces so a dropped
  connection does not restart them, with the size limit changeable in the admin panel.)
- **Current hosting:** Zipline is at share.tagged.icu behind Nginx Proxy Manager; the domain
  tagged.icu is on Cloudflare.
  Checked 2026-11-10 by DNS lookup: share.tagged.icu points to 159.195.62.100, which is not a
  Cloudflare proxy address, so Cloudflare only does DNS for it and its 100 MB upload cap does not
  apply. Nginx Proxy Manager's own body-size limit still does (its value was not checked).
- **Domain:** Vectr takes over share.tagged.icu (decided 2026-11-10). Whether it runs on the same
  machine as Zipline does today was not stated.
- **Stats pages:** mostly number of files and storage used; sometimes a breakdown by file type
  (png, jpeg, mp4, gif, text, zip and so on). (Assistant's reading: that is the whole stats page;
  no view-count charts or history graphs unless asked for.)
- **Users:** today the owner is the only user, but Vectr must not be limited to a single user.
  (Assistant's reading: keep multi-user plain. Two roles, admin and user; an admin creates invite
  links; each user sees only their own files; stats show per user, with a server total for admins.
  No per-user storage quotas until someone needs them.)
- **Confirmed by the owner 2026-11-10 after a playback** (these replace the "assistant's reading"
  remarks on the same points above):
  - Vectr runs on the same machine Zipline runs on now, and Zipline is shut down.
  - Every file link is handed out on i.tagged.icu, or whatever domain is configured in the admin panel.
  - Big files can be uploaded split into pieces.
  - Multi-user stays plain (two roles, invite links, own files only, no quotas for now).
  - Not addressed in the owner's reply, so still the assistant's guess: the stats page has no view
    charts or history graphs; the upload size limit is changed in the admin panel.
- **Sign-in today:** Zipline uses username and password; OAuth was optional there (and is removed
  in Vectr). (Assistant's default, not confirmed: Vectr signs in with username and password,
  slows down repeated wrong guesses, and gives each user a separate upload token for the client,
  so the password never sits in the screenshot tool.)
- **Sign-in in Vectr:** password only for now (decided 2026-11-10). No authenticator codes or
  passkeys in the first version.
- **Tags:** not needed (the owner named only export when asked which of the two they would miss).
- **Export:** wanted, for moving to another host (decided 2026-11-10). (Assistant's call on the
  shape: a whole-server move, meaning the files folder plus a database dump, with one command to
  make it and one to restore it on the new host.)
  The owner also wants a per-user export (decided 2026-11-10): a user can download an archive of
  their own files. (Assistant's reading: a zip of the files plus a small list of their details.)
- **What would count as failure:** something breaks and files cannot be uploaded (decided 2026-11-10).
  (Assistant's reading: uploading is the one path that must never break, so it gets the automated
  tests, updates must not need hand repair, and an upload that fails says why in plain words.)
- **ShareX:** Vectr must accept uploads from today's ShareX, not only from the future Rust client
  (decided 2026-11-10). (Assistant's call: the panel offers a ready-made ShareX uploader file to
  download, holding the user's upload token.)
- **Web panel:** Tailwind CSS (owner's request), with React + Vite + shadcn.
- **Thumbnails tool:** ffmpeg (decided 2026-11-10).
- **Storage:** a plain folder on a disk, at least for now (decided 2026-11-10).
- **Deployment:** one Docker Compose file that holds Vectr itself and Postgres (decided 2026-11-10).

## Assistant's proposals, not yet confirmed

- Web UI: React + Vite + shadcn, compiled to static files and served by the server (no Node in production).
  **Owner 2026-11-10: use Tailwind CSS on the web panel as well** (shadcn is built on it).
  The owner did not object to the rest of this stack when it was put to them.
- Thumbnails made once at upload and cached on disk. Revised by the assistant 2026-11-10: ffmpeg
  alone for images, GIFs and video (libvips dropped, one tool fewer). Put to the owner, no answer:
  stays the assistant's call, as do storage and shipping below.
- Storage: plain folder on disk, laid out so S3 could be added later; S3 not built now.
- Shipping: one small Docker image plus Postgres, via Docker Compose.
- Files page details: counts per type, date rail to jump to a month, scrolling instead of numbered
  pages, name search, video/GIF preview on hover.
  **Approved by the owner 2026-11-10** after seeing a clickable mockup ("looks good"), including
  existing files landing under "Unknown" in the Application view.
- Text/code view (suggested by the assistant, **approved by the owner 2026-11-10**): a link to a
  text file opens a plain page with the text in a monospace font, line numbers, colouring chosen
  from the file extension, a copy button, and "raw" and "download" links. The raw link, and any
  non-browser program, gets plain text. Files over about 1 MB are shown without colouring.
  Left out: editing, rendered Markdown, a paste-text box in the web UI.
- Application grouping caveat: the server only knows the application if the uploader sends it.
  The future Rust client can send it directly; today's ShareX can only put it in the filename,
  so most existing files would land in "unknown". Needs checking.

## Design document

Written 2026-11-10: `docs/superpowers/specs/2026-11-10-vectr-design.md`. Draft, not yet approved
by the owner. Read once by a reviewer (GPT 6.1 Sol, high, at the owner's request), which raised
four questions: two were settled in the document as the assistant's calls (how view limits treat
partial requests; re-running the import just before cutover), two went to the owner (which
Zipline version is running; the Nginx Proxy Manager request-size limit).

**The owner approved the design document on 2026-11-10** ("looks good"). Next: implementation plan.
Implementation plan written 2026-11-10: `docs/superpowers/plans/2026-11-10-vectr.md` (15 tasks).
Awaiting the owner's review and choice of how to carry it out. Nothing has been built.
Owner's answer 2026-11-10: Zipline is v4.3.2 ("fairly old"). The proxy size limit is still unknown.
Built 2026-11-11 on branch build/v1 (subagent-driven; Claude for upload/links/auth/import/deploy, Codex
for thumbnails/files API/admin/stats, Grok for the text viewer and the panel). All 15 tasks reviewed,
final whole-branch review fixes applied; Go and web suites pass. Not merged; the real Zipline cutover
has not been run.

## Round 2 (2026-11-11): more upload options and Zipline's admin settings

- Upload options design approved 2026-11-11: `docs/superpowers/specs/2026-11-11-upload-options-design.md`
  (name format random / file name / Gfycat-style, convert images, keep original name, separate
  defaults for app uploads and manual uploads). Plan written: `docs/superpowers/plans/2026-11-11-upload-options.md`.
  Not built yet: the owner then widened the scope (below), so the plan will be revised.
- Owner: a converted image's name changes too (`photo.webp` → `photo.png`).
- Owner wants these Zipline admin features as well (screenshots 2026-11-11):
  - Domains: several domains, one chosen as primary.
  - Files settings: route, random-name length, assume MIME types, remove GPS metadata, default name
    format, disabled extensions, max file size, default expiration, date format, random-words
    adjective count and separator, default compression format.
  - Rate limit: on/off, admin bypass, max requests, window, allow list.
  - Export files (Zipline's background export list) and server actions: clear zero-byte files, clear
    temp files, requery file sizes, generate thumbnails, import data.
  - The ShareX uploader generator: each generated uploader carries its own settings (name format,
    compression, max views, domain, keep original name). Xshare compatibility not wanted.
- Owner: the route and date-based names should be options that can be changed, because other people
  may use Vectr ("that should be an option so can be changed if someone doesnt want it").
- Recon of Zipline v4.3.2 source (2026-11-11), key facts: changing Zipline's route breaks old links;
  Zipline serves files on any domain and the domain list only picks the returned link's domain;
  rate limit covers uploads only and its allow list is broken in v4.3.2; export is per user, a
  background zip listed for download; Import Data only reads Zipline v3 exports.
- Open: whether old links on a previous route keep working after the route changes.

## Still to cover (all covered as of 2026-11-10; kept for the record)

- Which upload options stay (expiry, view limits, passwords, link previews/embeds, text paste view,
  custom domains, two-factor / passkeys, large-file chunked uploads, tags, export).
- What the stats pages should show.
- Where it runs and under which domain.
- What would count as failure.
- Then: written design document, then implementation plan.

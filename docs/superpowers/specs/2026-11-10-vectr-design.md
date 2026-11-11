# Vectr — design

Date: 2026-11-10. Status: approved by the owner 2026-11-10. Nothing has been built.
Source: the brainstorming conversation recorded in `docs/brainstorm-notes.md`.

Every statement below is the owner's decision unless it is marked **(call)**, which means the
assistant chose it and the owner has not explicitly confirmed it.

## 1. What it is and why

Vectr is a self-hosted file upload server. It replaces the owner's Zipline
(https://github.com/diced/zipline) install. Its main client will be a Rust rebuild of ShareX,
which is a separate, later project and is not part of this design. Until that exists, today's
ShareX is the main client.

Why it is being built:

- Zipline feels bloated.
- Updating Zipline is a hassle and things break.
- The owner wants to stop depending on other people's projects and to be able to add their own features.
- The Files page is the part used every week, and in Zipline it is badly sorted.

## 2. Goals, non-goals, anti-goals

**Goals**

1. Uploading always works. This is the owner's definition of success; see anti-goals.
2. Every existing Zipline file keeps working at the link it has today.
3. A Files page that is easy to find things on (section 7).
4. Small and plain enough that the owner can change it themselves.
5. Deploys and updates with one Docker Compose file.

**Non-goals** (deliberately not built)

- Sign-in through Discord, GitHub, Google or OIDC.
- iOS Shortcuts, Android XShare, Flameshot, macOS iShare and iTake integrations.
- Folders, URL shortening, tags.
- Authenticator codes and passkeys (password only for now).
- S3 or any storage other than a folder on disk.
- Per-user storage quotas.
- Discord embed cards (title, description, colour).
- View-count charts or history graphs on the stats page **(call)**.
- Editing text after upload, rendered Markdown, a paste-text box in the web panel.
- The Rust client itself.

**Anti-goals** (would make it a failure even if everything else works)

- Something breaks and files cannot be uploaded. The owner named this as the reason they would
  go back to Zipline.
- An existing link stops working.
- An update needs repair by hand **(call, drawn from the first anti-goal and from why Zipline is being left)**.

## 3. Constraints and environment

- Scale today: one user, about 4000 files. More users must be possible.
- Largest upload so far: about 8 GB. Files of that size must work.
- Runs on the same machine Zipline runs on now. Zipline is shut down once Vectr has taken over.
- Reached through Nginx Proxy Manager. One proxy host carries both `share.tagged.icu` and
  `i.tagged.icu`, forwards to `http://172.17.0.1:8200`, and holds a Let's Encrypt certificate.
  Vectr itself therefore speaks plain HTTP behind the proxy.
- Cloudflare is only the DNS provider for `tagged.icu` (checked 2026-11-10: the name resolves to
  the server's own address, not a Cloudflare proxy). Cloudflare's 100 MB request cap does not apply.
- Nginx Proxy Manager has its own request-size limit. Its current value was not checked.

## 4. How it is made

| Part | Choice |
|---|---|
| Server language | Go |
| Database | Postgres |
| Web panel | React + Vite + shadcn + Tailwind CSS, built to static files that the Go server serves. No Node in production. (Tailwind is the owner's request; the rest was proposed and not objected to.) |
| Thumbnails | ffmpeg, for images, GIFs and video |
| File storage | A plain folder on disk, at least for now |
| Deployment | One Docker Compose file containing Vectr and Postgres |

**(call)** The Vectr image contains the server binary, the built web panel and ffmpeg, so
Compose has exactly two services.

**(call)** Database schema changes are applied automatically when the server starts, forward
only, so an update is "pull the new image and restart".

## 5. Domains and links

- `share.tagged.icu` is the web panel **(call: the owner signs in here)**.
- `i.tagged.icu` is the name file links are handed out on. The link domain is a setting in the
  admin panel, not a fixed name. Every file type uses it.
- Both names reach the same server, and a file link works on either.
- Link shape, old and new alike: `https://i.tagged.icu/i/<name>.<ext>`, for example
  `https://i.tagged.icu/i/vdVePSLg.png`. Existing names are 8 random characters plus the
  extension. **(call)** New names follow the same pattern.
- A link to an image, GIF, video or other file returns the file itself, with the correct content
  type. This is what makes Discord show only the image or video, with no card, which is what the
  owner wants.
- **(call)** File responses support partial (range) requests so video plays and seeks.
  Whether Discord plays a given video inline also depends on its format and size, which Vectr
  does not control.
- Two kinds of link return a page instead of the bare file: password-protected files (a page to
  type the password) and text/code files (the viewer in section 8).
- **(call)** Because uploaded files are served from the same server as the panel, an uploaded
  file must never be able to act as a page of the site: files that a browser would run (HTML,
  SVG and similar) are served so that they cannot execute script in the panel's context.

## 6. Uploading

- **ShareX.** Today's ShareX must be able to upload, using its custom-uploader feature.
  **(call)** The panel offers a ready-made ShareX uploader file (`.sxcu`) to download, with the
  user's upload token already in it. The upload reply contains the finished link.
- **Upload token.** **(call)** Each user has an upload token separate from their password, which
  they can regenerate in the panel, so the password never sits in a client's settings.
- **Web panel.** A user can upload from the browser.
- **Large files.** Big files can be uploaded split into pieces. **(call)** An interrupted upload
  continues from the pieces already received instead of restarting. The piece size is a server
  setting with a small default (a few tens of megabytes at most), so it passes the proxy's
  request-size limit without anyone needing to know or change that limit. Split upload is offered by the web
  panel and by the API for the future Rust client. Today's ShareX sends a file in one request, so
  its largest upload is bounded by the proxy's limit.
- **Size limit.** **(call)** The maximum upload size is a setting in the admin panel.
- **Per-upload options**, all optional and off unless set: an expiry time, a view limit, a
  password. They are rarely used but stay.
  - **(call)** An expired file, or one whose views are used up, stops being served and is
    deleted by the server.
  - **(call)** Any fetch of the file counts as a view, including Discord fetching it to show it.
    A view is counted when a request starts at the beginning of the file; later partial requests
    for the same file (a video player seeking) do not count again. A transfer already under way
    when the limit is reached is allowed to finish, and the file is removed afterwards.
- **Application name.** An upload can carry the name of the application the capture came from.
  The future Rust client will send it. Today's ShareX cannot send it as a separate value.
- **(call)** A thumbnail failing to generate must never make an upload fail. Thumbnails are made
  after the file is safely stored; a file without one shows a plain placeholder.
- **(call)** When an upload is refused (too big, disk full, bad token), the reply says why in
  plain words that ShareX will display.

## 7. Files page

The owner approved this page from a clickable mockup on 2026-11-10.

- Tabs by type, each with a count: All, Images, GIFs, Videos, Text, Other.
- A "group by" switch: Week, Month, Year, Application.
- Within a date grouping: sections with a heading and file count, newest first, thumbnails in a grid.
  Under each thumbnail: the file name and the application.
- A date rail on the right listing years and months; clicking a month jumps to it.
- The page keeps loading as you scroll. There are no page numbers.
- Search by file name.
- Resting the mouse on a video or GIF plays a short silent preview in place.
- Video thumbnails show the duration. Text files show a text-style tile, other files show their extension.
- Application grouping: one section per application, and an "Unknown" section for files uploaded
  without an application name. All migrated files land in "Unknown"; the owner accepted this.
- A user sees only their own files.
- **(call)** From this page a user can open a file, copy its link, and delete it. The owner did
  not discuss these, but the page is not usable without them.

## 8. Text and code view

Approved by the owner 2026-11-10.

- A link to a text or code file, opened in a browser, shows a read-only page: monospace font,
  line numbers, colouring chosen from the file extension, in the same dark look as the panel.
- Three buttons: copy all, open raw, download.
- The raw link returns only the plain text, always as plain text. Requests from programs
  (such as `curl` or the future client) also get the plain text.
- Files over about 1 MB are shown without colouring.

## 9. Users, sign-in, admin

- Sign-in is username and password only.
- More than one user is supported, kept plain: two roles, admin and user. An admin creates invite
  links; a new account can only be made through an invite **(call on "only")**.
- **(call)** Repeated wrong password guesses are slowed down.
- **(call)** Passwords are stored only as a slow, salted hash.
- Admin panel: manage users and invites; settings for the link domain and the maximum upload size.
- **(call)** The first admin account is created at first start, from values in the Compose file
  or a one-time setup page; the builder picks.

## 10. Stats page

- Number of files, storage used, and a breakdown by file type (png, jpeg, mp4, gif, text, zip and so on).
- **(call)** Each user sees their own numbers; an admin also sees the server total.
- **(call)** Nothing else: no view charts, no history graphs.

## 11. Export

Two kinds, both wanted by the owner.

- **Whole server, for moving hosts.** **(call on the shape)** One command packs everything
  (the files folder and the database contents) and one command restores it on a new machine, so
  that links, users and settings come back as they were. It is documented and tested as a round trip.
- **Per user.** A user can download an archive of their own files from the panel.
  **(call)** A zip of the files plus a small list of their details (name, type, size, upload
  date, application).

## 12. Migration from Zipline

What must carry over: every existing file, served at the same link, with its original upload
date so it sorts into the right week and month. What does not need to carry over: Zipline's
users and view counts.

**(call)** on everything below:

- A one-off import command reads Zipline's database and its uploads folder and copies the files
  into Vectr. It never changes Zipline's data.
- All imported files are given to one Vectr account, the owner's.
- It can be run as a dry run that only reports, and running it twice does not duplicate files.
- It ends with a report: how many files were found, imported and skipped, and why.
- Thumbnails for imported files are generated after import.
- If a Zipline file has an expiry or view limit, that carries over. If it has a password, the
  password carries over if Vectr can check Zipline's stored form of it; otherwise the file is
  listed in the report for the owner to deal with.
- Links made with Zipline's URL shortener stop working, because URL shortening is removed.
- Cutover: start Vectr beside Zipline on a different port, import, check a sample of old links
  against Vectr, run the import once more to pick up anything uploaded in the meantime, then
  point the proxy host at Vectr. The owner is the only uploader, so they simply do not upload
  during that last step. Zipline's data is kept untouched until the
  owner is satisfied, so going back is one proxy change.

## 13. Protecting the upload path

**(call)** These follow from the owner's definition of failure.

- The automated tests concentrate on: upload (single request and split), serving a link,
  the per-upload options, and the Zipline import against a sample of Zipline data.
- The server exposes a health check that Compose uses, covering the database and the files folder.
- The server refuses to start, with a clear message, if the files folder is not writable or the
  database cannot be reached, instead of starting and failing uploads later.
- An update never needs manual steps beyond pulling the new image and restarting.

## 14. Left to the builder

- The exact upload API: paths, field and header names, the split-upload protocol.
- Database schema and the layout of files and thumbnails on disk (it should not rule out S3 later,
  but nothing for S3 is built).
- How sessions are kept in the browser.
- Which Go libraries are used, including for syntax colouring.
- Thumbnail and hover-preview sizes and formats.
- The format of the whole-server export.
- Visual design of the panel beyond the approved Files page mockup, within shadcn's defaults.

## 15. Open questions

- Answered by the owner 2026-11-10: Zipline is v4.3.2. The import is written against that
  version's database layout, and its tests use a sample taken from that version. The builder
  reads the layout from the live database (or the v4.3.2 source) rather than assuming it.
- Still open, does not block: the current request-size limit in Nginx Proxy Manager, which bounds single-request uploads from
  today's ShareX.

# Panel Layout Redesign Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the Vectr panel one app shell, one page frame, and a "section list beside the form" layout with setting rows and a save bar for Admin and Settings.

**Architecture:** shadcn's `Sidebar` replaces the hand-built sidebar. A shared `Page` component frames every page. Admin and Settings become routed sections (`/admin/:section`, `/settings/:section`) rendered through a shared `SectionLayout`; forms use `SettingGroup`/`SettingRow` and a sticky `SaveBar` driven by a pure dirty check. No server changes.

**Tech Stack:** React, react-router 8 (data router), Tailwind v4, shadcn "base-nova" on base-ui, lucide-react, vitest (jsdom, logic tests only).

**Spec:** `docs/superpowers/specs/2026-11-13-panel-layout-design.md`

## Global Constraints

- Work in `web/`. No Go, API or migration changes.
- Dark theme only. shadcn components only: no native `<select>`, `<input type="checkbox">`, or default scrollbars (`overflow-auto` regions use `ScrollArea`). Add missing components with `npx shadcn@latest add <name> --yes`; remove any `"use client"` line and unused `import * as React` it generates (tsc fails on unused imports).
- `cn` is imported from `"cn"`. Icons from `lucide-react`.
- Setting labels, help text, validation and save calls stay exactly as they are. A setting is never saved without pressing Save.
- Nothing may load from another origin (panel CSP: `script-src 'self'`, `style-src 'self' 'unsafe-inline'`, `font-src 'self' data:`).
- Tests are pure-logic `.test.ts` files (there is no component-test setup; don't add one).
- After every task: `cd web && npm test && npm run build && git checkout -- dist/.gitkeep`, all green, then commit.

## Review Focus

1. Reloading or deep-linking `/admin/files`, `/settings/upload-defaults` → opens that section, not the first one. (Test in Task 3.)
2. `/admin/<unknown>` or a non-admin opening `/admin/users` → redirected, never a blank page. (Test in Task 3.)
3. Editing a field then putting the old value back → save bar disappears; numeric text like `"8"` vs loaded `8` must not count as a change by accident. (Test in Task 4.)
4. Switching section with unsaved edits → asks first; moving within the same section (query string, hash) does not ask. (Test in Task 4.)
5. A server validation error on Save → shown, edits kept, bar stays; the field still gets `aria-invalid`. (Manual check in Tasks 4 and 5.)

---

### Task 1: Shell, data router and accent

**Files:**
- Modify: `web/src/index.css`, `web/src/App.tsx`, `web/src/components/Layout.tsx`
- Create (generated): `web/src/components/ui/sidebar.tsx` and what it pulls in (sheet, tooltip, …)

**Interfaces:**
- Produces: `Layout({ session })` still renders `<Outlet context={session} />`; `App` exports a default component rendering `RouterProvider`. `SidebarTrigger` (from `ui/sidebar`) is available to Task 2.

- [ ] **Step 1:** `npx shadcn@latest add sidebar --yes`; clean generated files per Global Constraints; `npm run build` passes.
- [ ] **Step 2:** In `index.css` `.dark`: `--primary: oklch(0.62 0.19 260)`, `--primary-foreground: oklch(0.985 0 0)`, `--ring: oklch(0.62 0.19 260)`, `--sidebar-primary: oklch(0.62 0.19 260)`, `--sidebar-ring: oklch(0.62 0.19 260)`. Nothing else in the palette changes.
- [ ] **Step 3:** Move `App.tsx` from `<BrowserRouter><Routes>` to `createBrowserRouter` + `<RouterProvider>` with the same routes and the same `RequireAuth`/`AdminPage` behaviour. While the session loads, `RequireAuth` renders the shell frame with a `Skeleton` instead of `null`.
- [ ] **Step 4:** Rebuild `Layout.tsx` on `SidebarProvider`/`Sidebar collapsible="icon"`/`SidebarInset`:
  - Header: "Vectr" with a small mark.
  - Main group: Files, Upload, Uploaders, Exports, Stats. Group "Account": Settings, and Admin for admins. Each `SidebarMenuButton` has a lucide icon, a `tooltip`, renders a `NavLink`, and is active when the path starts with its `to`.
  - Footer: `DropdownMenu` on the username with "Settings" (link) and "Sign out" (existing `signOut` logic).
  - Mobile drawer and icon rail come from the component; don't hand-roll them.
- [ ] **Step 5:** Verify (Global Constraints command). Commit `feat(web): app shell on shadcn Sidebar, data router, accent colour`.

### Task 2: Page frame on every page

**Files:**
- Create: `web/src/components/Page.tsx`
- Modify: `web/src/pages/Files.tsx`, `Upload.tsx`, `Uploaders.tsx`, `Exports.tsx`, `Stats.tsx`, `Settings.tsx`, `Admin.tsx`

**Interfaces:**
- Consumes: `SidebarTrigger` from `@/components/ui/sidebar`.
- Produces:
  ```ts
  export function Page(props: {
    title: string
    description?: string
    actions?: React.ReactNode
    width?: "full" | "wide" | "narrow" // default "wide"
    children: React.ReactNode
  }): JSX.Element
  ```
  Header: `SidebarTrigger`, `<h1>` title, description in muted text, actions right-aligned, bottom border, sticky at top. Content: padded; `wide` = `mx-auto max-w-5xl`, `narrow` = `mx-auto max-w-3xl`, `full` = no max width.

- [ ] **Step 1:** Write `Page.tsx`.
- [ ] **Step 2:** Wrap each page. Titles/descriptions/widths:
  - Files — "Files", "Everything you've uploaded.", `full`. Move the existing top-of-page controls (search, group-by, etc.) into `actions` only if they fit on one line at 1024px; otherwise leave them as the first row of content.
  - Upload — "Upload", "Send files with your default options or change them for this batch.", `narrow`.
  - Uploaders — "Uploaders", "Tokens and settings for ShareX and other upload tools.", `wide`.
  - Exports — "Exports", "Download everything you've uploaded, or restore an export.", `wide`.
  - Stats — "Stats", "Storage and upload numbers.", `wide`.
  - Settings — "Settings", "Your password and upload defaults.", `wide`.
  - Admin — "Admin", "Settings for the whole server.", `wide`.
  Remove each page's own outer `mx-auto max-w-*` wrapper and the `p-6` on the old `<main>`.
- [ ] **Step 3:** The Files page's month rail (`DateRail`) is `sticky top-6`; change its offset so it sits below the sticky page header.
- [ ] **Step 4:** Verify. Commit `feat(web): shared page frame`.

### Task 3: Routed sections for Admin and Settings

**Files:**
- Create: `web/src/lib/sections.ts`, `web/src/lib/sections.test.ts`, `web/src/components/Sections.tsx`, `web/src/pages/admin/Users.tsx`, `web/src/pages/admin/Invites.tsx`, `web/src/pages/settings/Password.tsx`, `web/src/pages/settings/UploadDefaults.tsx`
- Modify: `web/src/App.tsx`, `web/src/pages/Admin.tsx`, `web/src/pages/Settings.tsx`
- Delete: `web/src/components/ui/tabs.tsx` if nothing else imports it

**Interfaces:**
- Produces (`lib/sections.ts`):
  ```ts
  export type Section = { slug: string; label: string }
  export const adminSections: Section[]    // users, invites, files, domains, rate-limit, actions, imports
                                            // labels: Users, Invites, Files, Domains, Rate limit, Actions, Imports
  export const settingsSections: Section[] // password "Password", upload-defaults "Upload defaults"
  // The section to show, and whether the URL must be replaced to reach it.
  export function resolveSection(sections: Section[], slug: string | undefined): { slug: string; redirect: boolean }
  ```
- Produces (`components/Sections.tsx`):
  ```ts
  export function SectionLayout(props: { base: "/admin" | "/settings"; sections: Section[]; children: React.ReactNode }): JSX.Element
  ```
  `md` and up: a `w-44` vertical list of `NavLink`s (`aria-current` styling as the active item) left of the content. Below `md`: the same links as a horizontal strip inside a `ScrollArea` above the content.

- [ ] **Step 1: Failing tests** in `sections.test.ts`:
  ```ts
  expect(resolveSection(adminSections, "files")).toEqual({ slug: "files", redirect: false })
  expect(resolveSection(adminSections, undefined)).toEqual({ slug: "users", redirect: true })
  expect(resolveSection(adminSections, "nope")).toEqual({ slug: "users", redirect: true })
  expect(resolveSection(settingsSections, "upload-defaults")).toEqual({ slug: "upload-defaults", redirect: false })
  expect(resolveSection(settingsSections, "")).toEqual({ slug: "password", redirect: true })
  expect(adminSections.map((s) => s.slug)).toEqual(["users", "invites", "files", "domains", "rate-limit", "actions", "imports"])
  ```
  Run `npm test`; expect FAIL (module missing).
- [ ] **Step 2:** Implement `lib/sections.ts`; tests pass.
- [ ] **Step 3:** Routes in `App.tsx`: `/admin/:section?` and `/settings/:section?`. `Admin` and `Settings` read the param, call `resolveSection`, and `<Navigate replace>` when `redirect` is true. The non-admin redirect to `/files` runs before section resolution.
- [ ] **Step 4:** Split `Admin.tsx`: move the Users block (with `PasswordCell`, `DeleteUser`) to `admin/Users.tsx` and the Invites block to `admin/Invites.tsx`, each loading its own data as the tab did. `Admin.tsx` becomes: `Page` → `SectionLayout` → the component for the resolved slug (`Users`, `Invites`, `FilesSettings`, `Domains`, `RateLimit`, `ServerActions`, `Imports`). No `Tabs`.
- [ ] **Step 5:** Split `Settings.tsx` the same way into `settings/Password.tsx` and `settings/UploadDefaults.tsx` (shared helpers `groupFrom`, `groupBody`, `GroupFields` move with UploadDefaults).
- [ ] **Step 6:** Check `Imports.tsx`'s link to `/exports` and the sidebar's Admin/Settings links (`/admin`, `/settings`) still land correctly.
- [ ] **Step 7:** Verify. Commit `feat(web): routed sections for Admin and Settings`.

### Task 4: Setting rows, save bar, leave guard (Admin → Files)

**Files:**
- Create: `web/src/lib/dirty.ts`, `web/src/lib/dirty.test.ts`, `web/src/components/SettingRows.tsx`, `web/src/components/SaveBar.tsx`, `web/src/components/ui/switch.tsx` (generated)
- Modify: `web/src/pages/admin/FilesSettings.tsx`

**Interfaces:**
- Produces (`lib/dirty.ts`):
  ```ts
  // True when two form snapshots hold the same values. Snapshots are flat objects of
  // string | number | boolean; keys compare by name, values by ===.
  export function sameValues(a: Record<string, unknown> | null, b: Record<string, unknown> | null): boolean
  // True when leaving fromPath for toPath should ask first: dirty and a different pathname.
  export function shouldBlock(dirty: boolean, fromPath: string, toPath: string): boolean
  ```
- Produces (`components/SettingRows.tsx`):
  ```ts
  export function SettingGroup(props: { title: string; description?: string; children: React.ReactNode }): JSX.Element
  export function SettingRow(props: { label: string; description?: string; error?: string; htmlFor?: string; children: React.ReactNode }): JSX.Element
  ```
  Group: heading + muted description, then a bordered rounded `bg-card` block with a divider between rows. Row: label (`<label htmlFor>`) and description left, control right (`sm:w-56` controls, switches natural width); below `sm` the control goes under the label. `error` renders under the control in destructive colour with `role="alert"`.
- Produces (`components/SaveBar.tsx`):
  ```ts
  export function SaveBar(props: { dirty: boolean; pending: boolean; error?: string; note?: string; form: string; onReset: () => void }): JSX.Element | null
  export function useLeaveGuard(dirty: boolean): JSX.Element | null // the confirm AlertDialog; render it in the section
  ```
  `SaveBar` renders nothing when `!dirty && !pending && !error && !note`. Otherwise sticky bottom bar: status text ("Unsaved changes", or `error`, or `note` such as "Saved."), `Reset` (outline, disabled while pending), `Save` (`type="submit" form={form}`, spinner while pending). `useLeaveGuard` uses `useBlocker(({ currentLocation, nextLocation }) => shouldBlock(dirty, currentLocation.pathname, nextLocation.pathname))` and a `beforeunload` listener while dirty; dialog copy: title "Leave without saving?", body "Your changes to this section will be lost.", buttons "Stay" / "Leave".

- [ ] **Step 1: Failing tests** in `dirty.test.ts`:
  ```ts
  expect(sameValues({ a: "8", b: true }, { a: "8", b: true })).toBe(true)
  expect(sameValues({ a: "8" }, { a: "9" })).toBe(false)
  expect(sameValues({ a: "8" }, { a: 8 })).toBe(false)          // snapshots must use one type per field
  expect(sameValues({ a: "x" }, { a: "x", b: "" })).toBe(false) // different keys
  expect(sameValues(null, { a: "x" })).toBe(true)               // nothing loaded yet: not dirty
  expect(shouldBlock(true, "/admin/files", "/admin/domains")).toBe(true)
  expect(shouldBlock(true, "/admin/files", "/admin/files")).toBe(false)
  expect(shouldBlock(false, "/admin/files", "/files")).toBe(false)
  ```
  Run; expect FAIL.
- [ ] **Step 2:** Implement `lib/dirty.ts`; tests pass.
- [ ] **Step 3:** `npx shadcn@latest add switch --yes` (clean up). Write `SettingRows.tsx` and `SaveBar.tsx`.
- [ ] **Step 4:** Convert `FilesSettings.tsx`:
  - Keep every state variable, `build()`, `save()`, the route-change confirm dialog and `fieldFor` error mapping.
  - Add `loaded` state: a snapshot object of every field's displayed value (strings as the inputs hold them, booleans for switches), set when settings load and after a successful save. `dirty = !sameValues(loaded, current)`. Reset copies `loaded` back into the fields and clears errors.
  - Replace the `Card` with a `<form id="admin-files">` of groups, fields keeping their current labels and help text:
    - **Naming** — name format, random length, word count, word separator, date pattern (conditional fields stay conditional).
    - **Limits** — largest upload, blocked extensions, file-type rule (`assumeMime`).
    - **Images** — remove location data (`stripGps`), convert target.
    - **Links** — file route, default expiration.
    Any field not listed goes in the closest group.
  - The two native checkboxes become `Switch`.
  - Footer and its Save button are replaced by `<SaveBar form="admin-files" …>`; the success text becomes the bar's `note`. Render `useLeaveGuard(dirty)`.
- [ ] **Step 5:** Manual check on `npm run dev` or the 8200 server: change name length → bar appears; restore the value → bar goes; Save with an invalid value → error under the field, bar stays; switch section while dirty → dialog; Reset works.
- [ ] **Step 6:** Verify. Commit `feat(web): setting rows and save bar for Admin → Files`.

### Task 5: Remaining sections

**Files:**
- Modify: `web/src/pages/admin/RateLimit.tsx`, `web/src/pages/settings/UploadDefaults.tsx`, `web/src/pages/settings/Password.tsx`, `web/src/pages/admin/Domains.tsx`, `web/src/pages/admin/Users.tsx`, `web/src/pages/admin/Invites.tsx`, `web/src/pages/admin/ServerActions.tsx`, `web/src/pages/admin/Imports.tsx`

**Interfaces:**
- Consumes: `SettingGroup`, `SettingRow`, `SaveBar`, `useLeaveGuard`, `sameValues` from Task 4.

- [ ] **Step 1:** `RateLimit.tsx` → form `id="admin-rate-limit"`, groups **Uploads**, **Link guessing**, **Allowed addresses**; checkboxes → `Switch`; `loaded` snapshot, `SaveBar`, `useLeaveGuard`, same pattern as Task 4.
- [ ] **Step 2:** `UploadDefaults.tsx` → form `id="settings-upload-defaults"`, groups **Naming**, **Images**, **Links** (domain, expiry, views); same pattern.
- [ ] **Step 3:** `Password.tsx` → one `SettingGroup` "Password" with rows for current, new and repeat; keeps its own "Change password" submit button below the group. No save bar, no leave guard.
- [ ] **Step 4:** `Domains`, `Users`, `Invites`, `ServerActions`, `Imports`: drop the outer `Card` chrome in favour of a section heading + description matching `SettingGroup`'s heading style; lists, tables, dialogs and actions unchanged. Any remaining native checkbox → `Switch`. Any `overflow-auto`/`overflow-x-auto` → `ScrollArea`.
- [ ] **Step 5:** `grep -rn "type=\"checkbox\"\|<select\|overflow-auto\|overflow-x-auto\|overflow-y-auto" web/src` returns nothing outside `components/ui`.
- [ ] **Step 6:** Verify. Commit `feat(web): rows and save bar for the remaining sections`.

### Task 6: Narrow screens and final pass

**Files:**
- Modify: whichever of the above need it

- [ ] **Step 1:** On the 8200 server (restart `vectr-dev-panel` after `npm run build`), at 1440px, ~800px and 390px, walk every page: sidebar rail and drawer, page header wrapping, section strip scrolling, setting rows stacking, save bar not covering the last row (content gets bottom padding equal to the bar's height), Files grid and month rail, dialogs and menus.
- [ ] **Step 2:** Keyboard pass: Tab reaches sidebar, section list, every control and the save bar in order; focus ring visible (blue) on each; Escape closes drawer and dialogs.
- [ ] **Step 3:** Save one setting in each form section and confirm it persists after reload.
- [ ] **Step 4:** Fix what the walk found. Verify. Commit `fix(web): narrow-screen and keyboard polish`.

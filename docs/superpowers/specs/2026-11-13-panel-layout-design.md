# Panel layout redesign

## Why

The owner finds the panel's layout the weakest part of Vectr, and Admin and Settings the most annoying pages. Today:

- The sidebar is a fixed column of text links. It has no icons, doesn't collapse, and has no phone layout.
- Every page builds its own header, width and spacing.
- Admin is seven tabs that wrap onto two lines. Each tab is one tall card of stacked fields with Save at the very bottom.
- Settings is two more tall cards.
- Some toggles are still native checkboxes.

## Goals

1. One app shell: a sidebar with icons that collapses to a rail and becomes a drawer on phones, with a user menu at the bottom.
2. One page frame used by every page: title, one-line description, optional actions, consistent padding and width.
3. Admin and Settings rebuilt as "section list next to the form" (Option 1 from the mockups the owner chose).
4. Settings shown as rows (name and explanation left, control right), grouped under short headings.
5. A save bar that is always visible while a section has unsaved changes, with Reset and Save.
6. Dark theme only, shadcn components only. No native controls or default scrollbars.

## Non-goals

- No server or API changes.
- No change to what any setting does, its name, or its validation.
- No redesign of the Files grid, Upload, Uploaders, Exports or Stats content. They only move into the page frame.
- No toasts, no new loading or empty states. These can follow later.
- No light theme.

## Anti-goals

- Admin links must not live permanently in the main sidebar (that was Option 2, rejected).
- A setting must never be saved without the owner pressing Save.
- Unsaved edits must not be lost silently when switching section.

## Constraints

- Stack as today: React, react-router, Tailwind v4, shadcn "base-nova" on base-ui, lucide icons, `cn` from "cn".
- The panel's CSP allows only same-origin scripts and inline styles. Nothing may need a remote font, script or image.
- Existing web tests (49) keep passing. `npm run build` deletes the tracked `web/dist/.gitkeep`; restore it.

## Approaches considered

1. **Section list inside the page (chosen).** Main sidebar stays short. Admin and Settings each show their own section list beside the form. The owner picked this from the mockups: Vectr is mostly Files and Upload day to day, and Settings can share the layout.
2. **Admin sections in the main sidebar.** One click from anywhere and a wider form, but seven rarely used links sit in the sidebar permanently. Rejected by the owner.
3. **Keep the tabs, only restyle the cards.** Smallest change, but the wrapping tab strip and tall cards are the complaint. Rejected.

## Design

### Shell (`components/Layout.tsx`)

- Built on shadcn's `Sidebar` (`npx shadcn@latest add sidebar`, which also brings sheet, tooltip and friends).
- Links, each with a lucide icon: Files, Upload, Uploaders, Exports, Stats, then a group labelled "Account" with Settings and, for admins, Admin.
- Collapses to an icon rail with tooltips. The collapsed state is remembered (the Sidebar component's own cookie).
- Below the `md` breakpoint it is a slide-over drawer opened from a button in the page header.
- Footer: a user menu (`DropdownMenu`) showing the username, with "Settings" and "Sign out". The loose Sign out button goes away.
- The first load shows the shell with a skeleton instead of a blank screen.

### Page frame (`components/Page.tsx`, new)

- `<Page title description actions width>`: a header (sidebar trigger, title, description, actions on the right) with a bottom border, then the content.
- `width`: `"full"` for Files, `"wide"` (max-w-5xl) for Uploaders, Exports, Stats, Admin and Settings, `"narrow"` (max-w-3xl) for Upload.
- Every page under the shell uses it. Login and Register stay as centred cards.

### Sections (`components/Sections.tsx`, new)

- `<SectionNav items>`: a vertical list of links on `md` and up; below that, a horizontally scrolling strip inside a `ScrollArea`.
- Sections are routes, so they can be linked and survive a reload:
  - `/admin` redirects to `/admin/users`. Sections: users, invites, files, domains, rate-limit, actions, imports.
  - `/settings` redirects to `/settings/password`. Sections: password, upload-defaults.
  - An unknown section redirects to the first one. Non-admins are still sent to `/files`.
- The "Exports → Import" link on the Imports section keeps working.

### Setting rows (`components/SettingRows.tsx`, new)

- `<SettingGroup title description>` wraps a bordered, rounded block of rows.
- `<SettingRow label description error htmlFor>` puts the label and explanation on the left and the control on the right. Below `sm` the control drops under the label.
- Errors show under the control and mark it `aria-invalid`, as today.
- Native checkboxes become shadcn `Switch` (`npx shadcn@latest add switch`).
- Lists and tables (users, invites, domains, jobs) stay as they are inside a group; only forms become rows.

### Save bar (`components/SaveBar.tsx`, new)

- Sticky at the bottom of the content area. Hidden when the section's form matches what was loaded.
- Shows "Unsaved changes", Reset (back to the loaded values) and Save. While saving, Save is disabled and shows a spinner. A server error shows in the bar.
- Each form section keeps its own save call, exactly as today. The bar only replaces the card footer.
- Leaving a section with unsaved changes asks for confirmation with an `AlertDialog`. Closing the tab uses the browser's own prompt. The app uses `<BrowserRouter>` today, and react-router's `useBlocker` needs a data router, so `App.tsx` moves to `createBrowserRouter` + `RouterProvider` (same routes).
- Sections that are actions, not forms (Users, Invites, Actions, Imports, Password) have no bar. Password keeps a normal submit button, because it is a one-off action, not a setting.

### Grouping of existing fields

Fields keep their current labels and help text. They are grouped as:

- **Admin → Files:** Naming (format, length, separator, date pattern), Limits (largest upload, blocked types, file-type rule), Images (remove location data, convert on upload and its target), Links (file route).
- **Admin → Rate limit:** Uploads, Link guessing, Allowed addresses.
- **Settings → Upload defaults:** Naming, Images, Links (domain, expiry, views).

The builder checks each form's actual fields and places any not listed here in the closest group.

### Theme (`index.css`)

- Keep the dark neutral palette. Add one accent: `--primary` becomes a blue (about `oklch(0.62 0.19 260)`), with `--ring` and `--sidebar-primary` matching, and `--primary-foreground` near white. This is my call, not something the owner asked for; it is one line to change.
- The unused light `:root` values stay so shadcn components that read them don't break; `class="dark"` stays on `<html>`.

## Testing

- Existing tests keep passing.
- New tests: section redirects (`/admin`, `/settings`, unknown section, non-admin), the save bar's dirty/reset logic, and the leave-with-unsaved-changes guard.
- Manual check on the 8200 test server at desktop width, at about 800px and at 390px: every page, the drawer, the rail, and saving one setting in each form section.

## Left to the builder

- Icon choices.
- Exact spacing and type sizes, within the shadcn scale.
- Whether dirty tracking is a small shared hook or stays per form.

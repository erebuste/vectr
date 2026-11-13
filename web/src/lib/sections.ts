export type Section = { slug: string; label: string }

export const adminSections: Section[] = [
  { slug: "users", label: "Users" },
  { slug: "invites", label: "Invites" },
  { slug: "files", label: "Files" },
  { slug: "domains", label: "Domains" },
  { slug: "rate-limit", label: "Rate limit" },
  { slug: "actions", label: "Actions" },
  { slug: "imports", label: "Imports" },
]

export const settingsSections: Section[] = [
  { slug: "password", label: "Password" },
  { slug: "upload-defaults", label: "Upload defaults" },
]

// The section to show, and whether the URL must be replaced to reach it.
export function resolveSection(sections: Section[], slug: string | undefined): { slug: string; redirect: boolean } {
  if (slug && sections.some((s) => s.slug === slug)) return { slug, redirect: false }
  return { slug: sections[0].slug, redirect: true }
}

// Where a non-admin opening an admin page is sent; null when the role may stay.
export function adminRedirect(role: string): string | null {
  return role === "admin" ? null : "/files"
}

import { describe, expect, it } from "vitest"
import { adminRedirect, adminSections, resolveSection, settingsSections } from "./sections"

describe("resolveSection", () => {
  it("keeps a known slug", () => {
    expect(resolveSection(adminSections, "files")).toEqual({ slug: "files", redirect: false })
    expect(resolveSection(settingsSections, "upload-defaults")).toEqual({ slug: "upload-defaults", redirect: false })
  })

  it("falls back to the first section and asks for a redirect", () => {
    expect(resolveSection(adminSections, undefined)).toEqual({ slug: "users", redirect: true })
    expect(resolveSection(adminSections, "nope")).toEqual({ slug: "users", redirect: true })
    expect(resolveSection(settingsSections, "")).toEqual({ slug: "password", redirect: true })
  })

  it("lists the admin sections in order", () => {
    expect(adminSections.map((s) => s.slug)).toEqual([
      "users",
      "invites",
      "files",
      "domains",
      "rate-limit",
      "actions",
      "imports",
    ])
  })
})

describe("adminRedirect", () => {
  it("sends everyone but admins to /files", () => {
    expect(adminRedirect("user")).toBe("/files")
    expect(adminRedirect("")).toBe("/files")
    expect(adminRedirect("admin")).toBeNull()
  })
})

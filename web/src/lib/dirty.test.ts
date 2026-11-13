import { describe, expect, it } from "vitest"
import { sameValues, shouldBlock } from "./dirty"

describe("sameValues", () => {
  it("is true for equal snapshots", () => {
    expect(sameValues({ a: "8", b: true }, { a: "8", b: true })).toBe(true)
  })

  it("is false when a value differs, including by type", () => {
    expect(sameValues({ a: "8" }, { a: "9" })).toBe(false)
    expect(sameValues({ a: "8" }, { a: 8 })).toBe(false) // snapshots must use one type per field
  })

  it("is false when the keys differ", () => {
    expect(sameValues({ a: "x" }, { a: "x", b: "" })).toBe(false)
  })

  it("is true while nothing is loaded yet", () => {
    expect(sameValues(null, { a: "x" })).toBe(true)
  })
})

describe("shouldBlock", () => {
  it("asks only when dirty and the pathname changes", () => {
    expect(shouldBlock(true, "/admin/files", "/admin/domains")).toBe(true)
    expect(shouldBlock(true, "/admin/files", "/admin/files")).toBe(false)
    expect(shouldBlock(false, "/admin/files", "/files")).toBe(false)
  })
})

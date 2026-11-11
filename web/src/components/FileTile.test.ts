import { expect, test } from "vitest"
import { type PanelFile, tileImageSrc } from "./FileTile.tsx"

const gif: PanelFile = {
  name: "a b.gif",
  originalName: "",
  url: "https://x.test/i/a%20b.gif",
  kind: "gif",
  mime: "image/gif",
  size: 1,
  application: null,
  createdAt: "2026-11-11T00:00:00Z",
  durationMs: null,
  thumb: true,
  hasPassword: true,
  expiresAt: null,
  maxViews: 1,
  views: 0,
}

test("GIF hover plays the owner-only raw route, never the counted public link", () => {
  expect(tileImageSrc(gif, true)).toBe("/api/files/a%20b.gif/raw")
  expect(tileImageSrc(gif, false)).toBe("/api/files/a%20b.gif/thumb")
  expect(tileImageSrc({ ...gif, kind: "image" }, true)).toBe("/api/files/a%20b.gif/thumb")
  expect(tileImageSrc({ ...gif, kind: "image", thumb: false }, true)).toBeNull()
})

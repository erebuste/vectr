import { expect, test } from "vitest"
import { formatBytes } from "./format.ts"

test("formatBytes", () => {
  expect(formatBytes(0)).toBe("0 B")
  expect(formatBytes(1536)).toBe("1.5 KB")
  expect(formatBytes(8589934592)).toBe("8 GB")
  expect(formatBytes(1024)).toBe("1 KB")
})

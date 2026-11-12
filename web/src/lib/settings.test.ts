import { expect, test } from "vitest"
import { formatExtList, parseExtList, pollDelay, readActionResult } from "./settings.ts"

test("parseExtList splits, trims, lowercases, and strips one leading dot", () => {
  expect(parseExtList(" .EXE, bat ,,sh")).toEqual(["exe", "bat", "sh"])
  expect(parseExtList(".TAR.GZ")).toEqual(["tar.gz"])
  expect(parseExtList("")).toEqual([])
})

test("formatExtList joins with a comma and a space", () => {
  expect(formatExtList(["exe", "bat"])).toBe("exe, bat")
  expect(formatExtList([])).toBe("")
})

test("pollDelay waits 2s only while a job is queued or running", () => {
  expect(pollDelay([])).toBeNull()
  expect(pollDelay(["done", "failed"])).toBeNull()
  expect(pollDelay(["queued"])).toBe(2000)
  expect(pollDelay(["done", "running"])).toBe(2000)
})

test("readActionResult reads count, items and an optional note", () => {
  expect(readActionResult({ count: 2, items: ["a.png"], note: "Only the first 1000 items are listed." })).toEqual({
    count: 2,
    items: ["a.png"],
    note: "Only the first 1000 items are listed.",
  })
  expect(readActionResult({ count: 0, items: [] })).toEqual({ count: 0, items: [] })
  expect(readActionResult(null)).toBeNull()
  expect(readActionResult({ count: 1 })).toEqual({ count: 1, items: [] })
})

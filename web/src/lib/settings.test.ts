import { expect, test } from "vitest"
import { formatExtList, jobListPhase, parseExtList, pollDelay, pollDelayAfter, readActionResult } from "./settings.ts"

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

test("pollDelayAfter backs off after a failed load and resets when jobs are known", () => {
  expect(pollDelayAfter(null, 1)).toBe(2000)
  expect(pollDelayAfter(null, 2)).toBe(4000)
  expect(pollDelayAfter(null, 10)).toBe(30000)
  expect(pollDelayAfter(["done"], 0)).toBeNull()
  expect(pollDelayAfter(["running"], 3)).toBe(2000)
})

test("jobListPhase hides an empty list until a load succeeds", () => {
  expect(jobListPhase(false, 0)).toBe("pending")
  expect(jobListPhase(false, 3)).toBe("pending")
  expect(jobListPhase(true, 0)).toBe("empty")
  expect(jobListPhase(true, 2)).toBe("rows")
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

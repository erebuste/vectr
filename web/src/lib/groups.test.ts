import { expect, test } from "vitest"
import { formatDuration, groupKey, groupLabel, monthEnd, relativeDate } from "./groups.ts"

test("groupKey week is the Monday", () => {
  expect(groupKey("2026-11-11T10:00:00Z", "week", "UTC")).toBe("2026-11-09")
})

test("groupKey respects the zone", () => {
  expect(groupKey("2026-10-31T23:30:00Z", "month", "UTC")).toBe("2026-10")
  expect(groupKey("2026-10-31T23:30:00Z", "month", "Europe/Helsinki")).toBe("2026-11")
})

test("groupKey on a Sunday", () => {
  expect(groupKey("2026-11-15T12:00:00Z", "week", "UTC")).toBe("2026-11-09")
})

test("groupKey week can fall in the previous year", () => {
  expect(groupKey("2026-01-01T12:00:00Z", "week", "UTC")).toBe("2025-12-29")
})

test("groupKey week follows the zone across midnight", () => {
  expect(groupKey("2026-11-15T22:30:00Z", "week", "UTC")).toBe("2026-11-09")
  expect(groupKey("2026-11-15T22:30:00Z", "week", "Europe/Helsinki")).toBe("2026-11-16")
})

test("groupKey month and year pad", () => {
  expect(groupKey("2026-01-05T00:00:00Z", "month", "UTC")).toBe("2026-01")
  expect(groupKey("2026-01-05T00:00:00Z", "year", "UTC")).toBe("2026")
})

test("groupLabel this and last week", () => {
  const now = new Date("2026-11-10T00:00:00Z")
  expect(groupLabel("2026-11-09", "week", now, "UTC")).toBe("This week")
  expect(groupLabel("2026-11-02", "week", now, "UTC")).toBe("Last week")
})

test("groupLabel this week follows the zone", () => {
  const now = new Date("2026-11-01T22:00:00Z")
  expect(groupLabel("2026-10-26", "week", now, "UTC")).toBe("This week")
  expect(groupLabel("2026-11-02", "week", now, "Europe/Helsinki")).toBe("This week")
  expect(groupLabel("2026-10-26", "week", now, "Europe/Helsinki")).toBe("Last week")
})

test("groupLabel older week spans months", () => {
  expect(groupLabel("2026-10-26", "week", new Date("2026-11-10T00:00:00Z"), "UTC")).toBe(
    "26 Oct \u2013 1 Nov 2026",
  )
})

test("groupLabel week in one month", () => {
  expect(groupLabel("2026-11-02", "week", new Date("2026-12-15T12:00:00Z"), "UTC")).toBe(
    "2 \u2013 8 Nov 2026",
  )
})

test("groupLabel week spans years", () => {
  expect(groupLabel("2025-12-29", "week", new Date("2026-11-10T12:00:00Z"), "UTC")).toBe(
    "29 Dec 2025 \u2013 4 Jan 2026",
  )
})

test("groupLabel month and year", () => {
  expect(groupLabel("2026-11", "month", new Date("2026-11-10T00:00:00Z"), "UTC")).toBe("November 2026")
  expect(groupLabel("2026", "year", new Date("2026-11-10T00:00:00Z"), "UTC")).toBe("2026")
})

test("monthEnd across a year end", () => {
  expect(monthEnd("2026-12", "UTC")).toBe("2027-01-01T00:00:00.000Z")
})

test("monthEnd in a zone", () => {
  expect(monthEnd("2026-11", "Europe/Helsinki")).toBe("2026-11-30T22:00:00.000Z")
})

test("monthEnd on a half-hour offset", () => {
  expect(monthEnd("2026-11", "Asia/Kolkata")).toBe("2026-11-30T18:30:00.000Z")
})

test("monthEnd after a spring-forward zone", () => {
  // Helsinki is UTC+3 on 1 Apr 2026.
  expect(monthEnd("2026-03", "Europe/Helsinki")).toBe("2026-03-31T21:00:00.000Z")
})

test("formatDuration", () => {
  expect(formatDuration(7000)).toBe("0:07")
  expect(formatDuration(65000)).toBe("1:05")
  expect(formatDuration(3723000)).toBe("1:02:03")
})

test("formatDuration pads seconds and minutes only under an hour", () => {
  expect(formatDuration(0)).toBe("0:00")
  expect(formatDuration(60000)).toBe("1:00")
  expect(formatDuration(3600000)).toBe("1:00:00")
  expect(formatDuration(36000000)).toBe("10:00:00")
})

test("relativeDate is today, yesterday, or a calendar date in the zone", () => {
  const now = new Date("2026-11-10T22:30:00Z")
  expect(relativeDate("2026-11-10T15:00:00Z", now, "UTC")).toBe("Today")
  expect(relativeDate("2026-11-09T23:00:00Z", now, "UTC")).toBe("Yesterday")
  expect(relativeDate("2026-10-26T12:00:00Z", now, "UTC")).toBe("26 Oct 2026")
  // 22:30 UTC is 00:30 the next day in Helsinki.
  expect(relativeDate("2026-11-10T22:30:00Z", now, "Europe/Helsinki")).toBe("Today")
  expect(relativeDate("2026-11-10T15:00:00Z", now, "Europe/Helsinki")).toBe("Yesterday")
})

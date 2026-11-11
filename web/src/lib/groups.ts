// Calendar keys match Postgres date_trunc in the requested IANA zone.
// Week keys are the Monday, as YYYY-MM-DD.

export type DateGroup = "week" | "month" | "year"

type CalendarDate = { year: number; month: number; day: number }

const WEEKDAY_INDEX: Record<string, number> = {
  Sun: 0,
  Mon: 1,
  Tue: 2,
  Wed: 3,
  Thu: 4,
  Fri: 5,
  Sat: 6,
}

function partsInZone(date: Date, tz: string, options: Intl.DateTimeFormatOptions): Record<string, string> {
  const format = new Intl.DateTimeFormat("en-US", { timeZone: tz, hourCycle: "h23", ...options })
  const parts: Record<string, string> = {}
  for (const part of format.formatToParts(date)) {
    if (part.type !== "literal") parts[part.type] = part.value
  }
  return parts
}

function calendarInZone(date: Date, tz: string): CalendarDate & { weekday: number } {
  const parts = partsInZone(date, tz, {
    weekday: "short",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  })
  return {
    year: Number(parts.year),
    month: Number(parts.month),
    day: Number(parts.day),
    weekday: WEEKDAY_INDEX[parts.weekday] ?? 0,
  }
}

function pad(value: number): string {
  return String(value).padStart(2, "0")
}

function addDays(date: CalendarDate, days: number): CalendarDate {
  const shifted = new Date(Date.UTC(date.year, date.month - 1, date.day + days))
  return { year: shifted.getUTCFullYear(), month: shifted.getUTCMonth() + 1, day: shifted.getUTCDate() }
}

function dayKey(date: CalendarDate): string {
  return `${date.year}-${pad(date.month)}-${pad(date.day)}`
}

function parseDayKey(key: string): CalendarDate {
  const [year, month, day] = key.split("-").map(Number)
  return { year, month, day }
}

function monthName(month: number, width: "short" | "long"): string {
  return new Intl.DateTimeFormat("en-US", { month: width, timeZone: "UTC" }).format(
    new Date(Date.UTC(2026, month - 1, 1)),
  )
}

export function groupKey(createdAt: string, by: DateGroup, tz: string): string {
  const calendar = calendarInZone(new Date(createdAt), tz)
  if (by === "year") return String(calendar.year)
  if (by === "month") return `${calendar.year}-${pad(calendar.month)}`
  const daysSinceMonday = (calendar.weekday + 6) % 7
  return dayKey(addDays(calendar, -daysSinceMonday))
}

function weekRange(key: string): string {
  const start = parseDayKey(key)
  const end = addDays(start, 6)
  const dash = "\u2013"
  if (start.year !== end.year) {
    return `${start.day} ${monthName(start.month, "short")} ${start.year} ${dash} ${end.day} ${monthName(end.month, "short")} ${end.year}`
  }
  if (start.month !== end.month) {
    return `${start.day} ${monthName(start.month, "short")} ${dash} ${end.day} ${monthName(end.month, "short")} ${end.year}`
  }
  return `${start.day} ${dash} ${end.day} ${monthName(end.month, "short")} ${end.year}`
}

export function groupLabel(key: string, by: DateGroup, now: Date, tz: string): string {
  if (by === "year") return key
  if (by === "month") {
    const [year, month] = key.split("-").map(Number)
    return `${monthName(month, "long")} ${year}`
  }
  const thisWeek = groupKey(now.toISOString(), "week", tz)
  const lastWeek = dayKey(addDays(parseDayKey(thisWeek), -7))
  if (key === thisWeek) return "This week"
  if (key === lastWeek) return "Last week"
  return weekRange(key)
}

// First instant of the month after `month` (YYYY-MM), as UTC RFC3339.
export function monthEnd(month: string, tz: string): string {
  const [year, mon] = month.split("-").map(Number)
  const nextYear = mon === 12 ? year + 1 : year
  const nextMonth = mon === 12 ? 1 : mon + 1
  return zonedMidnightUtc(nextYear, nextMonth, 1, tz).toISOString()
}

function zonedMidnightUtc(year: number, month: number, day: number, tz: string): Date {
  let utc = Date.UTC(year, month - 1, day)
  const desired = utc
  for (let pass = 0; pass < 3; pass++) {
    const parts = partsInZone(new Date(utc), tz, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    })
    let hour = Number(parts.hour)
    let wall: CalendarDate = { year: Number(parts.year), month: Number(parts.month), day: Number(parts.day) }
    if (hour === 24) {
      hour = 0
      wall = addDays(wall, 1)
    }
    const seen = Date.UTC(wall.year, wall.month - 1, wall.day, hour, Number(parts.minute), Number(parts.second))
    const delta = desired - seen
    if (delta === 0) break
    utc += delta
  }
  return new Date(utc)
}

export function formatDuration(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000))
  const seconds = total % 60
  const minutes = Math.floor(total / 60) % 60
  const hours = Math.floor(total / 3600)
  const secondText = pad(seconds)
  if (hours > 0) return `${hours}:${pad(minutes)}:${secondText}`
  return `${minutes}:${secondText}`
}

export function relativeDate(createdAt: string, now: Date, tz: string): string {
  const file = calendarInZone(new Date(createdAt), tz)
  const today = calendarInZone(now, tz)
  if (dayKey(file) === dayKey(today)) return "Today"
  if (dayKey(file) === dayKey(addDays(today, -1))) return "Yesterday"
  return `${file.day} ${monthName(file.month, "short")} ${file.year}`
}

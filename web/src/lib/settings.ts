import { useEffect, useState } from "react"
import { ApiError, api } from "./api"

// Server actions and imports keep polling while a job is queued or running.
export const pollIntervalMs = 2000

export const serverActionKinds: readonly string[] = ["clear-zero", "clear-temp", "requery-size", "thumbnails"]

export type RateLimitSettings = {
  enabled: boolean
  adminBypass: boolean
  max: number
  windowSeconds: number
  guessMax: number
  allowList: string[]
}

export type ServerSettings = {
  route: string
  randomLength: number
  assumeMime: boolean
  stripGps: boolean
  disabledExt: string[]
  maxUploadBytes: number
  defaultExpiration: string
  nameFormat: string
  datePattern: string
  wordCount: number
  wordSeparator: string
  convert: string
  rateLimit: RateLimitSettings
}

export type ActionResult = {
  count: number
  items: string[]
  note?: string
}

export type AdminJob = {
  id: number
  userId: number | null
  kind: string
  state: string
  params: unknown
  result: unknown
  error: string | null
  file: string | null
  size: number | null
  createdAt: string
  finishedAt: string | null
}

export function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return "Something went wrong."
}

// parseExtList splits on commas, trims, lowercases, strips one leading dot, and drops empties.
export function parseExtList(s: string): string[] {
  const list: string[] = []
  for (const part of s.split(",")) {
    let item = part.trim().toLowerCase()
    if (item.startsWith(".")) item = item.slice(1)
    if (item !== "") list.push(item)
  }
  return list
}

export function formatExtList(list: string[]): string {
  return list.join(", ")
}

// pollDelay is 2s while any job is still queued or running, and null when polling should stop.
export function pollDelay(states: string[]): number | null {
  return states.some((state) => state === "queued" || state === "running") ? pollIntervalMs : null
}

const pollBackoffCapMs = 30_000

// pollDelayAfter keeps polling after a failed load. The wait doubles from 2s and stops growing at 30s.
// A successful load passes the job states and a failure count of 0.
export function pollDelayAfter(states: string[] | null, failures: number): number | null {
  if (states === null) {
    const steps = Math.min(Math.max(failures, 1) - 1, 4)
    return Math.min(pollIntervalMs * 2 ** steps, pollBackoffCapMs)
  }
  return pollDelay(states)
}

export function readActionResult(result: unknown): ActionResult | null {
  if (typeof result !== "object" || result === null || !("count" in result)) return null
  const count = result.count
  if (typeof count !== "number") return null
  const rawItems = "items" in result && Array.isArray(result.items) ? result.items : []
  const items = rawItems.filter((item): item is string => typeof item === "string")
  const note = "note" in result && typeof result.note === "string" && result.note !== "" ? result.note : undefined
  return note === undefined ? { count, items } : { count, items, note }
}

export function isRunning(state: string): boolean {
  return state === "queued" || state === "running"
}

// jobListPhase is pending until a load succeeds, so a failed first load does not look like an empty list.
export function jobListPhase(loaded: boolean, count: number): "pending" | "empty" | "rows" {
  if (!loaded) return "pending"
  return count === 0 ? "empty" : "rows"
}

// usePolledList loads a job list and polls every 2s while one of the watched jobs is open.
// A failed load keeps polling, waiting longer each time up to 30s. The timer is cleared on unmount.
export function usePolledList(path: string, reload: number, kinds?: readonly string[]) {
  const [items, setItems] = useState<AdminJob[]>([])
  const [error, setError] = useState("")
  const [ready, setReady] = useState(false)
  const [loaded, setLoaded] = useState(false)

  useEffect(() => {
    let gone = false
    let timer = 0
    let failures = 0
    async function load() {
      try {
        const next = await api<AdminJob[]>("GET", path)
        if (gone) return
        failures = 0
        const relevant = kinds === undefined ? next : next.filter((item) => kinds.includes(item.kind))
        setItems(relevant)
        setLoaded(true)
        setError("")
        const delay = pollDelayAfter(
          relevant.map((item) => item.state),
          0,
        )
        if (delay !== null) timer = window.setTimeout(() => void load(), delay)
      } catch (err) {
        if (gone) return
        failures += 1
        setError(errorText(err))
        const delay = pollDelayAfter(null, failures)
        if (delay !== null) timer = window.setTimeout(() => void load(), delay)
      } finally {
        if (!gone) setReady(true)
      }
    }
    void load()
    return () => {
      gone = true
      window.clearTimeout(timer)
    }
  }, [path, reload, kinds])

  return { items, error, ready, loaded }
}

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useSearchParams } from "react-router"
import { DateRail } from "@/components/DateRail"
import { FileTile, type PanelFile } from "@/components/FileTile"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { ApiError, api } from "@/lib/api"
import { groupKey, groupLabel, monthEnd, type DateGroup } from "@/lib/groups"
import { Page } from "@/components/Page"

type GroupBy = DateGroup | "application"
type Counts = { all: number; image: number; gif: number; video: number; text: number; other: number }
type GroupRow = { key: string | null; count: number }
type FilePage = { files: PanelFile[]; next: string | null }

const GROUPS: GroupBy[] = ["week", "month", "year", "application"]
const TABS = [
  { id: "all", kind: "", label: "All", count: "all" },
  { id: "image", kind: "image", label: "Images", count: "image" },
  { id: "gif", kind: "gif", label: "GIFs", count: "gif" },
  { id: "video", kind: "video", label: "Videos", count: "video" },
  { id: "text", kind: "text", label: "Text", count: "text" },
  { id: "other", kind: "other", label: "Other", count: "other" },
] as const

function browserZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"
}

function readGroup(params: URLSearchParams): GroupBy {
  const value = params.get("by")
  return GROUPS.includes(value as GroupBy) ? (value as GroupBy) : "week"
}

function listPath(input: {
  kind: string
  sort: "date" | "application"
  q: string
  before: string | null
  cursor?: string
}): string {
  const params = new URLSearchParams()
  if (input.kind) params.set("kind", input.kind)
  params.set("sort", input.sort)
  if (input.q) params.set("q", input.q)
  if (input.before && input.sort === "date") params.set("before", input.before)
  if (input.cursor) params.set("cursor", input.cursor)
  return `/api/files?${params}`
}

function countMap(rows: GroupRow[]): Map<string, number> {
  const map = new Map<string, number>()
  for (const row of rows) map.set(row.key ?? "", row.count)
  return map
}

type Section = {
  key: string
  label: string
  count: number | null
  runs: { month: string; files: PanelFile[] }[]
}

function buildSections(files: PanelFile[], by: GroupBy, tz: string, counts: Map<string, number>, now: Date): Section[] {
  const sections: Section[] = []
  for (const file of files) {
    const key = by === "application" ? (file.application ?? "") : groupKey(file.createdAt, by, tz)
    const month = groupKey(file.createdAt, "month", tz)
    let section = sections[sections.length - 1]
    if (!section || section.key !== key) {
      const label = by === "application" ? (file.application ?? "Unknown") : groupLabel(key, by, now, tz)
      section = { key, label, count: counts.has(key) ? (counts.get(key) ?? null) : null, runs: [] }
      sections.push(section)
    }
    const run = section.runs[section.runs.length - 1]
    if (!run || run.month !== month) section.runs.push({ month, files: [file] })
    else run.files.push(file)
  }
  return sections
}

export function Files() {
  const tz = useMemo(() => browserZone(), [])
  const [params, setParams] = useSearchParams()
  const kind = params.get("kind") ?? ""
  const by = readGroup(params)
  const q = params.get("q") ?? ""
  const sort = by === "application" ? "application" : "date"
  const [draft, setDraft] = useState(q)
  const [before, setBefore] = useState<string | null>(null)
  const [files, setFiles] = useState<PanelFile[]>([])
  const [next, setNext] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [paging, setPaging] = useState(false)
  const [error, setError] = useState("")
  const [counts, setCounts] = useState<Counts | null>(null)
  const [groupCounts, setGroupCounts] = useState<Map<string, number>>(new Map())
  const [months, setMonths] = useState<{ key: string }[]>([])
  const [activeMonth, setActiveMonth] = useState<string | null>(null)
  const [revision, setRevision] = useState(0)
  const requestId = useRef(0)
  const inflight = useRef<string | null>(null)
  const nextRef = useRef<string | null>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const sentinelRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setDraft(q)
  }, [q])

  useEffect(() => {
    if (draft === q) return
    const timer = window.setTimeout(() => {
      setBefore(null)
      setParams(
        (prev) => {
          const nextParams = new URLSearchParams(prev)
          if (draft === "") nextParams.delete("q")
          else nextParams.set("q", draft)
          return nextParams
        },
        { replace: true },
      )
    }, 250)
    return () => window.clearTimeout(timer)
  }, [draft, q, setParams])

  useEffect(() => {
    window.scrollTo(0, 0)
  }, [kind, by, q, before])

  useEffect(() => {
    const id = ++requestId.current
    inflight.current = null
    nextRef.current = null
    setFiles([])
    setNext(null)
    setPaging(false)
    setLoading(true)
    setError("")
    api<FilePage>("GET", listPath({ kind, sort, q, before }))
      .then((page) => {
        if (requestId.current !== id) return
        const rows = page.files ?? []
        setFiles(rows)
        setNext(page.next)
        nextRef.current = page.next
        setActiveMonth(rows[0] ? groupKey(rows[0].createdAt, "month", tz) : null)
      })
      .catch((err: unknown) => {
        if (requestId.current !== id) return
        setError(err instanceof ApiError ? err.message : "Something went wrong.")
      })
      .finally(() => {
        if (requestId.current === id) setLoading(false)
      })
  }, [kind, sort, q, before, tz])

  useEffect(() => {
    let gone = false
    const base = new URLSearchParams()
    if (kind) base.set("kind", kind)
    if (q) base.set("q", q)
    base.set("tz", tz)
    const section = new URLSearchParams(base)
    section.set("by", by)
    const month = new URLSearchParams(base)
    month.set("by", "month")
    const jobs: Promise<GroupRow[]>[] = [api<GroupRow[]>("GET", `/api/files/groups?${section}`)]
    if (by !== "application" && by !== "month") jobs.push(api<GroupRow[]>("GET", `/api/files/groups?${month}`))
    Promise.all(jobs)
      .then((result) => {
        if (gone) return
        const [sections, monthRows] = result
        setGroupCounts(countMap(sections))
        const rail = by === "application" ? [] : (monthRows ?? sections)
        setMonths(rail.flatMap((row) => (row.key ? [{ key: row.key }] : [])))
      })
      .catch((err: unknown) => {
        if (gone) return
        setError((current) => current || (err instanceof ApiError ? err.message : "Something went wrong."))
      })
    return () => {
      gone = true
    }
  }, [kind, by, q, tz, revision])

  useEffect(() => {
    let gone = false
    const query = q === "" ? "" : `?q=${encodeURIComponent(q)}`
    api<Counts>("GET", `/api/files/counts${query}`)
      .then((value) => {
        if (!gone) setCounts(value)
      })
      .catch((err: unknown) => {
        if (gone) return
        setError((current) => current || (err instanceof ApiError ? err.message : "Something went wrong."))
      })
    return () => {
      gone = true
    }
  }, [q, revision])

  const loadMore = useCallback(async () => {
    const cursor = nextRef.current
    const id = requestId.current
    if (!cursor || inflight.current !== null) return
    inflight.current = cursor
    setPaging(true)
    try {
      const page = await api<FilePage>("GET", listPath({ kind, sort, q, before, cursor }))
      if (requestId.current !== id) return
      setFiles((current) => current.concat(page.files ?? []))
      setNext(page.next)
      nextRef.current = page.next
    } catch (err: unknown) {
      if (requestId.current !== id) return
      setError(err instanceof ApiError ? err.message : "Something went wrong.")
      setNext(null)
      nextRef.current = null
    } finally {
      if (inflight.current === cursor) inflight.current = null
      if (requestId.current === id) setPaging(false)
    }
  }, [kind, sort, q, before])

  useEffect(() => {
    if (loading || !next) return
    const el = sentinelRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    if (rect.top <= window.innerHeight + 240) void loadMore()
  }, [files, next, loading, loadMore])

  useEffect(() => {
    const el = sentinelRef.current
    if (!el || !next) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) void loadMore()
      },
      { rootMargin: "240px" },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [next, loadMore])

  useEffect(() => {
    const root = listRef.current
    if (!root || by === "application") return
    const nodes = root.querySelectorAll<HTMLElement>("[data-month]")
    const tops = new Map<string, number>()
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          const month = entry.target.getAttribute("data-month")
          if (!month) continue
          if (entry.isIntersecting) tops.set(month, entry.boundingClientRect.top)
          else tops.delete(month)
        }
        let best: string | null = null
        let bestTop = -Infinity
        for (const [month, top] of tops) {
          if (top <= 140 && top > bestTop) {
            bestTop = top
            best = month
          }
        }
        if (!best) {
          let lowest = Infinity
          for (const [month, top] of tops) {
            if (top < lowest) {
              lowest = top
              best = month
            }
          }
        }
        if (best) setActiveMonth(best)
      },
      { rootMargin: "-72px 0px -55% 0px", threshold: 0 },
    )
    nodes.forEach((node) => observer.observe(node))
    return () => observer.disconnect()
  }, [files, by, loading])

  const sections = useMemo(() => buildSections(files, by, tz, groupCounts, new Date()), [files, by, tz, groupCounts])

  function writeParams(change: (next: URLSearchParams) => void) {
    setBefore(null)
    setParams(
      (prev) => {
        const nextParams = new URLSearchParams(prev)
        change(nextParams)
        return nextParams
      },
      { replace: true },
    )
  }

  function chooseKind(nextKind: string) {
    writeParams((nextParams) => {
      if (nextKind === "") nextParams.delete("kind")
      else nextParams.set("kind", nextKind)
    })
  }

  function chooseGroup(nextGroup: GroupBy) {
    writeParams((nextParams) => {
      if (nextGroup === "week") nextParams.delete("by")
      else nextParams.set("by", nextGroup)
    })
  }

  function jump(month: string) {
    setBefore(monthEnd(month, tz))
  }

  function removeFile(name: string) {
    setFiles((current) => current.filter((file) => file.name !== name))
    setRevision((value) => value + 1)
  }

  return (
    <Page title="Files" description="Everything you've uploaded." width="full">
      <div className="flex gap-6">
      <div className="flex min-w-0 flex-1 flex-col gap-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <Field orientation="horizontal" className="w-full max-w-sm">
            <FieldLabel htmlFor="file-search">Search</FieldLabel>
            <Input
              id="file-search"
              type="search"
              value={draft}
              placeholder="Name"
              autoComplete="off"
              onChange={(event) => setDraft(event.target.value)}
            />
          </Field>
          <div className="flex items-center gap-2">
            <span id="group-by-label" className="text-sm text-muted-foreground">
              Group by
            </span>
            <ToggleGroup
              aria-labelledby="group-by-label"
              variant="outline"
              size="sm"
              spacing={0}
              value={[by]}
              onValueChange={(groupValue) => {
                const nextGroup = groupValue[0]
                if (nextGroup === "week" || nextGroup === "month" || nextGroup === "year" || nextGroup === "application") {
                  if (nextGroup !== by) chooseGroup(nextGroup)
                }
              }}
            >
              <ToggleGroupItem value="week">Week</ToggleGroupItem>
              <ToggleGroupItem value="month">Month</ToggleGroupItem>
              <ToggleGroupItem value="year">Year</ToggleGroupItem>
              <ToggleGroupItem value="application">Application</ToggleGroupItem>
            </ToggleGroup>
          </div>
        </div>
        <Tabs value={kind === "" ? "all" : kind} onValueChange={(value) => chooseKind(value === "all" ? "" : String(value))}>
          <TabsList className="h-auto max-w-full flex-wrap">
            {TABS.map((tab) => (
              <TabsTrigger key={tab.id} value={tab.id}>
                {tab.label}
                {counts ? <span className="text-muted-foreground">{counts[tab.count]}</span> : null}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
        {error !== "" ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        {loading ? (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
            {Array.from({ length: 8 }, (_, index) => (
              <Skeleton key={index} className="aspect-square" />
            ))}
          </div>
        ) : null}
        {!loading && files.length === 0 && error === "" ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No files</EmptyTitle>
              <EmptyDescription>{q === "" ? "Uploaded files will show up here." : "Nothing matches that name."}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : null}
        <div ref={listRef} className="flex flex-col gap-8">
          {sections.map((section) => (
            <section key={section.key === "" ? "unknown" : section.key} className="flex flex-col gap-3">
              <h2 className="flex items-baseline gap-2 text-sm font-medium">
                {section.label}
                {section.count !== null ? <span className="text-muted-foreground">{section.count}</span> : null}
              </h2>
              {section.runs.map((run) => (
                <div
                  key={`${section.key}:${run.month}`}
                  data-month={run.month}
                  className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5"
                >
                  {run.files.map((file) => (
                    <FileTile
                      key={file.name}
                      file={file}
                      tz={tz}
                      subtitle={by === "application" ? "date" : "application"}
                      onDeleted={removeFile}
                    />
                  ))}
                </div>
              ))}
            </section>
          ))}
        </div>
        {paging ? (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
            {Array.from({ length: 4 }, (_, index) => (
              <Skeleton key={index} className="aspect-square" />
            ))}
          </div>
        ) : null}
        <div ref={sentinelRef} className="h-8" />
      </div>
      {by !== "application" && months.length > 0 ? <DateRail months={months} active={activeMonth} onJump={jump} /> : null}
      </div>
    </Page>
  )
}

import { useEffect, useRef } from "react"
import { Button } from "@/components/ui/button"

function monthTitle(key: string): string {
  const [year, month] = key.split("-").map(Number)
  return new Intl.DateTimeFormat("en-US", { month: "long", timeZone: "UTC" }).format(new Date(Date.UTC(year, month - 1, 1)))
}

function byYear(months: { key: string }[]): { year: string; months: { key: string }[] }[] {
  const years: { year: string; months: { key: string }[] }[] = []
  for (const month of months) {
    const year = month.key.slice(0, 4)
    const last = years[years.length - 1]
    if (!last || last.year !== year) years.push({ year, months: [month] })
    else last.months.push(month)
  }
  return years
}

export function DateRail({
  months,
  active,
  onJump,
}: {
  months: { key: string }[]
  active: string | null
  onJump: (month: string) => void
}) {
  const railRef = useRef<HTMLElement>(null)

  useEffect(() => {
    const rail = railRef.current
    if (!rail || !active) return
    const item = document.getElementById(`rail-${active}`)
    if (!item) return
    const railRect = rail.getBoundingClientRect()
    const itemRect = item.getBoundingClientRect()
    if (itemRect.top >= railRect.top && itemRect.bottom <= railRect.bottom) return
    const top = itemRect.top - railRect.top + rail.scrollTop
    rail.scrollTop = top - rail.clientHeight / 2 + itemRect.height / 2
  }, [active])

  return (
    <nav
      ref={railRef}
      aria-label="Months"
      className="sticky top-6 flex max-h-[calc(100svh-3rem)] w-36 shrink-0 flex-col gap-4 self-start overflow-y-auto"
    >
      {byYear(months).map((year) => (
        <div key={year.year} className="flex flex-col gap-1">
          <p className="px-2.5 text-xs font-medium text-muted-foreground">{year.year}</p>
          {year.months.map((month) => (
            <Button
              key={month.key}
              id={`rail-${month.key}`}
              variant="ghost"
              size="sm"
              className="justify-start aria-[current=true]:bg-muted"
              aria-current={month.key === active ? true : undefined}
              onClick={() => onJump(month.key)}
            >
              {monthTitle(month.key)}
            </Button>
          ))}
        </div>
      ))}
    </nav>
  )
}

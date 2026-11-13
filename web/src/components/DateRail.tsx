import { useEffect, useRef } from "react"
import { ScrollArea } from "@/components/ui/scroll-area"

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
    const rail = railRef.current?.closest<HTMLElement>("[data-slot=scroll-area-viewport]")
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
    <ScrollArea className="sticky top-20 w-36 shrink-0 self-start *:data-[slot=scroll-area-viewport]:max-h-[calc(100svh-6rem)]">
      <nav ref={railRef} aria-label="Months" className="flex flex-col gap-4 pr-3">
        {byYear(months).map((year) => (
          <div key={year.year} className="flex flex-col gap-1">
            <p className="pl-3 text-xs font-medium tracking-wide text-muted-foreground">{year.year}</p>
            <div className="flex flex-col border-l">
              {year.months.map((month) => (
                <button
                  key={month.key}
                  id={`rail-${month.key}`}
                  type="button"
                  aria-current={month.key === active ? true : undefined}
                  onClick={() => onJump(month.key)}
                  className="-ml-px border-l-2 border-transparent py-1 pl-3 text-left text-sm text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:text-foreground focus-visible:underline aria-[current=true]:border-primary aria-[current=true]:font-medium aria-[current=true]:text-foreground"
                >
                  {monthTitle(month.key)}
                </button>
              ))}
            </div>
          </div>
        ))}
      </nav>
    </ScrollArea>
  )
}

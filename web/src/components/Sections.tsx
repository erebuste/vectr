import type { ReactNode } from "react"
import { NavLink } from "react-router"
import { cn } from "cn"
import { ScrollArea, ScrollBar } from "@/components/ui/scroll-area"
import type { Section } from "@/lib/sections"

const link =
  "rounded-md px-3 py-1.5 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors outline-none hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50 aria-[current=page]:bg-muted aria-[current=page]:text-foreground"

export function SectionLayout({
  base,
  sections,
  children,
}: {
  base: "/admin" | "/settings"
  sections: Section[]
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-6 md:flex-row md:gap-8">
      <nav aria-label="Sections" className="md:w-44 md:shrink-0">
        <ScrollArea className="md:hidden">
          <ul className="flex w-max gap-1 pb-2">
            {sections.map((s) => (
              <li key={s.slug}>
                <NavLink to={`${base}/${s.slug}`} className={link}>
                  {s.label}
                </NavLink>
              </li>
            ))}
          </ul>
          <ScrollBar orientation="horizontal" />
        </ScrollArea>
        <ul className={cn("hidden flex-col gap-1 md:sticky md:top-20 md:flex")}>
          {sections.map((s) => (
            <li key={s.slug}>
              <NavLink to={`${base}/${s.slug}`} className={cn(link, "block")}>
                {s.label}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  )
}

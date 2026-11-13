import type { ReactNode } from "react"
import { cn } from "cn"
import { Separator } from "@/components/ui/separator"
import { SidebarTrigger } from "@/components/ui/sidebar"

const widths = {
  full: "",
  wide: "mx-auto max-w-5xl",
  narrow: "mx-auto max-w-3xl",
} as const

export function Page({
  title,
  description,
  actions,
  width = "wide",
  children,
}: {
  title: string
  description?: string
  actions?: ReactNode
  width?: keyof typeof widths
  children: ReactNode
}) {
  return (
    <>
      <header className="sticky top-0 z-10 flex min-h-14 shrink-0 items-center gap-3 border-b bg-background/90 px-4 py-2 backdrop-blur md:px-6">
        <SidebarTrigger className="-ml-1" />
        <Separator orientation="vertical" className="h-5" />
        <div className="flex min-w-0 flex-1 flex-col">
          <h1 className="truncate text-base leading-tight font-semibold">{title}</h1>
          {description ? (
            <p className="truncate text-sm text-muted-foreground">{description}</p>
          ) : null}
        </div>
        {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
      </header>
      <div className="flex-1 p-4 md:p-6">
        <div className={cn("flex flex-col gap-6", widths[width])}>{children}</div>
      </div>
    </>
  )
}

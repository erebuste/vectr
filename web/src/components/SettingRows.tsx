import type { ReactNode } from "react"
import { cn } from "cn"

export function SettingGroup({
  title,
  description,
  children,
}: {
  title: string
  description?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="flex flex-col gap-3">
      <div>
        <h2 className="text-sm font-semibold">{title}</h2>
        {description ? <p className="text-sm text-muted-foreground">{description}</p> : null}
      </div>
      <div className="@container divide-y overflow-hidden rounded-xl border bg-card">{children}</div>
    </section>
  )
}

export function SettingRow({
  label,
  description,
  error,
  htmlFor,
  children,
}: {
  label: string
  description?: string
  error?: string
  htmlFor?: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-3 px-4 py-4 @lg:flex-row @lg:items-start @lg:justify-between @lg:gap-6">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <label htmlFor={htmlFor} className="text-sm leading-snug font-medium">
          {label}
        </label>
        {description ? <p className="text-sm text-muted-foreground">{description}</p> : null}
      </div>
      <div className="flex flex-col gap-1.5 @lg:w-56 @lg:shrink-0">
        {children}
        {error ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null}
      </div>
    </div>
  )
}

export function SettingFooter({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("flex items-center gap-2 border-t px-4 py-3", className)}>{children}</div>
}

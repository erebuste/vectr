import { useEffect, useState } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ScrollArea, ScrollBar } from "@/components/ui/scroll-area"
import { Skeleton } from "@/components/ui/skeleton"
import { ApiError, api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { Page } from "@/components/Page"

type TypeRow = { ext: string; files: number; bytes: number }
type StatsReply = { files: number; bytes: number; types: TypeRow[] }

function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return "Something went wrong."
}

function StatsBlock({ title, stats }: { title: string; stats: StatsReply }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>
          {stats.files} files, {formatBytes(stats.bytes)} stored
        </CardDescription>
      </CardHeader>
      <CardContent>
        <ScrollArea className="w-full">
          <table className="w-full min-w-[20rem] text-sm">
            <thead>
              <tr className="border-b text-left">
                <th className="px-3 py-2 font-medium">Type</th>
                <th className="px-3 py-2 font-medium">Files</th>
                <th className="px-3 py-2 font-medium">Storage</th>
              </tr>
            </thead>
            <tbody>
              {stats.types.length === 0 ? (
                <tr>
                  <td className="px-3 py-2 text-muted-foreground" colSpan={3}>
                    No files yet.
                  </td>
                </tr>
              ) : (
                stats.types.map((row) => (
                  <tr key={row.ext} className="border-b">
                    <td className="px-3 py-2">{row.ext === "" ? "(none)" : row.ext}</td>
                    <td className="px-3 py-2">{row.files}</td>
                    <td className="px-3 py-2">{formatBytes(row.bytes)}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
          <ScrollBar orientation="horizontal" />
        </ScrollArea>
      </CardContent>
    </Card>
  )
}

export function Stats() {
  const session = useOutletContext<Session>()
  const [mine, setMine] = useState<StatsReply | null>(null)
  const [whole, setWhole] = useState<StatsReply | null>(null)
  const [mineFailed, setMineFailed] = useState(false)
  const [wholeFailed, setWholeFailed] = useState(false)
  const [error, setError] = useState("")

  useEffect(() => {
    let gone = false
    api<StatsReply>("GET", "/api/stats")
      .then((stats) => {
        if (!gone) setMine({ ...stats, types: stats.types ?? [] })
      })
      .catch((err: unknown) => {
        if (!gone) {
          setMineFailed(true)
          setError(errorText(err))
        }
      })
    if (session.role === "admin") {
      api<StatsReply>("GET", "/api/admin/stats")
        .then((stats) => {
          if (!gone) setWhole({ ...stats, types: stats.types ?? [] })
        })
        .catch((err: unknown) => {
          if (!gone) {
            setWholeFailed(true)
            setError(errorText(err))
          }
        })
    }
    return () => {
      gone = true
    }
  }, [session.role])

  return (
    <Page title="Stats" description="Storage and upload numbers." width="wide">
      {error !== "" ? (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      ) : null}
      {mine ? <StatsBlock title="Your files" stats={mine} /> : mineFailed ? null : <Skeleton className="h-40 w-full" />}
      {session.role === "admin" && !wholeFailed ? (
        whole ? (
          <StatsBlock title="Whole server" stats={whole} />
        ) : (
          <Skeleton className="h-40 w-full" />
        )
      ) : null}
    </Page>
  )
}

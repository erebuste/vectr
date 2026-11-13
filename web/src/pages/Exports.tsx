import { useRef, useState, type ChangeEvent } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { FieldError } from "@/components/ui/field"
import { api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { errorText, jobListPhase, usePolledList, type AdminJob } from "@/lib/settings"
import { configureUpload, uploadImport } from "@/lib/upload"
import { Page } from "@/components/Page"
import { ScrollArea } from "@/components/ui/scroll-area"

type ImportReport = {
  imported: number
  skipped: { name: string; reason: string }[]
  note: string
  unlisted: number
}

function when(value: string | null): string {
  if (!value) return ""
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function exportState(state: string): string {
  switch (state) {
    case "queued":
      return "Queued"
    case "running":
      return "Building"
    case "done":
      return "Ready"
    case "failed":
      return "Failed"
    default:
      return state
  }
}

function importState(state: string): string {
  switch (state) {
    case "queued":
      return "Queued"
    case "running":
      return "Running"
    case "done":
      return "Done"
    case "failed":
      return "Failed"
    default:
      return state
  }
}

function readReport(result: unknown): ImportReport | null {
  if (typeof result !== "object" || result === null || !("imported" in result)) return null
  const record = result as { imported?: unknown; skipped?: unknown; note?: unknown; unlisted?: unknown }
  if (typeof record.imported !== "number") return null
  const skipped = Array.isArray(record.skipped)
    ? record.skipped.flatMap((item) => {
        if (typeof item !== "object" || item === null) return []
        const row = item as { name?: unknown; reason?: unknown }
        if (typeof row.name !== "string") return []
        return [{ name: row.name, reason: typeof row.reason === "string" ? row.reason : "" }]
      })
    : []
  return {
    imported: record.imported,
    skipped,
    note: typeof record.note === "string" ? record.note : "",
    unlisted: typeof record.unlisted === "number" ? record.unlisted : 0,
  }
}

function ExportRow({ job, onDelete }: { job: AdminJob; onDelete: (id: number) => void }) {
  const size = job.size === null ? "—" : formatBytes(job.size)
  return (
    <li className="flex flex-col gap-2 border-b py-3">
      <p>
        <span className="font-medium">{exportState(job.state)}</span>
        {" · "}
        {size}
        {" · "}
        {when(job.createdAt)}
      </p>
      {job.error ? <FieldError>{job.error}</FieldError> : null}
      <div className="flex flex-wrap gap-2">
        {job.state === "done" ? (
          <Button nativeButton={false} variant="outline" render={<a href={`/api/exports/${job.id}/download`} />}>
            Download
          </Button>
        ) : null}
        <Button type="button" variant="outline" onClick={() => onDelete(job.id)}>
          Delete
        </Button>
      </div>
    </li>
  )
}

function ImportRow({ job }: { job: AdminJob }) {
  const report = readReport(job.result)
  return (
    <li className="flex flex-col gap-1 border-b py-3">
      <p>
        <span className="font-medium">{importState(job.state)}</span>
        {" · "}
        {when(job.finishedAt ?? job.createdAt)}
      </p>
      {job.error ? <FieldError>{job.error}</FieldError> : null}
      {report ? (
        <div className="flex flex-col gap-1">
          <p>Imported {report.imported}.</p>
          {report.unlisted > 0 ? <p>Unlisted: {report.unlisted}</p> : null}
          {report.note !== "" ? <p>{report.note}</p> : null}
          {report.skipped.length > 0 ? (
            <div>
              <p>Skipped</p>
              <ScrollArea className="*:data-[slot=scroll-area-viewport]:max-h-40">
                <ul className="break-all">
                {report.skipped.map((item, index) => (
                  <li key={`${item.name}-${index}`}>
                    {item.name} — {item.reason}
                  </li>
                ))}
              </ul>
              </ScrollArea>
            </div>
          ) : null}
        </div>
      ) : null}
    </li>
  )
}

export function Exports() {
  const session = useOutletContext<Session>()
  const inputRef = useRef<HTMLInputElement>(null)
  const [exportReload, setExportReload] = useState(0)
  const [importReload, setImportReload] = useState(0)
  const exports = usePolledList("/api/exports", exportReload)
  const imports = usePolledList("/api/imports", importReload)
  const [exportError, setExportError] = useState("")
  const [exportPending, setExportPending] = useState(false)
  const [deleteId, setDeleteId] = useState<number | null>(null)
  const [importError, setImportError] = useState("")
  const [importing, setImporting] = useState(false)
  const [sent, setSent] = useState(0)
  const [total, setTotal] = useState(0)

  async function startExport() {
    setExportError("")
    setExportPending(true)
    try {
      await api("POST", "/api/exports")
      setExportReload((current) => current + 1)
    } catch (err) {
      setExportError(errorText(err))
    } finally {
      setExportPending(false)
    }
  }

  async function removeExport(id: number) {
    setDeleteId(null)
    setExportError("")
    try {
      await api("DELETE", `/api/exports/${id}`)
      setExportReload((current) => current + 1)
    } catch (err) {
      setExportError(errorText(err))
    }
  }

  async function onImport(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]
    event.target.value = ""
    if (!file) return
    setImportError("")
    setImporting(true)
    setSent(0)
    setTotal(file.size)
    configureUpload({ chunkBytes: session.chunkBytes })
    try {
      await uploadImport(file, (nextSent, nextTotal) => {
        setSent(nextSent)
        setTotal(nextTotal)
      })
      setImportReload((current) => current + 1)
    } catch (err) {
      setImportError(errorText(err))
    } finally {
      setImporting(false)
    }
  }

  const width = total === 0 ? 0 : Math.min(100, (sent / total) * 100)
  const exportPhase = jobListPhase(exports.loaded, exports.items.length)
  const importPhase = jobListPhase(imports.loaded, imports.items.length)

  return (
    <Page title="Exports" description="Download everything you've uploaded, or restore an export." width="wide">
      <Card>
        <CardHeader>
          <CardTitle>Export</CardTitle>
          <CardDescription>
            A zip of every file on this account. It is built in the background and kept for 7 days. Queued and building
            exports refresh every 2 seconds.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {exports.error !== "" ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{exports.error}</AlertDescription>
            </Alert>
          ) : null}
          {exportError !== "" ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{exportError}</AlertDescription>
            </Alert>
          ) : null}
          {exportPhase === "pending" ? (
            exports.error === "" ? <p>Loading exports…</p> : null
          ) : exportPhase === "empty" ? (
            <p>No exports yet.</p>
          ) : (
            <ul aria-live="polite" className="flex flex-col">
              {exports.items.map((job) => (
                <ExportRow key={job.id} job={job} onDelete={setDeleteId} />
              ))}
            </ul>
          )}
        </CardContent>
        <CardFooter>
          <Button type="button" disabled={exportPending} onClick={() => void startExport()}>
            Export my files
          </Button>
        </CardFooter>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Import</CardTitle>
          <CardDescription>
            Import a Vectr export zip. The zip itself has no size limit; each file inside it does. The upload shows its
            progress, then the job appears below.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {imports.error !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{imports.error}</AlertDescription>
            </Alert>
          ) : null}
          {importError !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{importError}</AlertDescription>
            </Alert>
          ) : null}
          {importing ? (
            <div className="flex flex-col gap-2">
              <p>
                {formatBytes(sent)} / {formatBytes(total)}
              </p>
              <div
                className="h-2 overflow-hidden rounded-full bg-muted"
                role="progressbar"
                aria-valuemin={0}
                aria-valuemax={total}
                aria-valuenow={sent}
                aria-label="Import upload"
              >
                <div className="h-full bg-primary" style={{ width: `${width}%` }} />
              </div>
            </div>
          ) : null}
          <Button type="button" variant="outline" disabled={importing} onClick={() => inputRef.current?.click()}>
            Choose a Vectr export
          </Button>
          <input
            ref={inputRef}
            className="hidden"
            type="file"
            accept=".zip,application/zip"
            onChange={(event) => void onImport(event)}
          />
          {importPhase === "pending" ? (
            imports.error === "" ? <p>Loading imports…</p> : null
          ) : importPhase === "empty" ? (
            <p>No imports yet.</p>
          ) : (
            <ul aria-live="polite" className="flex flex-col">
              {imports.items.map((job) => (
                <ImportRow key={job.id} job={job} />
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
      <AlertDialog open={deleteId !== null} onOpenChange={(open) => !open && setDeleteId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete this export?</AlertDialogTitle>
            <AlertDialogDescription>The zip is removed. A running export cannot be deleted.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (deleteId !== null) void removeExport(deleteId)
              }}
            >
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Page>
  )
}

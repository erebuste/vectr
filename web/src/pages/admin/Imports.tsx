import { useState, type FormEvent } from "react"
import { Link } from "react-router"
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
import { SettingFooter, SettingGroup } from "@/components/SettingRows"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { ScrollArea } from "@/components/ui/scroll-area"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { errorText, isRunning, jobListPhase, usePolledList, type AdminJob } from "@/lib/settings"

const required = "The database address, uploads folder and user are required."

type ImportReport = {
  found: number
  imported: number
  alreadyPresent: number | null
  skipped: { name: string; reason: string }[]
  notes: { name: string; text: string }[]
  unlisted: number
  note: string
}

function when(value: string | null): string {
  if (!value) return ""
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function stateLabel(state: string): string {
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

function kindLabel(kind: string): string {
  if (kind === "import-zipline") return "Zipline import"
  if (kind === "import-vectr") return "Vectr import"
  return kind
}

function readReport(result: unknown): ImportReport | null {
  if (typeof result !== "object" || result === null || !("found" in result) || typeof result.found !== "number") {
    return null
  }
  const record = result as {
    imported?: unknown
    alreadyPresent?: unknown
    skipped?: unknown
    notes?: unknown
    unlisted?: unknown
    note?: unknown
  }
  const skipped = Array.isArray(record.skipped)
    ? record.skipped.flatMap((item) => {
        if (typeof item !== "object" || item === null) return []
        const row = item as { name?: unknown; reason?: unknown }
        if (typeof row.name !== "string") return []
        return [{ name: row.name, reason: typeof row.reason === "string" ? row.reason : "" }]
      })
    : []
  const notes = Array.isArray(record.notes)
    ? record.notes.flatMap((item) => {
        if (typeof item !== "object" || item === null) return []
        const row = item as { name?: unknown; text?: unknown }
        if (typeof row.name !== "string") return []
        return [{ name: row.name, text: typeof row.text === "string" ? row.text : "" }]
      })
    : []
  return {
    found: result.found,
    imported: typeof record.imported === "number" ? record.imported : 0,
    alreadyPresent: typeof record.alreadyPresent === "number" ? record.alreadyPresent : null,
    skipped,
    notes,
    unlisted: typeof record.unlisted === "number" ? record.unlisted : 0,
    note: typeof record.note === "string" ? record.note : "",
  }
}

function ziplineFields(params: unknown): { uploadsDir: string; user: string; dryRun: boolean } {
  if (typeof params !== "object" || params === null) return { uploadsDir: "", user: "", dryRun: false }
  const record = params as { uploadsDir?: unknown; user?: unknown; dryRun?: unknown }
  return {
    uploadsDir: typeof record.uploadsDir === "string" ? record.uploadsDir : "",
    user: typeof record.user === "string" ? record.user : "",
    dryRun: record.dryRun === true,
  }
}

function ImportJob({ job }: { job: AdminJob }) {
  const report = readReport(job.result)
  const fields = ziplineFields(job.params)
  return (
    <li className="flex flex-col gap-1 border-b py-3">
      <p>
        <span className="font-medium">{kindLabel(job.kind)}</span>
        {job.kind === "import-zipline" ? ` · ${fields.dryRun ? "Dry run" : "Import"}` : ""}
        {" · "}
        {stateLabel(job.state)}
        {" · "}
        {when(job.finishedAt ?? job.createdAt)}
      </p>
      {fields.user !== "" ? <p>User: {fields.user}</p> : null}
      {fields.uploadsDir !== "" ? <p className="break-all">Folder: {fields.uploadsDir}</p> : null}
      {job.error ? <FieldError>{job.error}</FieldError> : null}
      {report ? (
        <div className="flex flex-col gap-1">
          <p>
            Found {report.found}, imported {report.imported}
            {report.alreadyPresent === null ? "" : `, already present ${report.alreadyPresent}`}.
          </p>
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
          {report.notes.length > 0 ? (
            <div>
              <p>Notes</p>
              <ScrollArea className="*:data-[slot=scroll-area-viewport]:max-h-40">
                <ul className="break-all">
                  {report.notes.map((item, index) => (
                    <li key={`${item.name}-${index}`}>
                      {item.name} — {item.text}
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

export function Imports() {
  const [databaseUrl, setDatabaseUrl] = useState("")
  const [uploadsDir, setUploadsDir] = useState("")
  const [user, setUser] = useState("")
  const [databaseError, setDatabaseError] = useState("")
  const [uploadsError, setUploadsError] = useState("")
  const [userError, setUserError] = useState("")
  const [formError, setFormError] = useState("")
  const [pending, setPending] = useState("")
  const [confirmReal, setConfirmReal] = useState(false)
  const [reload, setReload] = useState(0)
  const { items, error: listError, ready, loaded } = usePolledList("/api/admin/imports", reload)
  const busy = items.some((job) => isRunning(job.state))

  function clearErrors() {
    setDatabaseError("")
    setUploadsError("")
    setUserError("")
    setFormError("")
  }

  function place(message: string) {
    const text = message.toLowerCase()
    if (text.includes("uploads folder") && !text.includes("database address")) {
      setUploadsError(message)
      return
    }
    if (
      text === "no such user." ||
      (text.includes("user") && !text.includes("database") && !text.includes("uploads"))
    ) {
      setUserError(message)
      return
    }
    if (text.includes("database") && !text.includes("uploads folder")) {
      setDatabaseError(message)
      return
    }
    setFormError(message)
  }

  async function start(dryRun: boolean) {
    clearErrors()
    if (databaseUrl.trim() === "" || uploadsDir.trim() === "" || user.trim() === "") {
      setFormError(required)
      setConfirmReal(false)
      return
    }
    setPending(dryRun ? "dry" : "real")
    try {
      await api("POST", "/api/admin/imports/zipline", {
        databaseUrl: databaseUrl.trim(),
        uploadsDir: uploadsDir.trim(),
        user: user.trim(),
        dryRun,
      })
      setConfirmReal(false)
      setReload((current) => current + 1)
    } catch (err) {
      setConfirmReal(false)
      place(errorText(err))
    } finally {
      setPending("")
    }
  }

  function onDryRun(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void start(true)
  }

  if (!ready) return <Skeleton className="h-64 w-full" />

  return (
    <div className="flex flex-col gap-6">
      <SettingGroup
        title="Import from Zipline"
        description={
          <>
            Run a dry run first. The real import uses the same report and leaves Zipline unchanged. To restore a Vectr
            export, use{" "}
            <Link to="/exports" className="underline underline-offset-4 hover:text-foreground">
              Exports → Import
            </Link>
            .
          </>
        }
      >
        <form onSubmit={onDryRun} className="contents" autoComplete="off">
          <div className="p-4">
            <FieldGroup>
              <Field data-invalid={databaseError !== "" || undefined}>
                <FieldLabel htmlFor="zipline-database">Database address</FieldLabel>
                <Input
                  id="zipline-database"
                  type="password"
                  autoComplete="off"
                  value={databaseUrl}
                  aria-invalid={databaseError !== "" || undefined}
                  onChange={(event) => setDatabaseUrl(event.target.value)}
                  required
                />
                <FieldDescription>
                  The address is only sent to the server; it is never shown in job lists or reports.
                </FieldDescription>
                <FieldError>{databaseError}</FieldError>
              </Field>
              <Field data-invalid={uploadsError !== "" || undefined}>
                <FieldLabel htmlFor="zipline-uploads">Uploads folder</FieldLabel>
                <Input
                  id="zipline-uploads"
                  value={uploadsDir}
                  spellCheck={false}
                  aria-invalid={uploadsError !== "" || undefined}
                  onChange={(event) => setUploadsDir(event.target.value)}
                  required
                />
                <FieldDescription>A folder inside /import in the Vectr container.</FieldDescription>
                <FieldError>{uploadsError}</FieldError>
              </Field>
              <Field data-invalid={userError !== "" || undefined}>
                <FieldLabel htmlFor="zipline-user">Vectr user</FieldLabel>
                <Input
                  id="zipline-user"
                  value={user}
                  autoComplete="off"
                  aria-invalid={userError !== "" || undefined}
                  onChange={(event) => setUser(event.target.value)}
                  required
                />
                <FieldDescription>Imported files are added to this account.</FieldDescription>
                <FieldError>{userError}</FieldError>
              </Field>
            </FieldGroup>
          </div>
          <SettingFooter className="flex-col items-start gap-3">
            {formError !== "" ? (
              <Alert variant="destructive">
                <AlertDescription>{formError}</AlertDescription>
              </Alert>
            ) : null}
            <div className="flex flex-wrap gap-2">
              <Button type="submit" disabled={pending !== "" || busy}>
                Dry run
              </Button>
              <Button
                type="button"
                variant="outline"
                disabled={pending !== "" || busy}
                onClick={() => setConfirmReal(true)}
              >
                Import
              </Button>
            </div>
          </SettingFooter>
        </form>
      </SettingGroup>
      <SettingGroup title="Imports" description="Zipline and Vectr imports. Running jobs refresh every 2 seconds.">
        <div className="p-4">
          {listError !== "" ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{listError}</AlertDescription>
            </Alert>
          ) : null}
          {jobListPhase(loaded, items.length) === "empty" ? (
            <p>No imports yet.</p>
          ) : jobListPhase(loaded, items.length) === "rows" ? (
            <ul aria-live="polite" className="flex flex-col">
              {items.map((job) => (
                <ImportJob key={job.id} job={job} />
              ))}
            </ul>
          ) : null}
        </div>
      </SettingGroup>
      <AlertDialog open={confirmReal} onOpenChange={setConfirmReal}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Import from Zipline?</AlertDialogTitle>
            <AlertDialogDescription>
              This copies files into {user.trim() === "" ? "the Vectr user" : user.trim()}. Zipline's data is not
              modified.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction type="button" disabled={pending !== ""} onClick={() => void start(false)}>
              Import for real
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

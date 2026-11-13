import { useEffect, useState } from "react"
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
import { SettingGroup } from "@/components/SettingRows"
import { FieldError } from "@/components/ui/field"
import { ScrollArea } from "@/components/ui/scroll-area"
import { Switch } from "@/components/ui/switch"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import {
  errorText,
  isRunning,
  jobListPhase,
  readActionResult,
  serverActionKinds,
  usePolledList,
  type AdminJob,
} from "@/lib/settings"

function when(value: string | null): string {
  if (!value) return ""
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function kindLabel(kind: string): string {
  switch (kind) {
    case "clear-zero":
      return "Clear zero-byte files"
    case "clear-temp":
      return "Clear temp files"
    case "requery-size":
      return "Re-check file sizes"
    case "thumbnails":
      return "Generate thumbnails"
    default:
      return kind
  }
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

function JobResult({ job }: { job: AdminJob }) {
  const result = readActionResult(job.result)
  return (
    <li className="flex flex-col gap-1 border-b py-3">
      <p>
        <span className="font-medium">{kindLabel(job.kind)}</span>
        {" · "}
        {stateLabel(job.state)}
        {" · "}
        {when(job.finishedAt ?? job.createdAt)}
      </p>
      {job.error ? <FieldError>{job.error}</FieldError> : null}
      {result ? (
        <div className="flex flex-col gap-1">
          <p>Count: {result.count}</p>
          {result.note ? <p>{result.note}</p> : null}
          {result.items.length > 0 ? (
            <ScrollArea className="*:data-[slot=scroll-area-viewport]:max-h-40">
              <ul className="font-mono text-sm break-all">
              {result.items.map((item, index) => (
                <li key={`${item}-${index}`}>{item}</li>
              ))}
            </ul>
            </ScrollArea>
          ) : null}
        </div>
      ) : null}
    </li>
  )
}

export function ServerActions() {
  const [reload, setReload] = useState(0)
  const { items, error: listError, ready, loaded } = usePolledList("/api/admin/actions", reload, serverActionKinds)
  const [zeroCount, setZeroCount] = useState<number | null>(null)
  const [zeroError, setZeroError] = useState("")
  const [deleteMissing, setDeleteMissing] = useState(false)
  const [redoAll, setRedoAll] = useState(false)
  const [confirmZero, setConfirmZero] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [pending, setPending] = useState("")
  const [actionError, setActionError] = useState("")
  const [failedKind, setFailedKind] = useState("")

  const clearRunning = items.some((job) => job.kind === "clear-zero" && isRunning(job.state))

  useEffect(() => {
    if (!ready || clearRunning) return
    let gone = false
    api<{ count: number }>("GET", "/api/admin/actions/zero-files")
      .then((body) => {
        if (gone) return
        setZeroCount(body.count)
        setZeroError("")
      })
      .catch((err) => {
        if (!gone) setZeroError(errorText(err))
      })
    return () => {
      gone = true
    }
  }, [ready, clearRunning])

  async function run(kind: string, body: Record<string, boolean>) {
    setActionError("")
    setFailedKind("")
    setPending(kind)
    try {
      await api("POST", `/api/admin/actions/${kind}`, body)
      setConfirmZero(false)
      setConfirmDelete(false)
      setReload((current) => current + 1)
    } catch (err) {
      setFailedKind(kind)
      setActionError(errorText(err))
    } finally {
      setPending("")
    }
  }

  function errorFor(kind: string): string {
    return failedKind === kind ? actionError : ""
  }

  if (!ready) return <Skeleton className="h-80 w-full" />

  return (
    <div className="flex flex-col gap-6">
      {listError !== "" ? (
        <Alert variant="destructive">
          <AlertDescription>{listError}</AlertDescription>
        </Alert>
      ) : null}
      <SettingGroup title="Clear zero-byte files" description="Deletes files recorded as 0 bytes, and their rows, after you confirm.">
        <div className="p-4 flex flex-col gap-3">
          <p>{zeroCount === null ? "Counting zero-byte files." : `${zeroCount} zero-byte files.`}</p>
          <FieldError>{zeroError}</FieldError>
          <FieldError>{errorFor("clear-zero")}</FieldError>
        </div>
        <div className="flex items-center gap-2 border-t px-4 py-3">
          <Button type="button" disabled={pending !== "" || zeroCount === null || zeroError !== ""} onClick={() => setConfirmZero(true)}>
            Clear zero-byte files
          </Button>
        </div>
      </SettingGroup>
      <SettingGroup title="Clear temp files" description="Deletes leftovers in the temp folder older than one hour. An upload in progress or an export that is still building is kept.">
        <div className="p-4">
          <FieldError>{errorFor("clear-temp")}</FieldError>
        </div>
        <div className="flex items-center gap-2 border-t px-4 py-3">
          <Button type="button" disabled={pending !== ""} onClick={() => void run("clear-temp", {})}>
            Clear temp files
          </Button>
        </div>
      </SettingGroup>
      <SettingGroup title="Re-check file sizes" description="Re-reads every file's size from disk and corrects the records. Missing files are listed.">
        <div className="p-4 flex flex-col gap-3">
          <div className="flex items-start justify-between gap-4">
            <div className="flex flex-col gap-1">
              <label htmlFor="delete-missing" className="text-sm font-medium">Delete missing files</label>
              <p className="text-sm text-muted-foreground">When this is ticked, records for files missing from disk are deleted too.</p>
            </div>
            <Switch id="delete-missing" checked={deleteMissing} onCheckedChange={setDeleteMissing} />
          </div>
          <FieldError>{errorFor("requery-size")}</FieldError>
        </div>
        <div className="flex items-center gap-2 border-t px-4 py-3">
          <Button
            type="button"
            disabled={pending !== ""}
            onClick={() => {
              if (deleteMissing) setConfirmDelete(true)
              else void run("requery-size", { deleteMissing: false })
            }}
          >
            Re-check file sizes
          </Button>
        </div>
      </SettingGroup>
      <SettingGroup title="Generate thumbnails" description="Queues thumbnail work in the background.">
        <div className="p-4 flex flex-col gap-3">
          <div className="flex items-start justify-between gap-4">
            <div className="flex flex-col gap-1">
              <label htmlFor="redo-all" className="text-sm font-medium">Redo all thumbnails</label>
              <p className="text-sm text-muted-foreground">Leave this off to queue only missing or failed thumbnails.</p>
            </div>
            <Switch id="redo-all" checked={redoAll} onCheckedChange={setRedoAll} />
          </div>
          <FieldError>{errorFor("thumbnails")}</FieldError>
        </div>
        <div className="flex items-center gap-2 border-t px-4 py-3">
          <Button type="button" disabled={pending !== ""} onClick={() => void run("thumbnails", { all: redoAll })}>
            Generate thumbnails
          </Button>
        </div>
      </SettingGroup>
      <SettingGroup title="Recent actions" description="Running jobs refresh every 2 seconds.">
        <div className="p-4">
          {jobListPhase(loaded, items.length) === "empty" ? (
            <p>No server actions yet.</p>
          ) : jobListPhase(loaded, items.length) === "rows" ? (
            <ul aria-live="polite" className="flex flex-col">
              {items.map((job) => (
                <JobResult key={job.id} job={job} />
              ))}
            </ul>
          ) : null}
        </div>
      </SettingGroup>
      <AlertDialog open={confirmZero} onOpenChange={setConfirmZero}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Clear zero-byte files?</AlertDialogTitle>
            <AlertDialogDescription>
              {zeroCount ?? 0} zero-byte files will be deleted, along with their records.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction type="button" disabled={pending !== ""} onClick={() => void run("clear-zero", {})}>
              Delete zero-byte files
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete missing records?</AlertDialogTitle>
            <AlertDialogDescription>
              Files missing from disk will be listed, and their records will be deleted.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              type="button"
              disabled={pending !== ""}
              onClick={() => void run("requery-size", { deleteMissing: true })}
            >
              Re-check and delete missing
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

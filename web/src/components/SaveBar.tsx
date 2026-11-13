import { useEffect, useRef } from "react"
import { useBlocker } from "react-router"
import { Loader2Icon } from "lucide-react"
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
import { shouldBlock } from "@/lib/dirty"

export function SaveBar({
  dirty,
  pending,
  error,
  note,
  form,
  onReset,
}: {
  dirty: boolean
  pending: boolean
  error?: string
  note?: string
  form: string
  onReset: () => void
}) {
  if (!dirty && !pending && !error && !note) return null
  const status = error ? error : dirty ? "Unsaved changes" : note
  return (
    <div
      role="status"
      className="sticky bottom-4 z-10 flex items-center gap-3 rounded-xl border bg-popover px-4 py-3 shadow-lg"
    >
      <p className={error ? "min-w-0 flex-1 text-sm text-destructive" : "min-w-0 flex-1 text-sm text-muted-foreground"}>
        {status}
      </p>
      <Button type="button" variant="outline" disabled={pending || !dirty} onClick={onReset}>
        Reset
      </Button>
      <Button type="submit" form={form} disabled={pending || !dirty}>
        {pending ? <Loader2Icon className="animate-spin" /> : null}
        Save
      </Button>
    </div>
  )
}

// The confirm dialog for leaving with unsaved edits; render it in the section.
export function useLeaveGuard(dirty: boolean) {
  const leaving = useRef(false)
  const blocker = useBlocker(({ currentLocation, nextLocation }) =>
    shouldBlock(dirty, currentLocation.pathname, nextLocation.pathname),
  )

  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [dirty])

  if (blocker.state !== "blocked") return null
  return (
    <AlertDialog open onOpenChange={(open) => (open || leaving.current ? undefined : blocker.reset())}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Leave without saving?</AlertDialogTitle>
          <AlertDialogDescription>Your changes to this section will be lost.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Stay</AlertDialogCancel>
          <AlertDialogAction type="button" onClick={() => {
              leaving.current = true
              blocker.proceed()
            }}>
            Leave
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

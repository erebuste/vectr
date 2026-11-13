import { useEffect, useState } from "react"
import { useBlocker } from "react-router"
import { Loader2Icon } from "lucide-react"
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { leaveAction, shouldBlock } from "@/lib/dirty"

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
  // "Saved." is shown briefly, then the bar hides; the next edit hides it at once.
  const [noteShown, setNoteShown] = useState(false)
  useEffect(() => {
    if (!note || dirty) {
      setNoteShown(false)
      return
    }
    setNoteShown(true)
    const timer = window.setTimeout(() => setNoteShown(false), 3000)
    return () => window.clearTimeout(timer)
  }, [note, dirty])

  const showNote = noteShown && !dirty
  if (!dirty && !pending && !error && !showNote) return null
  return (
    <div className="sticky bottom-0 z-10 -mx-4 -mb-4 flex items-center gap-3 border-t bg-background px-4 py-3 md:-mx-6 md:-mb-6 md:px-6">
      {error ? (
        <p role="alert" className="min-w-0 flex-1 text-sm text-destructive">
          {error}
        </p>
      ) : (
        <p role="status" className="min-w-0 flex-1 text-sm text-muted-foreground">
          {dirty ? "Unsaved changes" : note}
        </p>
      )}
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

// Set before a deliberate full-page navigation (sign out) so the unsaved-changes prompt stays quiet.
let unloadPromptOff = false
export function skipUnloadPrompt() {
  unloadPromptOff = true
}

// The confirm dialog for leaving with unsaved edits; render it in the section.
export function useLeaveGuard(dirty: boolean) {
  const blocker = useBlocker(({ currentLocation, nextLocation }) =>
    shouldBlock(dirty, currentLocation.pathname, nextLocation.pathname),
  )
  const action = leaveAction(dirty, blocker.state)

  // A navigation blocked while a save was pending proceeds on its own once the save succeeds:
  // the form is clean by then, so there is nothing left to lose.
  useEffect(() => {
    if (action === "proceed") blocker.proceed?.()
  }, [action, blocker])

  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => {
      if (!unloadPromptOff) event.preventDefault()
    }
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [dirty])

  if (action !== "ask") return null
  return (
    <AlertDialog open onOpenChange={(open) => (open ? undefined : blocker.reset?.())}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Leave without saving?</AlertDialogTitle>
          <AlertDialogDescription>Your changes to this section will be lost.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <Button type="button" variant="outline" onClick={() => blocker.reset?.()}>
            Stay
          </Button>
          <Button type="button" onClick={() => blocker.proceed?.()}>
            Leave
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

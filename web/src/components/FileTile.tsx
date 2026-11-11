import { useEffect, useRef, useState } from "react"
import { EllipsisIcon } from "lucide-react"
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
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { ApiError, api } from "@/lib/api"
import { formatDuration, relativeDate } from "@/lib/groups"
import { cn } from "cn"

export type PanelFile = {
  name: string
  originalName: string
  url: string
  kind: string
  mime: string
  size: number
  application: string | null
  createdAt: string
  durationMs: number | null
  thumb: boolean
  hasPassword: boolean
  expiresAt: string | null
  maxViews: number | null
  views: number
}

function extensionOf(name: string): string {
  const dot = name.lastIndexOf(".")
  if (dot <= 0 || dot === name.length - 1) return "FILE"
  return name.slice(dot + 1).toUpperCase()
}

// GIF hover uses the owner-only /raw route: the public link would count a view and may be locked.
export function tileImageSrc(file: PanelFile, hover: boolean): string | null {
  const base = `/api/files/${encodeURIComponent(file.name)}`
  if (hover && file.kind === "gif") return `${base}/raw`
  return file.thumb ? `${base}/thumb` : null
}

function Placeholder({ kind, name }: { kind: string; name: string }) {
  if (kind === "text") {
    return (
      <span className="flex w-full flex-col gap-1.5 px-4">
        <span className="h-2 w-3/4 rounded-sm bg-foreground/15" />
        <span className="h-2 w-full rounded-sm bg-foreground/15" />
        <span className="h-2 w-5/6 rounded-sm bg-foreground/15" />
        <span className="h-2 w-2/3 rounded-sm bg-foreground/15" />
      </span>
    )
  }
  const label = kind === "other" ? extensionOf(name) : kind === "gif" ? "GIF" : kind === "video" ? "Video" : "Image"
  return <span className="text-sm font-medium tracking-wide">{label}</span>
}

export function FileTile({
  file,
  tz,
  subtitle,
  onDeleted,
}: {
  file: PanelFile
  tz: string
  subtitle: "application" | "date"
  onDeleted: (name: string) => void
}) {
  const videoRef = useRef<HTMLVideoElement>(null)
  const noteTimer = useRef<number | null>(null)
  const [hover, setHover] = useState(false)
  const [playing, setPlaying] = useState(false)
  const [note, setNote] = useState("")
  const [confirm, setConfirm] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [deleteError, setDeleteError] = useState("")
  const label = file.originalName !== "" ? file.originalName : file.name
  const line = subtitle === "date" ? relativeDate(file.createdAt, new Date(), tz) : (file.application ?? "Unknown")
  const imageSrc = tileImageSrc(file, hover)

  useEffect(() => {
    return () => {
      if (noteTimer.current !== null) window.clearTimeout(noteTimer.current)
    }
  }, [])

  useEffect(() => {
    const video = videoRef.current
    if (!video || !hover || file.kind !== "video" || !file.thumb) return
    void video.play().catch(() => {})
  }, [hover, file.kind, file.thumb])

  function flash(message: string) {
    setNote(message)
    if (noteTimer.current !== null) window.clearTimeout(noteTimer.current)
    noteTimer.current = window.setTimeout(() => setNote(""), 1500)
  }

  function onEnter() {
    setHover(true)
  }

  function onLeave() {
    const video = videoRef.current
    if (video) {
      video.pause()
      video.currentTime = 0
    }
    setPlaying(false)
    setHover(false)
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(file.url)
      flash("Copied")
    } catch {
      flash("Couldn't copy")
    }
  }

  async function remove() {
    setDeleting(true)
    setDeleteError("")
    try {
      await api("DELETE", `/api/files/${encodeURIComponent(file.name)}`)
      setConfirm(false)
      onDeleted(file.name)
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : "Something went wrong.")
    } finally {
      setDeleting(false)
    }
  }

  return (
    <article className="relative min-w-0" onPointerEnter={onEnter} onPointerLeave={onLeave}>
      <a href={file.url} target="_blank" rel="noopener noreferrer" className="block min-w-0">
        <span className="relative flex aspect-square items-center justify-center overflow-hidden rounded-lg bg-muted">
          {imageSrc ? <img src={imageSrc} alt="" className="size-full object-cover" /> : <Placeholder kind={file.kind} name={file.name} />}
          {file.kind === "video" && file.thumb ? (
            <video
              ref={videoRef}
              className={cn("absolute inset-0 size-full object-cover", !playing && "invisible")}
              src={hover ? `/api/files/${encodeURIComponent(file.name)}/preview` : undefined}
              muted
              loop
              playsInline
              preload="none"
              onPlaying={() => setPlaying(true)}
            />
          ) : null}
          {file.kind === "video" && file.durationMs !== null ? (
            <Badge variant="secondary" className="absolute right-1.5 bottom-1.5">
              {formatDuration(file.durationMs)}
            </Badge>
          ) : null}
          {note !== "" ? <Badge className="absolute top-1.5 left-1.5">{note}</Badge> : null}
        </span>
        <span className="flex flex-col gap-0.5 pt-2">
          <span className="truncate text-sm">{label}</span>
          <span className="truncate text-xs text-muted-foreground">{line}</span>
        </span>
      </a>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={`Actions for ${label}`}
              className="absolute top-1.5 right-1.5 bg-background/80"
            />
          }
        >
          <EllipsisIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuItem onClick={() => void copyLink()}>Copy link</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={() => setConfirm(true)}>
              Delete
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      <AlertDialog open={confirm} onOpenChange={setConfirm}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete this file?</AlertDialogTitle>
            <AlertDialogDescription>{label} will be removed.</AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{deleteError}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void remove()}>
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </article>
  )
}

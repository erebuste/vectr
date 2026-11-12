import { useEffect, useRef, useState, type ChangeEvent, type DragEvent } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { ApiError, api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { errorText as settingsError } from "@/lib/settings"
import { configureUpload, uploadFile, type UploadOptions } from "@/lib/upload"

const selectClass =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"

type RowState = "queued" | "uploading" | "done" | "error"

type Row = {
  key: string
  name: string
  sent: number
  total: number
  url: string
  error: string
  state: RowState
}

type DefaultsWire = {
  nameFormat?: string
  convert?: string
  keepName?: boolean
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error && err.name !== "AbortError") return err.message
  return "Something went wrong."
}

export function Upload() {
  const session = useOutletContext<Session>()
  const inputRef = useRef<HTMLInputElement>(null)
  const abortRef = useRef<AbortController | null>(null)
  const tailRef = useRef<Promise<void>>(Promise.resolve())
  const [nameFormat, setNameFormat] = useState("")
  const [convert, setConvert] = useState("")
  const [keepName, setKeepName] = useState("")
  const [domain, setDomain] = useState(session.domain)
  const [expires, setExpires] = useState("")
  const [maxViews, setMaxViews] = useState("")
  const [password, setPassword] = useState("")
  const [optionsReady, setOptionsReady] = useState(false)
  const [formError, setFormError] = useState("")
  const [copyError, setCopyError] = useState("")
  const [over, setOver] = useState(false)
  const [rows, setRows] = useState<Row[]>([])

  useEffect(() => {
    const controller = new AbortController()
    abortRef.current = controller
    return () => controller.abort()
  }, [])

  useEffect(() => {
    let gone = false
    api<{ manual?: DefaultsWire }>("GET", "/api/me/upload-defaults")
      .then((prefs) => {
        if (gone) return
        const manual = prefs.manual
        setNameFormat(manual?.nameFormat ?? "")
        setConvert(manual?.convert ?? "")
        setKeepName(manual?.keepName === true ? "on" : manual?.keepName === false ? "off" : "")
      })
      .catch((err: unknown) => {
        if (!gone) setFormError(settingsError(err))
      })
      .finally(() => {
        if (!gone) setOptionsReady(true)
      })
    return () => {
      gone = true
    }
  }, [])

  function patch(key: string, next: Partial<Row>) {
    setRows((current) => current.map((row) => (row.key === key ? { ...row, ...next } : row)))
  }

  function enqueue(list: File[]) {
    if (!optionsReady || list.length === 0) return
    const views = maxViews.trim()
    let parsedViews: number | undefined
    if (views !== "") {
      if (!/^[1-9]\d*$/.test(views)) {
        setFormError("View limit must be a whole number of at least 1.")
        return
      }
      parsedViews = Number(views)
    }
    setFormError("")
    const opts: UploadOptions = {
      nameFormat: nameFormat || undefined,
      convert: convert || undefined,
      keepName: keepName === "" ? undefined : keepName === "on",
      domain: domain || undefined,
    }
    if (expires.trim() !== "") opts.expires = expires.trim()
    if (parsedViews !== undefined) opts.maxViews = parsedViews
    if (password !== "") opts.password = password
    configureUpload({ chunkBytes: session.chunkBytes })

    const signal = abortRef.current?.signal
    const added: Row[] = list.map((file) => ({
      key: `${file.name}:${file.size}:${file.lastModified}:${crypto.randomUUID()}`,
      name: file.name,
      sent: 0,
      total: file.size,
      url: "",
      error: "",
      state: "queued",
    }))
    setRows((current) => [...added, ...current])

    for (let i = 0; i < list.length; i++) {
      const file = list[i]
      const row = added[i]
      tailRef.current = tailRef.current
        .then(async () => {
          if (signal?.aborted) return
          patch(row.key, { state: "uploading" })
          try {
            const result = await uploadFile(
              file,
              opts,
              (sent, total) => patch(row.key, { sent, total }),
              signal,
            )
            patch(row.key, { state: "done", url: result.url, sent: file.size, total: file.size })
          } catch (err) {
            if (signal?.aborted || (err instanceof Error && err.name === "AbortError")) return
            patch(row.key, { state: "error", error: errorText(err) })
          }
        })
        .catch(() => {})
    }
  }

  function onPick(event: ChangeEvent<HTMLInputElement>) {
    const files = event.target.files ? [...event.target.files] : []
    event.target.value = ""
    enqueue(files)
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault()
    setOver(false)
    enqueue([...event.dataTransfer.files])
  }

  async function copy(url: string) {
    try {
      await navigator.clipboard.writeText(url)
    } catch {
      setCopyError("Could not copy the link.")
    }
  }

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>Upload</CardTitle>
          <CardDescription>
            Drop files or choose them. Options apply to the files you add next. Default uses your Manual uploads settings.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="batch-name-format">Name format</FieldLabel>
              <select
                id="batch-name-format"
                className={selectClass}
                value={nameFormat}
                onChange={(event) => setNameFormat(event.target.value)}
              >
                <option value="">Default</option>
                <option value="random">Random</option>
                <option value="date">Date</option>
                <option value="filename">Use file name</option>
                <option value="gfycat">Gfycat</option>
              </select>
            </Field>
            <Field>
              <FieldLabel htmlFor="batch-convert">Convert</FieldLabel>
              <select
                id="batch-convert"
                className={selectClass}
                value={convert}
                onChange={(event) => setConvert(event.target.value)}
              >
                <option value="">Default</option>
                <option value="off">Off</option>
                <option value="png">PNG</option>
                <option value="jpg">JPG</option>
                <option value="webp">WebP</option>
              </select>
            </Field>
            <Field>
              <FieldLabel htmlFor="batch-keep-name">Keep original name</FieldLabel>
              <select
                id="batch-keep-name"
                className={selectClass}
                value={keepName}
                onChange={(event) => setKeepName(event.target.value)}
              >
                <option value="">Default</option>
                <option value="on">On</option>
                <option value="off">Off</option>
              </select>
            </Field>
            <Field>
              <FieldLabel htmlFor="batch-domain">Domain</FieldLabel>
              <select
                id="batch-domain"
                className={selectClass}
                value={domain}
                onChange={(event) => setDomain(event.target.value)}
              >
                <option value="">Default</option>
                {(session.domains.some((item) => item.origin === domain) || domain === ""
                  ? session.domains
                  : [{ origin: domain, isPrimary: false, createdAt: "" }, ...session.domains]
                ).map((item) => (
                  <option key={item.origin} value={item.origin}>
                    {item.origin}
                  </option>
                ))}
              </select>
              <FieldDescription>Default uses your saved domain.</FieldDescription>
            </Field>
            <Field data-invalid={formError !== "" || undefined}>
              <FieldLabel htmlFor="expires">Expiry</FieldLabel>
              <Input
                id="expires"
                value={expires}
                placeholder="24h, 7d, or never"
                onChange={(event) => setExpires(event.target.value)}
              />
            </Field>
            <Field data-invalid={formError !== "" || undefined}>
              <FieldLabel htmlFor="max-views">View limit</FieldLabel>
              <Input
                id="max-views"
                inputMode="numeric"
                value={maxViews}
                onChange={(event) => setMaxViews(event.target.value)}
              />
              <FieldError>{formError}</FieldError>
            </Field>
            <Field>
              <FieldLabel htmlFor="upload-password">Password</FieldLabel>
              <Input
                id="upload-password"
                type="password"
                autoComplete="new-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
              />
            </Field>
          </FieldGroup>
          {copyError !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{copyError}</AlertDescription>
            </Alert>
          ) : null}
          <div
            className={`flex flex-col items-center gap-3 rounded-xl border border-dashed p-8 text-center ${over ? "bg-muted" : ""}`}
            onDragOver={(event) => {
              event.preventDefault()
              if (optionsReady) setOver(true)
            }}
            onDragLeave={() => setOver(false)}
            onDrop={onDrop}
          >
            <p>{optionsReady ? "Drop files here" : "Loading your upload defaults…"}</p>
            <Button type="button" variant="outline" disabled={!optionsReady} onClick={() => inputRef.current?.click()}>
              Choose files
            </Button>
            <input ref={inputRef} className="hidden" type="file" multiple onChange={onPick} />
          </div>
        </CardContent>
      </Card>
      {rows.map((row) => {
        const width = row.total === 0 ? 0 : Math.min(100, (row.sent / row.total) * 100)
        return (
          <Card key={row.key}>
            <CardHeader>
              <CardTitle className="truncate">{row.name}</CardTitle>
              <CardDescription>
                {formatBytes(row.sent)} / {formatBytes(row.total)}
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              <div
                className="h-2 overflow-hidden rounded-full bg-muted"
                role="progressbar"
                aria-valuemin={0}
                aria-valuemax={row.total}
                aria-valuenow={row.sent}
                aria-label={row.name}
              >
                <div className="h-full bg-primary" style={{ width: `${width}%` }} />
              </div>
              {row.state === "done" ? (
                <div className="flex flex-wrap items-center gap-2">
                  <a className="min-w-0 break-all underline" href={row.url}>
                    {row.url}
                  </a>
                  <Button type="button" variant="outline" onClick={() => copy(row.url)}>
                    Copy
                  </Button>
                </div>
              ) : null}
              {row.state === "error" ? (
                <Alert variant="destructive">
                  <AlertDescription>{row.error}</AlertDescription>
                </Alert>
              ) : null}
            </CardContent>
          </Card>
        )
      })}
    </div>
  )
}

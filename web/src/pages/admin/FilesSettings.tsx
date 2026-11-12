import { useEffect, useState, type FormEvent } from "react"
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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { errorText, formatExtList, parseExtList, type ServerSettings } from "@/lib/settings"

const selectClass =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"

type FieldKey =
  | "route"
  | "randomLength"
  | "disabledExt"
  | "maxUpload"
  | "defaultExpiration"
  | "nameFormat"
  | "datePattern"
  | "wordCount"
  | "wordSeparator"
  | "convert"
  | "form"

type FieldErrors = Record<FieldKey, string>

type SettingsBody = {
  route: string
  randomLength: number
  assumeMime: boolean
  stripGps: boolean
  disabledExt: string[]
  maxUploadBytes: number
  defaultExpiration: string
  nameFormat: string
  datePattern: string
  wordCount: number
  wordSeparator: string
  convert: string
}

const emptyErrors = (): FieldErrors => ({
  route: "",
  randomLength: "",
  disabledExt: "",
  maxUpload: "",
  defaultExpiration: "",
  nameFormat: "",
  datePattern: "",
  wordCount: "",
  wordSeparator: "",
  convert: "",
  form: "",
})

function bytesToGb(bytes: number): string {
  const rounded = Math.round((bytes / 1024 ** 3) * 1e6) / 1e6
  return String(rounded)
}

function gbToBytes(text: string): number | null {
  const raw = text.trim()
  if (!/^\d+(\.\d+)?$/.test(raw)) return null
  const gb = Number(raw)
  if (!Number.isFinite(gb) || gb <= 0) return null
  const bytes = Math.round(gb * 1024 ** 3)
  if (!Number.isSafeInteger(bytes) || bytes < 1) return null
  return bytes
}

function wholeNumber(text: string): number | null {
  const raw = text.trim()
  if (!/^\d+$/.test(raw)) return null
  const value = Number(raw)
  if (!Number.isSafeInteger(value)) return null
  return value
}

function fieldFor(message: string): FieldKey {
  const text = message.toLowerCase()
  if (text.startsWith("route ") || text.includes("route must")) return "route"
  if (text.includes("random name")) return "randomLength"
  if (text.includes("extension")) return "disabledExt"
  if (text.includes("byte") || text.includes("upload")) return "maxUpload"
  if (text.includes("expiration") || text.includes("duration")) return "defaultExpiration"
  if (text.includes("name format")) return "nameFormat"
  if (text.includes("date pattern")) return "datePattern"
  if (text.includes("word count")) return "wordCount"
  if (text.includes("separator")) return "wordSeparator"
  if (text.includes("conversion")) return "convert"
  return "form"
}

export function FilesSettings() {
  const [route, setRoute] = useState("")
  const [savedRoute, setSavedRoute] = useState("")
  const [randomLength, setRandomLength] = useState("")
  const [assumeMime, setAssumeMime] = useState(true)
  const [stripGps, setStripGps] = useState(false)
  const [extensions, setExtensions] = useState("")
  const [maxGb, setMaxGb] = useState("")
  const [loadedGb, setLoadedGb] = useState("")
  const [loadedBytes, setLoadedBytes] = useState(0)
  const [defaultExpiration, setDefaultExpiration] = useState("")
  const [nameFormat, setNameFormat] = useState("random")
  const [datePattern, setDatePattern] = useState("")
  const [wordCount, setWordCount] = useState("")
  const [wordSeparator, setWordSeparator] = useState("-")
  const [convert, setConvert] = useState("png")
  const [errors, setErrors] = useState<FieldErrors>(emptyErrors)
  const [note, setNote] = useState("")
  const [ready, setReady] = useState(false)
  const [loadError, setLoadError] = useState("")
  const [pending, setPending] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingBody, setPendingBody] = useState<SettingsBody | null>(null)

  useEffect(() => {
    let gone = false
    api<ServerSettings>("GET", "/api/admin/settings")
      .then((settings) => {
        if (gone) return
        const gb = bytesToGb(settings.maxUploadBytes)
        setRoute(settings.route)
        setSavedRoute(settings.route)
        setRandomLength(String(settings.randomLength))
        setAssumeMime(settings.assumeMime)
        setStripGps(settings.stripGps)
        setExtensions(formatExtList(settings.disabledExt ?? []))
        setMaxGb(gb)
        setLoadedGb(gb)
        setLoadedBytes(settings.maxUploadBytes)
        setDefaultExpiration(settings.defaultExpiration)
        setNameFormat(settings.nameFormat)
        setDatePattern(settings.datePattern)
        setWordCount(String(settings.wordCount))
        setWordSeparator(settings.wordSeparator)
        setConvert(settings.convert)
      })
      .catch((err) => {
        if (!gone) setLoadError(errorText(err))
      })
      .finally(() => {
        if (!gone) setReady(true)
      })
    return () => {
      gone = true
    }
  }, [])

  function build(): SettingsBody | null {
    const next = emptyErrors()
    const length = wholeNumber(randomLength)
    if (length === null || length < 4 || length > 32) {
      next.randomLength = "Random name length must be between 4 and 32."
    }
    const words = wholeNumber(wordCount)
    if (words === null || words < 1 || words > 5) {
      next.wordCount = "Word count must be between 1 and 5."
    }
    const bytes = maxGb === loadedGb ? loadedBytes : gbToBytes(maxGb)
    if (bytes === null) next.maxUpload = "Enter a size in GB, such as 1 or 1.5."
    setErrors(next)
    if (length === null || words === null || bytes === null || next.randomLength !== "" || next.wordCount !== "") {
      return null
    }
    return {
      route: route.trim(),
      randomLength: length,
      assumeMime,
      stripGps,
      disabledExt: parseExtList(extensions),
      maxUploadBytes: bytes,
      defaultExpiration: defaultExpiration.trim(),
      nameFormat,
      datePattern: datePattern.trim(),
      wordCount: words,
      wordSeparator,
      convert,
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setNote("")
    const body = build()
    if (body === null) return
    if (body.route !== savedRoute) {
      setPendingBody(body)
      setConfirmOpen(true)
      return
    }
    void save(body)
  }

  async function save(body: SettingsBody) {
    setConfirmOpen(false)
    setPending(true)
    setErrors(emptyErrors())
    try {
      await api("PUT", "/api/admin/settings", body)
      setSavedRoute(body.route)
      setRoute(body.route)
      setExtensions(formatExtList(body.disabledExt))
      setLoadedBytes(body.maxUploadBytes)
      const gb = bytesToGb(body.maxUploadBytes)
      setLoadedGb(gb)
      setMaxGb(gb)
      setNote("Saved.")
    } catch (err) {
      const message = errorText(err)
      setErrors({ ...emptyErrors(), [fieldFor(message)]: message })
    } finally {
      setPending(false)
    }
  }

  if (!ready) return <Skeleton className="h-80 w-full" />
  if (loadError !== "") {
    return (
      <Alert variant="destructive">
        <AlertDescription>{loadError}</AlertDescription>
      </Alert>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Files</CardTitle>
        <CardDescription>These apply to the next upload. A failed conversion or GPS removal still stores the file.</CardDescription>
      </CardHeader>
      <form onSubmit={onSubmit} className="contents" autoComplete="off">
        <CardContent>
          <FieldGroup>
            <Field data-invalid={errors.route !== "" || undefined}>
              <FieldLabel htmlFor="file-route">File route</FieldLabel>
              <Input
                id="file-route"
                value={route}
                spellCheck={false}
                aria-invalid={errors.route !== "" || undefined}
                onChange={(event) => setRoute(event.target.value)}
                required
              />
              <FieldDescription>Changing this breaks every existing link.</FieldDescription>
              <FieldError>{errors.route}</FieldError>
            </Field>
            <Field data-invalid={errors.randomLength !== "" || undefined}>
              <FieldLabel htmlFor="random-length">Random name length</FieldLabel>
              <Input
                id="random-length"
                inputMode="numeric"
                value={randomLength}
                aria-invalid={errors.randomLength !== "" || undefined}
                onChange={(event) => setRandomLength(event.target.value)}
                required
              />
              <FieldDescription>From 4 to 32. The default is 8.</FieldDescription>
              <FieldError>{errors.randomLength}</FieldError>
            </Field>
            <Field>
              <FieldLabel htmlFor="assume-mime">
                <input
                  id="assume-mime"
                  type="checkbox"
                  className="size-4 accent-foreground"
                  checked={assumeMime}
                  onChange={(event) => setAssumeMime(event.target.checked)}
                />
                Assume MIME types
              </FieldLabel>
              <FieldDescription>On, the extension's type wins. Off, the file's content is checked first.</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="strip-gps">
                <input
                  id="strip-gps"
                  type="checkbox"
                  className="size-4 accent-foreground"
                  checked={stripGps}
                  onChange={(event) => setStripGps(event.target.checked)}
                />
                Remove GPS metadata
              </FieldLabel>
              <FieldDescription>On, location data is removed from JPEG, PNG and WebP before they are stored.</FieldDescription>
            </Field>
            <Field data-invalid={errors.disabledExt !== "" || undefined}>
              <FieldLabel htmlFor="disabled-ext">Disabled extensions</FieldLabel>
              <Input
                id="disabled-ext"
                value={extensions}
                spellCheck={false}
                placeholder="exe, bat, sh"
                aria-invalid={errors.disabledExt !== "" || undefined}
                onChange={(event) => setExtensions(event.target.value)}
              />
              <FieldDescription>Comma-separated. Case and a leading dot are ignored.</FieldDescription>
              <FieldError>{errors.disabledExt}</FieldError>
            </Field>
            <Field data-invalid={errors.maxUpload !== "" || undefined}>
              <FieldLabel htmlFor="max-upload">Maximum upload size (GB)</FieldLabel>
              <Input
                id="max-upload"
                inputMode="decimal"
                value={maxGb}
                aria-invalid={errors.maxUpload !== "" || undefined}
                onChange={(event) => setMaxGb(event.target.value)}
                required
              />
              <FieldError>{errors.maxUpload}</FieldError>
            </Field>
            <Field data-invalid={errors.defaultExpiration !== "" || undefined}>
              <FieldLabel htmlFor="default-expiration">Default expiration</FieldLabel>
              <Input
                id="default-expiration"
                value={defaultExpiration}
                placeholder="30d"
                aria-invalid={errors.defaultExpiration !== "" || undefined}
                onChange={(event) => setDefaultExpiration(event.target.value)}
              />
              <FieldDescription>For example 30d or 12h. Leave empty for no default. An upload can send never.</FieldDescription>
              <FieldError>{errors.defaultExpiration}</FieldError>
            </Field>
            <Field data-invalid={errors.nameFormat !== "" || undefined}>
              <FieldLabel htmlFor="name-format">Default name format</FieldLabel>
              <select
                id="name-format"
                className={selectClass}
                value={nameFormat}
                aria-invalid={errors.nameFormat !== "" || undefined}
                onChange={(event) => setNameFormat(event.target.value)}
              >
                <option value="random">Random</option>
                <option value="date">Date</option>
                <option value="filename">File name</option>
                <option value="gfycat">Gfycat</option>
              </select>
              <FieldError>{errors.nameFormat}</FieldError>
            </Field>
            <Field data-invalid={errors.datePattern !== "" || undefined}>
              <FieldLabel htmlFor="date-pattern">Date pattern</FieldLabel>
              <Input
                id="date-pattern"
                value={datePattern}
                spellCheck={false}
                aria-invalid={errors.datePattern !== "" || undefined}
                onChange={(event) => setDatePattern(event.target.value)}
                required
              />
              <FieldDescription>Use YYYY, MM, DD, HH, mm and ss.</FieldDescription>
              <FieldError>{errors.datePattern}</FieldError>
            </Field>
            <Field data-invalid={errors.wordCount !== "" || undefined}>
              <FieldLabel htmlFor="word-count">Gfycat word count</FieldLabel>
              <Input
                id="word-count"
                inputMode="numeric"
                value={wordCount}
                aria-invalid={errors.wordCount !== "" || undefined}
                onChange={(event) => setWordCount(event.target.value)}
                required
              />
              <FieldDescription>From 1 to 5.</FieldDescription>
              <FieldError>{errors.wordCount}</FieldError>
            </Field>
            <Field data-invalid={errors.wordSeparator !== "" || undefined}>
              <FieldLabel htmlFor="word-separator">Gfycat separator</FieldLabel>
              <select
                id="word-separator"
                className={selectClass}
                value={wordSeparator}
                aria-invalid={errors.wordSeparator !== "" || undefined}
                onChange={(event) => setWordSeparator(event.target.value)}
              >
                <option value="-">Hyphen (-)</option>
                <option value="_">Underscore (_)</option>
                <option value=".">Dot (.)</option>
                <option value="">None</option>
              </select>
              <FieldError>{errors.wordSeparator}</FieldError>
            </Field>
            <Field data-invalid={errors.convert !== "" || undefined}>
              <FieldLabel htmlFor="convert-target">Default conversion</FieldLabel>
              <select
                id="convert-target"
                className={selectClass}
                value={convert}
                aria-invalid={errors.convert !== "" || undefined}
                onChange={(event) => setConvert(event.target.value)}
              >
                <option value="png">PNG</option>
                <option value="jpg">JPEG</option>
                <option value="webp">WebP</option>
                <option value="off">Off</option>
              </select>
              <FieldError>{errors.convert}</FieldError>
            </Field>
          </FieldGroup>
        </CardContent>
        <CardFooter className="flex flex-col items-start gap-3">
          {errors.form !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{errors.form}</AlertDescription>
            </Alert>
          ) : null}
          <Button type="submit" disabled={pending}>
            Save settings
          </Button>
          {note !== "" ? <p role="status">{note}</p> : null}
        </CardFooter>
      </form>
      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Change the file route?</AlertDialogTitle>
            <AlertDialogDescription>
              Changing this breaks every existing link. The route will change from {savedRoute} to {pendingBody?.route}.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              type="button"
              disabled={pending || pendingBody === null}
              onClick={() => {
                if (pendingBody !== null) void save(pendingBody)
              }}
            >
              Change route
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  )
}

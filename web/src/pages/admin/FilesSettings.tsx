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
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { ChoiceSelect } from "@/components/ChoiceSelect"
import { SaveBar, useLeaveGuard } from "@/components/SaveBar"
import { SettingGroup, SettingRow } from "@/components/SettingRows"
import { sameValues } from "@/lib/dirty"
import { api } from "@/lib/api"
import { errorText, formatExtList, parseExtList, type ServerSettings } from "@/lib/settings"

// Labels here differ from the shared per-upload lists in lib/choices.ts, so they stay local.
const NAME_FORMAT_CHOICES = [
  { value: "random", label: "Random" },
  { value: "date", label: "Date" },
  { value: "filename", label: "File name" },
  { value: "gfycat", label: "Gfycat" },
]

const SEPARATOR_CHOICES = [
  { value: "-", label: "Hyphen (-)" },
  { value: "_", label: "Underscore (_)" },
  { value: ".", label: "Dot (.)" },
  { value: "", label: "None" },
]

const CONVERT_CHOICES = [
  { value: "png", label: "PNG" },
  { value: "jpg", label: "JPEG" },
  { value: "webp", label: "WebP" },
  { value: "off", label: "Off" },
]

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

type Snapshot = {
  route: string
  randomLength: string
  assumeMime: boolean
  stripGps: boolean
  extensions: string
  maxGb: string
  defaultExpiration: string
  nameFormat: string
  datePattern: string
  wordCount: string
  wordSeparator: string
  convert: string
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
  const [loaded, setLoaded] = useState<Snapshot | null>(null)

  const current: Snapshot = {
    route,
    randomLength,
    assumeMime,
    stripGps,
    extensions,
    maxGb,
    defaultExpiration,
    nameFormat,
    datePattern,
    wordCount,
    wordSeparator,
    convert,
  }
  const dirty = !sameValues(loaded, current)
  const leaveGuard = useLeaveGuard(dirty)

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
        setLoaded({
          route: settings.route,
          randomLength: String(settings.randomLength),
          assumeMime: settings.assumeMime,
          stripGps: settings.stripGps,
          extensions: formatExtList(settings.disabledExt ?? []),
          maxGb: gb,
          defaultExpiration: settings.defaultExpiration,
          nameFormat: settings.nameFormat,
          datePattern: settings.datePattern,
          wordCount: String(settings.wordCount),
          wordSeparator: settings.wordSeparator,
          convert: settings.convert,
        })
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
      setLoaded({ ...current, route: body.route, extensions: formatExtList(body.disabledExt), maxGb: gb })
      setNote("Saved.")
    } catch (err) {
      const message = errorText(err)
      setErrors({ ...emptyErrors(), [fieldFor(message)]: message })
    } finally {
      setPending(false)
    }
  }

  function reset() {
    if (loaded === null) return
    setRoute(loaded.route)
    setRandomLength(loaded.randomLength)
    setAssumeMime(loaded.assumeMime)
    setStripGps(loaded.stripGps)
    setExtensions(loaded.extensions)
    setMaxGb(loaded.maxGb)
    setDefaultExpiration(loaded.defaultExpiration)
    setNameFormat(loaded.nameFormat)
    setDatePattern(loaded.datePattern)
    setWordCount(loaded.wordCount)
    setWordSeparator(loaded.wordSeparator)
    setConvert(loaded.convert)
    setErrors(emptyErrors())
    setNote("")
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
    <div className="flex flex-col gap-6">
      <form id="admin-files" onSubmit={onSubmit} autoComplete="off" className="flex flex-col gap-6">
        <SettingGroup title="Naming" description="How new files are named.">
          <SettingRow label="Default name format" htmlFor="name-format" error={errors.nameFormat}>
            <ChoiceSelect
              id="name-format"
              value={nameFormat}
              onValueChange={setNameFormat}
              choices={NAME_FORMAT_CHOICES}
              aria-invalid={errors.nameFormat !== "" || undefined}
            />
          </SettingRow>
          <SettingRow
            label="Random name length"
            description="From 4 to 32. The default is 8."
            htmlFor="random-length"
            error={errors.randomLength}
          >
            <Input
              id="random-length"
              value={randomLength}
              aria-invalid={errors.randomLength !== "" || undefined}
              onChange={(event) => setRandomLength(event.target.value)}
              inputMode="numeric"
              required
            />
          </SettingRow>
          <SettingRow
            label="Gfycat word count"
            description="From 1 to 5."
            htmlFor="word-count"
            error={errors.wordCount}
          >
            <Input
              id="word-count"
              value={wordCount}
              aria-invalid={errors.wordCount !== "" || undefined}
              onChange={(event) => setWordCount(event.target.value)}
              inputMode="numeric"
              required
            />
          </SettingRow>
          <SettingRow label="Gfycat separator" htmlFor="word-separator" error={errors.wordSeparator}>
            <ChoiceSelect
              id="word-separator"
              value={wordSeparator}
              onValueChange={setWordSeparator}
              aria-invalid={errors.wordSeparator !== "" || undefined}
              choices={SEPARATOR_CHOICES}
            />
          </SettingRow>
          <SettingRow
            label="Date pattern"
            description="Use YYYY, MM, DD, HH, mm and ss."
            htmlFor="date-pattern"
            error={errors.datePattern}
          >
            <Input
              id="date-pattern"
              value={datePattern}
              aria-invalid={errors.datePattern !== "" || undefined}
              onChange={(event) => setDatePattern(event.target.value)}
              spellCheck={false}
              required
            />
          </SettingRow>
        </SettingGroup>
        <SettingGroup title="Limits" description="What the server accepts.">
          <SettingRow label="Maximum upload size (GB)" htmlFor="max-upload" error={errors.maxUpload}>
            <Input
              id="max-upload"
              value={maxGb}
              aria-invalid={errors.maxUpload !== "" || undefined}
              onChange={(event) => setMaxGb(event.target.value)}
              inputMode="decimal"
              required
            />
          </SettingRow>
          <SettingRow
            label="Disabled extensions"
            description="Comma-separated. Case and a leading dot are ignored."
            htmlFor="disabled-ext"
            error={errors.disabledExt}
          >
            <Input
              id="disabled-ext"
              value={extensions}
              aria-invalid={errors.disabledExt !== "" || undefined}
              onChange={(event) => setExtensions(event.target.value)}
              spellCheck={false}
              placeholder="exe, bat, sh"
            />
          </SettingRow>
          <SettingRow
            label="Assume MIME types"
            description="On, the extension's type wins. Off, the file's content is checked first."
            htmlFor="assume-mime"
          >
            <Switch id="assume-mime" checked={assumeMime} onCheckedChange={setAssumeMime} />
          </SettingRow>
        </SettingGroup>
        <SettingGroup
          title="Images"
          description="These apply to the next upload. A failed conversion or GPS removal still stores the file."
        >
          <SettingRow
            label="Remove GPS metadata"
            description="On, location data is removed from JPEG, PNG and WebP before they are stored."
            htmlFor="strip-gps"
          >
            <Switch id="strip-gps" checked={stripGps} onCheckedChange={setStripGps} />
          </SettingRow>
          <SettingRow label="Default conversion" htmlFor="convert-target" error={errors.convert}>
            <ChoiceSelect
              id="convert-target"
              value={convert}
              onValueChange={setConvert}
              choices={CONVERT_CHOICES}
              aria-invalid={errors.convert !== "" || undefined}
            />
          </SettingRow>
        </SettingGroup>
        <SettingGroup title="Links" description="How file links work.">
          <SettingRow
            label="File route"
            description="Changing this breaks every existing link."
            htmlFor="file-route"
            error={errors.route}
          >
            <Input
              id="file-route"
              value={route}
              aria-invalid={errors.route !== "" || undefined}
              onChange={(event) => setRoute(event.target.value)}
              spellCheck={false}
              required
            />
          </SettingRow>
          <SettingRow
            label="Default expiration"
            description="For example 30d or 12h. Leave empty for no default. An upload can send never."
            htmlFor="default-expiration"
            error={errors.defaultExpiration}
          >
            <Input
              id="default-expiration"
              value={defaultExpiration}
              aria-invalid={errors.defaultExpiration !== "" || undefined}
              onChange={(event) => setDefaultExpiration(event.target.value)}
              placeholder="30d"
            />
          </SettingRow>
        </SettingGroup>
      </form>
      <SaveBar dirty={dirty} pending={pending} error={errors.form} note={note} form="admin-files" onReset={reset} />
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
      {leaveGuard}
    </div>
  )
}

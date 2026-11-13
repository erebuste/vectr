import { useEffect, useState, type FormEvent } from "react"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { SaveBar, useLeaveGuard } from "@/components/SaveBar"
import { SettingGroup, SettingRow } from "@/components/SettingRows"
import { sameValues } from "@/lib/dirty"
import { api } from "@/lib/api"
import { errorText, type RateLimitSettings, type ServerSettings } from "@/lib/settings"

type LimitErrors = {
  max: string
  window: string
  guess: string
  allowList: string
  form: string
}

const emptyErrors = (): LimitErrors => ({ max: "", window: "", guess: "", allowList: "", form: "" })

const limitMessage = "Rate limits and window seconds must be at least 1."

function wholeNumber(text: string): number | null {
  const raw = text.trim()
  if (!/^\d+$/.test(raw)) return null
  const value = Number(raw)
  if (!Number.isSafeInteger(value)) return null
  return value
}

function parseAllowList(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((part) => part.trim())
    .filter((part) => part !== "")
}

function place(message: string): LimitErrors {
  const next = emptyErrors()
  const text = message.toLowerCase()
  if (text.includes("allow-list") || text.includes("cidr") || text.includes("ip address")) {
    next.allowList = message
    return next
  }
  if (text.includes("rate limit") || text.includes("window")) {
    next.max = message
    next.window = message
    next.guess = message
    return next
  }
  next.form = message
  return next
}

type Snapshot = {
  enabled: boolean
  adminBypass: boolean
  max: string
  windowSeconds: string
  guessMax: string
  allowList: string
}

export function RateLimit() {
  const [enabled, setEnabled] = useState(true)
  const [adminBypass, setAdminBypass] = useState(true)
  const [max, setMax] = useState("")
  const [windowSeconds, setWindowSeconds] = useState("")
  const [guessMax, setGuessMax] = useState("")
  const [allowList, setAllowList] = useState("")
  const [errors, setErrors] = useState<LimitErrors>(emptyErrors)
  const [note, setNote] = useState("")
  const [ready, setReady] = useState(false)
  const [loadError, setLoadError] = useState("")
  const [pending, setPending] = useState(false)
  const [loaded, setLoaded] = useState<Snapshot | null>(null)

  const current: Snapshot = { enabled, adminBypass, max, windowSeconds, guessMax, allowList }
  const dirty = !sameValues(loaded, current)
  const leaveGuard = useLeaveGuard(dirty)

  useEffect(() => {
    let gone = false
    api<ServerSettings>("GET", "/api/admin/settings")
      .then((settings) => {
        if (gone) return
        const rate = settings.rateLimit
        setEnabled(rate.enabled)
        setAdminBypass(rate.adminBypass)
        setMax(String(rate.max))
        setWindowSeconds(String(rate.windowSeconds))
        setGuessMax(String(rate.guessMax))
        setAllowList((rate.allowList ?? []).join("\n"))
        setLoaded({
          enabled: rate.enabled,
          adminBypass: rate.adminBypass,
          max: String(rate.max),
          windowSeconds: String(rate.windowSeconds),
          guessMax: String(rate.guessMax),
          allowList: (rate.allowList ?? []).join("\n"),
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

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setNote("")
    const next = emptyErrors()
    const maxValue = wholeNumber(max)
    const windowValue = wholeNumber(windowSeconds)
    const guessValue = wholeNumber(guessMax)
    if (maxValue === null || maxValue < 1) next.max = limitMessage
    if (windowValue === null || windowValue < 1) next.window = limitMessage
    if (guessValue === null || guessValue < 1) next.guess = limitMessage
    setErrors(next)
    if (maxValue === null || windowValue === null || guessValue === null || maxValue < 1 || windowValue < 1 || guessValue < 1) {
      return
    }
    const body: RateLimitSettings = {
      enabled,
      adminBypass,
      max: maxValue,
      windowSeconds: windowValue,
      guessMax: guessValue,
      allowList: parseAllowList(allowList),
    }
    setPending(true)
    try {
      await api("PUT", "/api/admin/settings", { rateLimit: body })
      setAllowList(body.allowList.join("\n"))
      setLoaded({ ...current, allowList: body.allowList.join("\n") })
      setNote("Saved.")
    } catch (err) {
      setErrors(place(errorText(err)))
    } finally {
      setPending(false)
    }
  }

  function reset() {
    if (loaded === null) return
    setEnabled(loaded.enabled)
    setAdminBypass(loaded.adminBypass)
    setMax(loaded.max)
    setWindowSeconds(loaded.windowSeconds)
    setGuessMax(loaded.guessMax)
    setAllowList(loaded.allowList)
    setErrors(emptyErrors())
    setNote("")
  }

  if (!ready) return <Skeleton className="h-64 w-full" />
  if (loadError !== "") {
    return (
      <Alert variant="destructive">
        <AlertDescription>{loadError}</AlertDescription>
      </Alert>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <form id="admin-rate-limit" onSubmit={onSubmit} autoComplete="off" className="flex flex-col gap-6">
        <SettingGroup title="Uploads" description="Upload bursts are counted per user.">
          <SettingRow label="Limit uploads" description="A split upload counts once, when it is created." htmlFor="rate-enabled">
            <Switch id="rate-enabled" checked={enabled} onCheckedChange={setEnabled} />
          </SettingRow>
          <SettingRow label="Admins bypass the upload limit" htmlFor="admin-bypass">
            <Switch id="admin-bypass" checked={adminBypass} onCheckedChange={setAdminBypass} />
          </SettingRow>
          <SettingRow label="Maximum uploads" htmlFor="rate-max" error={errors.max}>
            <Input
              id="rate-max"
              inputMode="numeric"
              value={max}
              aria-invalid={errors.max !== "" || undefined}
              onChange={(event) => setMax(event.target.value)}
              required
            />
          </SettingRow>
          <SettingRow label="Window in seconds" htmlFor="rate-window" error={errors.window}>
            <Input
              id="rate-window"
              inputMode="numeric"
              value={windowSeconds}
              aria-invalid={errors.window !== "" || undefined}
              onChange={(event) => setWindowSeconds(event.target.value)}
              required
            />
          </SettingRow>
        </SettingGroup>
        <SettingGroup title="Link guessing" description="A separate limit that stays on.">
          <SettingRow
            label="Link-guess misses per minute"
            description="After this many missing file links in a minute, that address is refused for the rest of the minute."
            htmlFor="guess-max"
            error={errors.guess}
          >
            <Input
              id="guess-max"
              inputMode="numeric"
              value={guessMax}
              aria-invalid={errors.guess !== "" || undefined}
              onChange={(event) => setGuessMax(event.target.value)}
              required
            />
          </SettingRow>
        </SettingGroup>
        <SettingGroup title="Allowed addresses">
          <SettingRow
            label="Upload allow list"
            description="IP addresses or CIDR ranges that skip the upload limit. Separate them with commas or new lines."
            htmlFor="allow-list"
            error={errors.allowList}
          >
            <textarea
              id="allow-list"
              className="min-h-20 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 aria-invalid:border-destructive dark:bg-input/30"
              value={allowList}
              spellCheck={false}
              aria-invalid={errors.allowList !== "" || undefined}
              onChange={(event) => setAllowList(event.target.value)}
            />
          </SettingRow>
        </SettingGroup>
      </form>
      <SaveBar dirty={dirty} pending={pending} error={errors.form} note={note} form="admin-rate-limit" onReset={reset} />
      {leaveGuard}
    </div>
  )
}

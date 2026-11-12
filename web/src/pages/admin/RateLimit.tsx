import { useEffect, useState, type FormEvent } from "react"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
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
      setNote("Saved.")
    } catch (err) {
      setErrors(place(errorText(err)))
    } finally {
      setPending(false)
    }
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
    <Card>
      <CardHeader>
        <CardTitle>Rate limit</CardTitle>
        <CardDescription>Upload bursts are counted per user. Link guessing is a separate limit and stays on.</CardDescription>
      </CardHeader>
      <form onSubmit={onSubmit} className="contents" autoComplete="off">
        <CardContent>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="rate-enabled">
                <input
                  id="rate-enabled"
                  type="checkbox"
                  className="size-4 accent-foreground"
                  checked={enabled}
                  onChange={(event) => setEnabled(event.target.checked)}
                />
                Limit uploads
              </FieldLabel>
              <FieldDescription>A split upload counts once, when it is created.</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="admin-bypass">
                <input
                  id="admin-bypass"
                  type="checkbox"
                  className="size-4 accent-foreground"
                  checked={adminBypass}
                  onChange={(event) => setAdminBypass(event.target.checked)}
                />
                Admins bypass the upload limit
              </FieldLabel>
            </Field>
            <Field data-invalid={errors.max !== "" || undefined}>
              <FieldLabel htmlFor="rate-max">Maximum uploads</FieldLabel>
              <Input
                id="rate-max"
                inputMode="numeric"
                value={max}
                aria-invalid={errors.max !== "" || undefined}
                onChange={(event) => setMax(event.target.value)}
                required
              />
              <FieldError>{errors.max}</FieldError>
            </Field>
            <Field data-invalid={errors.window !== "" || undefined}>
              <FieldLabel htmlFor="rate-window">Window in seconds</FieldLabel>
              <Input
                id="rate-window"
                inputMode="numeric"
                value={windowSeconds}
                aria-invalid={errors.window !== "" || undefined}
                onChange={(event) => setWindowSeconds(event.target.value)}
                required
              />
              <FieldError>{errors.window}</FieldError>
            </Field>
            <Field data-invalid={errors.guess !== "" || undefined}>
              <FieldLabel htmlFor="guess-max">Link-guess misses per minute</FieldLabel>
              <Input
                id="guess-max"
                inputMode="numeric"
                value={guessMax}
                aria-invalid={errors.guess !== "" || undefined}
                onChange={(event) => setGuessMax(event.target.value)}
                required
              />
              <FieldDescription>After this many missing file links in a minute, that address is refused for the rest of the minute.</FieldDescription>
              <FieldError>{errors.guess}</FieldError>
            </Field>
            <Field data-invalid={errors.allowList !== "" || undefined}>
              <FieldLabel htmlFor="allow-list">Upload allow list</FieldLabel>
              <textarea
                id="allow-list"
                className="min-h-20 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 aria-invalid:border-destructive dark:bg-input/30"
                value={allowList}
                spellCheck={false}
                aria-invalid={errors.allowList !== "" || undefined}
                onChange={(event) => setAllowList(event.target.value)}
              />
              <FieldDescription>IP addresses or CIDR ranges that skip the upload limit. Separate them with commas or new lines.</FieldDescription>
              <FieldError>{errors.allowList}</FieldError>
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
            Save rate limit
          </Button>
          {note !== "" ? <p role="status">{note}</p> : null}
        </CardFooter>
      </form>
    </Card>
  )
}

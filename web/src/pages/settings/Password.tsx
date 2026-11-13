import { useState, type FormEvent } from "react"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { SettingGroup, SettingRow } from "@/components/SettingRows"
import { api } from "@/lib/api"
import { errorText } from "@/lib/settings"

export function Password() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [passwordError, setPasswordError] = useState("")
  const [passwordNote, setPasswordNote] = useState("")
  const [passwordPending, setPasswordPending] = useState(false)

  async function onPassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setPasswordError("")
    setPasswordNote("")
    setPasswordPending(true)
    try {
      await api("POST", "/api/me/password", { current, new: next })
      setCurrent("")
      setNext("")
      setPasswordNote("Password changed.")
    } catch (err) {
      setPasswordError(errorText(err))
    } finally {
      setPasswordPending(false)
    }
  }

  return (
    <form onSubmit={onPassword} className="flex flex-col gap-4">
      <SettingGroup title="Password" description="Change the password for this account.">
        <SettingRow label="Current password" htmlFor="current-password">
          <Input
            id="current-password"
            type="password"
            autoComplete="current-password"
            value={current}
            required
            aria-invalid={passwordError !== "" || undefined}
            onChange={(event) => setCurrent(event.target.value)}
          />
        </SettingRow>
        <SettingRow label="New password" htmlFor="new-password">
          <Input
            id="new-password"
            type="password"
            autoComplete="new-password"
            value={next}
            required
            minLength={8}
            aria-invalid={passwordError !== "" || undefined}
            onChange={(event) => setNext(event.target.value)}
          />
        </SettingRow>
      </SettingGroup>
      {passwordError !== "" ? (
        <Alert variant="destructive">
          <AlertDescription>{passwordError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex items-center gap-3">
        <Button type="submit" disabled={passwordPending}>
          Change password
        </Button>
        {passwordNote !== "" ? (
          <p role="status" className="text-sm text-muted-foreground">
            {passwordNote}
          </p>
        ) : null}
      </div>
    </form>
  )
}

import { useState, type FormEvent } from "react"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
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
      <Card>
        <CardHeader>
          <CardTitle>Password</CardTitle>
          <CardDescription>Change the password for this account.</CardDescription>
        </CardHeader>
        <form onSubmit={onPassword} className="contents">
          <CardContent>
            <FieldGroup>
              <Field data-invalid={passwordError !== "" || undefined}>
                <FieldLabel htmlFor="current-password">Current password</FieldLabel>
                <Input
                  id="current-password"
                  type="password"
                  autoComplete="current-password"
                  value={current}
                  required
                  onChange={(event) => setCurrent(event.target.value)}
                />
              </Field>
              <Field data-invalid={passwordError !== "" || undefined}>
                <FieldLabel htmlFor="new-password">New password</FieldLabel>
                <Input
                  id="new-password"
                  type="password"
                  autoComplete="new-password"
                  value={next}
                  required
                  minLength={8}
                  onChange={(event) => setNext(event.target.value)}
                />
              </Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-col items-start gap-3">
            {passwordError !== "" ? (
              <Alert variant="destructive">
                <AlertDescription>{passwordError}</AlertDescription>
              </Alert>
            ) : null}
            <Button type="submit" disabled={passwordPending}>
              Change password
            </Button>
            {passwordNote !== "" ? <p>{passwordNote}</p> : null}
          </CardFooter>
        </form>
      </Card>
  )
}

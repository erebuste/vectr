import { useState, type FormEvent } from "react"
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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { ApiError, api } from "@/lib/api"
import { buildSxcu } from "@/lib/sxcu"

function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return "Something went wrong."
}

function downloadSxcu(token: string) {
  const blob = new Blob([buildSxcu(window.location.origin, token)], { type: "application/json" })
  const url = URL.createObjectURL(blob)
  const link = document.createElement("a")
  link.href = url
  link.download = "vectr.sxcu"
  link.click()
  URL.revokeObjectURL(url)
}

export function Settings() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [passwordError, setPasswordError] = useState("")
  const [passwordNote, setPasswordNote] = useState("")
  const [passwordPending, setPasswordPending] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [token, setToken] = useState("")
  const [tokenError, setTokenError] = useState("")
  const [tokenPending, setTokenPending] = useState(false)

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

  async function generateToken() {
    setConfirmOpen(false)
    setTokenError("")
    setTokenPending(true)
    try {
      const result = await api<{ token: string }>("POST", "/api/me/token")
      setToken(result.token)
    } catch (err) {
      setTokenError(errorText(err))
    } finally {
      setTokenPending(false)
    }
  }

  async function copyToken() {
    try {
      await navigator.clipboard.writeText(token)
    } catch {
      setTokenError("Could not copy the token.")
    }
  }

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6">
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
                <FieldError>{passwordError}</FieldError>
              </Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-col items-start gap-3">
            <Button type="submit" disabled={passwordPending}>
              Change password
            </Button>
            {passwordNote !== "" ? <p>{passwordNote}</p> : null}
          </CardFooter>
        </form>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Upload token</CardTitle>
          <CardDescription>ShareX uses this token. It is shown once, and it is not saved in the browser.</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Button type="button" disabled={tokenPending} onClick={() => setConfirmOpen(true)}>
            Generate new token
          </Button>
          {token !== "" ? (
            <div className="flex flex-col gap-3">
              <Field>
                <FieldLabel htmlFor="upload-token">Token</FieldLabel>
                <Input id="upload-token" readOnly value={token} />
              </Field>
              <div className="flex flex-wrap gap-2">
                <Button type="button" variant="outline" onClick={copyToken}>
                  Copy
                </Button>
                <Button type="button" variant="outline" onClick={() => downloadSxcu(token)}>
                  Download ShareX config
                </Button>
              </div>
            </div>
          ) : null}
          {tokenError !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{tokenError}</AlertDescription>
            </Alert>
          ) : null}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Export</CardTitle>
          <CardDescription>A zip of every file on this account.</CardDescription>
        </CardHeader>
        <CardFooter>
          <Button nativeButton={false} render={<a href="/api/export" />}>
            Download my files
          </Button>
        </CardFooter>
      </Card>
      <AlertDialog open={confirmOpen} onOpenChange={(open) => setConfirmOpen(open)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Generate new token?</AlertDialogTitle>
            <AlertDialogDescription>
              The current token stops working. ShareX will need the new config.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction onClick={generateToken}>Generate new token</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

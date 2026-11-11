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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { ApiError, api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"

type PanelUser = {
  id: number
  username: string
  role: string
  createdAt: string
  files: number
  bytes: number
}

type Invite = {
  code: string
  expiresAt: string | null
  usedBy: string | null
  usedAt: string | null
  createdAt: string
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return "Something went wrong."
}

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

function when(value: string | null): string {
  if (!value) return "No expiry"
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function PasswordCell({
  userId,
  username,
  onError,
}: {
  userId: number
  username: string
  onError: (message: string) => void
}) {
  const [password, setPassword] = useState("")
  const [pending, setPending] = useState(false)

  async function save() {
    setPending(true)
    try {
      await api("PATCH", `/api/admin/users/${userId}`, { password })
      setPassword("")
      onError("")
    } catch (err) {
      onError(errorText(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <div className="flex gap-2">
      <Input
        type="password"
        autoComplete="new-password"
        aria-label={`New password for ${username}`}
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      <Button type="button" variant="outline" disabled={pending || password === ""} onClick={save}>
        Set password
      </Button>
    </div>
  )
}

function DeleteUser({
  user,
  disabled,
  onDeleted,
  onError,
}: {
  user: PanelUser
  disabled: boolean
  onDeleted: (id: number) => void
  onError: (message: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [pending, setPending] = useState(false)

  async function confirm() {
    setPending(true)
    try {
      await api("DELETE", `/api/admin/users/${user.id}`)
      setOpen(false)
      onDeleted(user.id)
    } catch (err) {
      onError(errorText(err))
      setOpen(false)
    } finally {
      setPending(false)
    }
  }

  return (
    <>
      <Button type="button" variant="destructive" disabled={disabled} onClick={() => setOpen(true)}>
        Delete
      </Button>
      <AlertDialog open={open} onOpenChange={(next) => setOpen(next)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {user.username}?</AlertDialogTitle>
            <AlertDialogDescription>This deletes the account and its files.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction disabled={pending} onClick={confirm}>
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

export function Admin({ session }: { session: Session }) {
  const [users, setUsers] = useState<PanelUser[]>([])
  const [invites, setInvites] = useState<Invite[]>([])
  const [linkBaseUrl, setLinkBaseUrl] = useState("")
  const [maxGb, setMaxGb] = useState("")
  const [hours, setHours] = useState("")
  const [ready, setReady] = useState(false)
  const [usersError, setUsersError] = useState("")
  const [inviteError, setInviteError] = useState("")
  const [domainError, setDomainError] = useState("")
  const [sizeError, setSizeError] = useState("")
  const [settingsError, setSettingsError] = useState("")
  const [settingsNote, setSettingsNote] = useState("")
  const [invitePending, setInvitePending] = useState(false)
  const [settingsPending, setSettingsPending] = useState(false)

  useEffect(() => {
    let gone = false
    Promise.allSettled([
      api<PanelUser[]>("GET", "/api/admin/users"),
      api<Invite[]>("GET", "/api/admin/invites"),
      api<{ maxUploadBytes: number }>("GET", "/api/admin/settings"),
      api<{ origin: string; isPrimary: boolean }[]>("GET", "/api/admin/domains"),
    ]).then((results) => {
      if (gone) return
      const [usersResult, invitesResult, settingsResult, domainsResult] = results
      if (usersResult.status === "fulfilled") setUsers(usersResult.value)
      else setUsersError(errorText(usersResult.reason))
      if (invitesResult.status === "fulfilled") setInvites(invitesResult.value)
      else setInviteError(errorText(invitesResult.reason))
      if (settingsResult.status === "fulfilled") {
        setMaxGb(bytesToGb(settingsResult.value.maxUploadBytes))
      } else {
        setSettingsError(errorText(settingsResult.reason))
      }
      if (domainsResult.status === "fulfilled") {
        setLinkBaseUrl(domainsResult.value.find((domain) => domain.isPrimary)?.origin ?? "")
      } else {
        setDomainError(errorText(domainsResult.reason))
      }
      setReady(true)
    })
    return () => {
      gone = true
    }
  }, [])

  async function changeRole(user: PanelUser, role: string) {
    const previous = user.role
    setUsersError("")
    setUsers((current) => current.map((row) => (row.id === user.id ? { ...row, role } : row)))
    try {
      await api("PATCH", `/api/admin/users/${user.id}`, { role })
    } catch (err) {
      setUsers((current) => current.map((row) => (row.id === user.id ? { ...row, role: previous } : row)))
      setUsersError(errorText(err))
    }
  }

  async function createInvite(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const raw = hours.trim()
    let body: { expiresInHours?: number } = {}
    if (raw !== "") {
      if (!/^[1-9]\d*$/.test(raw)) {
        setInviteError("Expiry must be a whole number of hours, at least 1.")
        return
      }
      body = { expiresInHours: Number(raw) }
    }
    setInviteError("")
    setInvitePending(true)
    try {
      await api("POST", "/api/admin/invites", body)
      setHours("")
      setInvites(await api<Invite[]>("GET", "/api/admin/invites"))
    } catch (err) {
      setInviteError(errorText(err))
    } finally {
      setInvitePending(false)
    }
  }

  async function deleteInvite(code: string) {
    setInviteError("")
    try {
      await api("DELETE", `/api/admin/invites/${encodeURIComponent(code)}`)
      setInvites((current) => current.filter((invite) => invite.code !== code))
    } catch (err) {
      setInviteError(errorText(err))
    }
  }

  async function copyInvite(code: string) {
    const link = `${window.location.origin}/register?invite=${encodeURIComponent(code)}`
    try {
      await navigator.clipboard.writeText(link)
    } catch {
      setInviteError("Could not copy the invite link.")
    }
  }

  async function saveSettings(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSizeError("")
    setSettingsError("")
    setSettingsNote("")
    const bytes = gbToBytes(maxGb)
    if (bytes === null) {
      setSizeError("Enter a size in GB, such as 1 or 1.5.")
      return
    }
    setSettingsPending(true)
    try {
      await api("PUT", "/api/admin/settings", { maxUploadBytes: bytes })
      setMaxGb(bytesToGb(bytes))
      setSettingsNote("Saved.")
    } catch (err) {
      const message = errorText(err)
      const lower = message.toLowerCase()
      if (lower.includes("upload") || lower.includes("byte")) setSizeError(message)
      else setSettingsError(message)
    } finally {
      setSettingsPending(false)
    }
  }

  if (!ready) return <Skeleton className="h-80 w-full" />

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>Users</CardTitle>
          <CardDescription>Roles, passwords, and accounts.</CardDescription>
        </CardHeader>
        <CardContent className="overflow-x-auto">
          {usersError !== "" ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{usersError}</AlertDescription>
            </Alert>
          ) : null}
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b text-left">
                <th className="py-2 font-medium">Name</th>
                <th className="py-2 font-medium">Role</th>
                <th className="py-2 font-medium">Files</th>
                <th className="py-2 font-medium">Storage</th>
                <th className="py-2 font-medium">Password</th>
                <th className="py-2 font-medium">Delete</th>
              </tr>
            </thead>
            <tbody>
              {users.map((user) => (
                <tr key={user.id} className="border-b align-middle">
                  <td className="py-2">{user.username}</td>
                  <td className="py-2">
                    <select
                      className="h-8 rounded-lg border border-input bg-transparent px-2"
                      aria-label={`Role for ${user.username}`}
                      value={user.role}
                      onChange={(event) => changeRole(user, event.target.value)}
                    >
                      <option value="user">user</option>
                      <option value="admin">admin</option>
                    </select>
                  </td>
                  <td className="py-2">{user.files}</td>
                  <td className="py-2">{formatBytes(user.bytes)}</td>
                  <td className="py-2">
                    <PasswordCell userId={user.id} username={user.username} onError={setUsersError} />
                  </td>
                  <td className="py-2">
                    <DeleteUser
                      user={user}
                      disabled={user.id === session.id}
                      onDeleted={(id) => setUsers((current) => current.filter((row) => row.id !== id))}
                      onError={setUsersError}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Invites</CardTitle>
          <CardDescription>Create a link. Leave the hours empty for an invite that does not expire.</CardDescription>
        </CardHeader>
        <form onSubmit={createInvite} className="contents">
          <CardContent className="flex flex-col gap-4">
            <Field data-invalid={inviteError !== "" || undefined}>
              <FieldLabel htmlFor="invite-hours">Expiry in hours</FieldLabel>
              <Input
                id="invite-hours"
                inputMode="numeric"
                placeholder="optional"
                value={hours}
                onChange={(event) => setHours(event.target.value)}
              />
              <FieldError>{inviteError}</FieldError>
            </Field>
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left">
                    <th className="py-2 font-medium">Code</th>
                    <th className="py-2 font-medium">Expires</th>
                    <th className="py-2 font-medium">Used by</th>
                    <th className="py-2 font-medium"></th>
                  </tr>
                </thead>
                <tbody>
                  {invites.map((invite) => (
                    <tr key={invite.code} className="border-b">
                      <td className="py-2 font-mono">{invite.code}</td>
                      <td className="py-2">{when(invite.expiresAt)}</td>
                      <td className="py-2">{invite.usedBy ?? "Unused"}</td>
                      <td className="py-2">
                        <div className="flex gap-2">
                          <Button type="button" variant="outline" onClick={() => copyInvite(invite.code)}>
                            Copy link
                          </Button>
                          <Button type="button" variant="destructive" onClick={() => deleteInvite(invite.code)}>
                            Delete
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </CardContent>
          <CardFooter>
            <Button type="submit" disabled={invitePending}>
              Create invite
            </Button>
          </CardFooter>
        </form>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Settings</CardTitle>
          <CardDescription>The primary domain is used when a user has no domain preference.</CardDescription>
        </CardHeader>
        <form onSubmit={saveSettings} className="contents">
          <CardContent>
            <FieldGroup>
              <Field data-invalid={domainError !== "" || undefined}>
                <FieldLabel htmlFor="link-domain">Primary link domain</FieldLabel>
                <Input
                  id="link-domain"
                  value={linkBaseUrl}
                  readOnly
                />
                <FieldError>{domainError}</FieldError>
              </Field>
              <Field data-invalid={sizeError !== "" || undefined}>
                <FieldLabel htmlFor="max-upload">Maximum upload size (GB)</FieldLabel>
                <Input
                  id="max-upload"
                  inputMode="decimal"
                  value={maxGb}
                  onChange={(event) => setMaxGb(event.target.value)}
                  required
                />
                <FieldError>{sizeError}</FieldError>
              </Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-col items-start gap-3">
            {settingsError !== "" ? (
              <Alert variant="destructive">
                <AlertDescription>{settingsError}</AlertDescription>
              </Alert>
            ) : null}
            <Button type="submit" disabled={settingsPending}>
              Save settings
            </Button>
            {settingsNote !== "" ? <p>{settingsNote}</p> : null}
          </CardFooter>
        </form>
      </Card>
    </div>
  )
}

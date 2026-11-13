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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { ChoiceSelect } from "@/components/ChoiceSelect"
import { api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { errorText } from "@/lib/settings"
import { Domains } from "@/pages/admin/Domains"
import { FilesSettings } from "@/pages/admin/FilesSettings"
import { Imports } from "@/pages/admin/Imports"
import { RateLimit } from "@/pages/admin/RateLimit"
import { ServerActions } from "@/pages/admin/ServerActions"
import { Page } from "@/components/Page"

const ROLE_CHOICES = [
  { value: "user", label: "user" },
  { value: "admin", label: "admin" },
]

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
  const [hours, setHours] = useState("")
  const [ready, setReady] = useState(false)
  const [usersError, setUsersError] = useState("")
  const [inviteError, setInviteError] = useState("")
  const [invitePending, setInvitePending] = useState(false)

  useEffect(() => {
    let gone = false
    Promise.allSettled([api<PanelUser[]>("GET", "/api/admin/users"), api<Invite[]>("GET", "/api/admin/invites")]).then(
      (results) => {
        if (gone) return
        const [usersResult, invitesResult] = results
        if (usersResult.status === "fulfilled") setUsers(usersResult.value)
        else setUsersError(errorText(usersResult.reason))
        if (invitesResult.status === "fulfilled") setInvites(invitesResult.value)
        else setInviteError(errorText(invitesResult.reason))
        setReady(true)
      },
    )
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

  if (!ready) return <Skeleton className="h-80 w-full" />

  return (
    <Page title="Admin" description="Settings for the whole server." width="wide">
      <Tabs defaultValue="users" className="gap-6">
        <TabsList className="h-auto max-w-full flex-wrap justify-start">
          <TabsTrigger value="users">Users</TabsTrigger>
          <TabsTrigger value="invites">Invites</TabsTrigger>
          <TabsTrigger value="files">Files</TabsTrigger>
          <TabsTrigger value="domains">Domains</TabsTrigger>
          <TabsTrigger value="rate-limit">Rate limit</TabsTrigger>
          <TabsTrigger value="actions">Actions</TabsTrigger>
          <TabsTrigger value="imports">Imports</TabsTrigger>
        </TabsList>
        <TabsContent value="users">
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
                    <ChoiceSelect
                      size="sm"
                      className="w-28"
                      aria-label={`Role for ${user.username}`}
                      value={user.role}
                      onValueChange={(value) => changeRole(user, value)}
                      choices={ROLE_CHOICES}
                    />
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
        </TabsContent>
        <TabsContent value="invites">
      <Card>
        <CardHeader>
          <CardTitle>Invites</CardTitle>
          <CardDescription>Create a link. Leave the hours empty for an invite that does not expire.</CardDescription>
        </CardHeader>
        <form onSubmit={createInvite} className="contents">
          <CardContent className="flex flex-col gap-4">
            <FieldGroup>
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
            </FieldGroup>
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
        </TabsContent>
        <TabsContent value="files">
          <FilesSettings />
        </TabsContent>
        <TabsContent value="domains">
          <Domains />
        </TabsContent>
        <TabsContent value="rate-limit">
          <RateLimit />
        </TabsContent>
        <TabsContent value="actions">
          <ServerActions />
        </TabsContent>
        <TabsContent value="imports">
          <Imports />
        </TabsContent>
      </Tabs>
    </Page>
  )
}

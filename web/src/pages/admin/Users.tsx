import { useEffect, useState } from "react"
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
import { SettingGroup } from "@/components/SettingRows"
import { Input } from "@/components/ui/input"
import { ScrollArea, ScrollBar } from "@/components/ui/scroll-area"
import { Skeleton } from "@/components/ui/skeleton"
import { ChoiceSelect } from "@/components/ChoiceSelect"
import { api, type Session } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { errorText } from "@/lib/settings"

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
        className="min-w-40"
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

export function Users({ session }: { session: Session }) {
  const [users, setUsers] = useState<PanelUser[]>([])
  const [ready, setReady] = useState(false)
  const [usersError, setUsersError] = useState("")

  useEffect(() => {
    let gone = false
    api<PanelUser[]>("GET", "/api/admin/users")
      .then((rows) => {
        if (!gone) setUsers(rows)
      })
      .catch((err: unknown) => {
        if (!gone) setUsersError(errorText(err))
      })
      .finally(() => {
        if (!gone) setReady(true)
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

  if (!ready) return <Skeleton className="h-80 w-full" />

  return (
    <SettingGroup title="Users" description="Roles, passwords, and accounts.">
      <div className="p-4">
        {usersError !== "" ? (
          <Alert variant="destructive" className="mb-4">
            <AlertDescription>{usersError}</AlertDescription>
          </Alert>
        ) : null}
        <ScrollArea className="w-full">
          <table className="w-full min-w-[46rem] text-sm">
            <thead>
              <tr className="border-b text-left">
                <th className="px-3 py-2 font-medium">Name</th>
                <th className="px-3 py-2 font-medium">Role</th>
                <th className="px-3 py-2 font-medium">Files</th>
                <th className="px-3 py-2 font-medium">Storage</th>
                <th className="px-3 py-2 font-medium">Password</th>
                <th className="px-3 py-2 font-medium">Delete</th>
              </tr>
            </thead>
            <tbody>
              {users.map((user) => (
                <tr key={user.id} className="border-b align-middle">
                  <td className="px-3 py-2">{user.username}</td>
                  <td className="px-3 py-2">
                    <ChoiceSelect
                      size="sm"
                      className="w-28"
                      aria-label={`Role for ${user.username}`}
                      value={user.role}
                      onValueChange={(value) => changeRole(user, value)}
                      choices={ROLE_CHOICES}
                    />
                  </td>
                  <td className="px-3 py-2">{user.files}</td>
                  <td className="px-3 py-2">{formatBytes(user.bytes)}</td>
                  <td className="px-3 py-2">
                    <PasswordCell userId={user.id} username={user.username} onError={setUsersError} />
                  </td>
                  <td className="px-3 py-2">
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
          <ScrollBar orientation="horizontal" />
        </ScrollArea>
      </div>
    </SettingGroup>
  )
}

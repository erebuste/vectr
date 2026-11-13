import { useEffect, useState, type FormEvent } from "react"
import { Button } from "@/components/ui/button"
import { SettingGroup } from "@/components/SettingRows"
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { errorText } from "@/lib/settings"
import { ScrollArea, ScrollBar } from "@/components/ui/scroll-area"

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

export function Invites() {
  const [invites, setInvites] = useState<Invite[]>([])
  const [hours, setHours] = useState("")
  const [ready, setReady] = useState(false)
  const [inviteError, setInviteError] = useState("")
  const [invitePending, setInvitePending] = useState(false)

  useEffect(() => {
    let gone = false
    api<Invite[]>("GET", "/api/admin/invites")
      .then((rows) => {
        if (!gone) setInvites(rows)
      })
      .catch((err: unknown) => {
        if (!gone) setInviteError(errorText(err))
      })
      .finally(() => {
        if (!gone) setReady(true)
      })
    return () => {
      gone = true
    }
  }, [])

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
      <SettingGroup title="Invites" description="Create a link. Leave the hours empty for an invite that does not expire.">
        <form onSubmit={createInvite} className="contents">
          <div className="p-4 flex flex-col gap-4">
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
            <ScrollArea className="w-full">
              <table className="w-full min-w-[30rem] text-sm">
                <thead>
                  <tr className="border-b text-left">
                    <th className="px-3 py-2 font-medium">Code</th>
                    <th className="px-3 py-2 font-medium">Expires</th>
                    <th className="px-3 py-2 font-medium">Used by</th>
                    <th className="px-3 py-2 font-medium"></th>
                  </tr>
                </thead>
                <tbody>
                  {invites.map((invite) => (
                    <tr key={invite.code} className="border-b">
                      <td className="px-3 py-2 font-mono">{invite.code}</td>
                      <td className="px-3 py-2">{when(invite.expiresAt)}</td>
                      <td className="px-3 py-2">{invite.usedBy ?? "Unused"}</td>
                      <td className="px-3 py-2">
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
  <ScrollBar orientation="horizontal" />
            </ScrollArea>
          </div>
          <div className="flex items-center gap-2 border-t px-4 py-3">
            <Button type="submit" disabled={invitePending}>
              Create invite
            </Button>
          </div>
        </form>
      </SettingGroup>
  )
}

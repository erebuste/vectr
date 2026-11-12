import { useEffect, useState, type FormEvent } from "react"
import { useOutletContext } from "react-router"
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
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Session } from "@/lib/api"
import { errorText } from "@/lib/settings"
import { downloadSxcu } from "@/lib/sxcu"

const selectClass =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"

type Settings = {
  nameFormat?: string
  convert?: string
  domain?: string
  expires?: string
  keepName?: boolean
  maxViews?: number
  hasPassword: boolean
}

type Uploader = {
  id: number
  name: string
  settings: Settings
  createdAt: string
  lastUsedAt: string | null
}

type Draft = {
  name: string
  nameFormat: string
  convert: string
  domain: string
  expires: string
  keepName: string
  maxViews: string
  password: string
  clearPassword: boolean
}

const emptyDraft: Draft = {
  name: "",
  nameFormat: "",
  convert: "",
  domain: "",
  expires: "",
  keepName: "",
  maxViews: "",
  password: "",
  clearPassword: false,
}

function draftFrom(uploader: Uploader): Draft {
  const settings = uploader.settings
  return {
    name: uploader.name,
    nameFormat: settings.nameFormat ?? "",
    convert: settings.convert ?? "",
    domain: settings.domain ?? "",
    expires: settings.expires ?? "",
    keepName: settings.keepName === true ? "on" : settings.keepName === false ? "off" : "",
    maxViews: settings.maxViews == null ? "" : String(settings.maxViews),
    password: "",
    clearPassword: false,
  }
}

function settingsBody(draft: Draft): Record<string, unknown> {
  const settings: Record<string, unknown> = {}
  if (draft.nameFormat) settings.nameFormat = draft.nameFormat
  if (draft.convert) settings.convert = draft.convert
  if (draft.domain) settings.domain = draft.domain
  if (draft.expires.trim() !== "") settings.expires = draft.expires.trim()
  if (draft.keepName === "on") settings.keepName = true
  if (draft.keepName === "off") settings.keepName = false
  if (draft.maxViews.trim() !== "") settings.maxViews = Number(draft.maxViews)
  if (draft.clearPassword) settings.password = ""
  else if (draft.password !== "") settings.password = draft.password
  return settings
}

function sxcuName(name: string): string {
  const safe = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "")
  return safe === "" ? "vectr.sxcu" : `vectr-${safe}.sxcu`
}

function when(value: string | null): string {
  if (!value) return "Never"
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

export function Uploaders() {
  const session = useOutletContext<Session>()
  const [items, setItems] = useState<Uploader[] | null>(null)
  const [loadError, setLoadError] = useState("")
  const [draft, setDraft] = useState<Draft>(emptyDraft)
  const [editing, setEditing] = useState<Uploader | null>(null)
  const [formError, setFormError] = useState("")
  const [pending, setPending] = useState(false)
  const [token, setToken] = useState("")
  const [tokenName, setTokenName] = useState("")
  const [copyError, setCopyError] = useState("")
  const [removeId, setRemoveId] = useState<number | null>(null)

  async function load() {
    const next = await api<Uploader[]>("GET", "/api/me/uploaders")
    setItems(next)
    setLoadError("")
  }

  useEffect(() => {
    let gone = false
    load().catch((err: unknown) => {
      if (!gone) setLoadError(errorText(err))
    })
    return () => {
      gone = true
    }
  }, [])

  function edit(uploader: Uploader) {
    setEditing(uploader)
    setDraft(draftFrom(uploader))
    setFormError("")
  }

  function startNew() {
    setEditing(null)
    setDraft(emptyDraft)
    setFormError("")
  }

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const name = draft.name.trim()
    if (name === "" || [...name].length > 64) {
      setFormError("Name must be 1 to 64 characters.")
      return
    }
    if (draft.maxViews.trim() !== "" && !/^[1-9]\d*$/.test(draft.maxViews.trim())) {
      setFormError("Max views must be at least 1.")
      return
    }
    setFormError("")
    setPending(true)
    const body = { name, settings: settingsBody(draft) }
    try {
      if (editing) {
        const updated = await api<Uploader>("PATCH", `/api/me/uploaders/${editing.id}`, body)
        setEditing(updated)
        setDraft(draftFrom(updated))
      } else {
        const created = await api<{ uploader: Uploader; token: string }>("POST", "/api/me/uploaders", body)
        setToken(created.token)
        setTokenName(created.uploader.name)
        setCopyError("")
        startNew()
      }
      await load()
    } catch (err) {
      setFormError(errorText(err))
    } finally {
      setPending(false)
    }
  }

  async function remove(id: number) {
    setRemoveId(null)
    setFormError("")
    try {
      await api("DELETE", `/api/me/uploaders/${id}`)
      if (editing?.id === id) startNew()
      await load()
    } catch (err) {
      setLoadError(errorText(err))
    }
  }

  async function copyToken() {
    try {
      await navigator.clipboard.writeText(token)
      setCopyError("")
    } catch {
      setCopyError("Could not copy the token.")
    }
  }

  const origins = session.domains.map((item) => item.origin)
  if (draft.domain !== "" && !origins.includes(draft.domain)) origins.unshift(draft.domain)
  const removing = items?.find((item) => item.id === removeId)

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6">
      {token !== "" ? (
        <Card>
          <CardHeader>
            <CardTitle>Uploader token</CardTitle>
            <CardDescription>
              This token for {tokenName} is shown once. Copy it or download the ShareX config now.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <Field>
              <FieldLabel htmlFor="uploader-token">Token</FieldLabel>
              <Input id="uploader-token" readOnly value={token} />
            </Field>
            <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" onClick={() => void copyToken()}>
                Copy
              </Button>
              <Button type="button" variant="outline" onClick={() => downloadSxcu(token, sxcuName(tokenName))}>
                Download ShareX config
              </Button>
            </div>
            {copyError !== "" ? (
              <Alert variant="destructive">
                <AlertDescription>{copyError}</AlertDescription>
              </Alert>
            ) : null}
          </CardContent>
        </Card>
      ) : null}
      <Card>
        <CardHeader>
          <CardTitle>Uploaders</CardTitle>
          <CardDescription>
            Each uploader is a ShareX config. Default uses your App uploads settings. Editing an uploader changes it
            immediately; no need to re-import into ShareX.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {loadError !== "" ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{loadError}</AlertDescription>
            </Alert>
          ) : null}
          {items === null ? (
            <Skeleton className="h-24 w-full" />
          ) : items.length === 0 ? (
            <p>No uploaders yet.</p>
          ) : (
            <ul className="flex flex-col">
              {items.map((item) => (
                <li key={item.id} className="flex flex-wrap items-center justify-between gap-2 border-b py-3">
                  <div>
                    <p className="font-medium">{item.name}</p>
                    <p>Last used {when(item.lastUsedAt)}</p>
                  </div>
                  <div className="flex gap-2">
                    <Button type="button" variant="outline" onClick={() => edit(item)}>
                      Edit
                    </Button>
                    <Button type="button" variant="outline" onClick={() => setRemoveId(item.id)}>
                      Delete
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{editing ? `Edit ${editing.name}` : "New uploader"}</CardTitle>
          <CardDescription>
            {editing
              ? "Leave the password blank to keep the current one."
              : "The token is shown once, after you create the uploader."}
          </CardDescription>
        </CardHeader>
        <form onSubmit={onSubmit} className="contents">
          <CardContent>
            <FieldGroup>
              <Field data-invalid={formError !== "" || undefined}>
                <FieldLabel htmlFor="uploader-name">Name</FieldLabel>
                <Input
                  id="uploader-name"
                  value={draft.name}
                  required
                  maxLength={64}
                  onChange={(event) => setDraft({ ...draft, name: event.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-name-format">Name format</FieldLabel>
                <select
                  id="uploader-name-format"
                  className={selectClass}
                  value={draft.nameFormat}
                  onChange={(event) => setDraft({ ...draft, nameFormat: event.target.value })}
                >
                  <option value="">Default</option>
                  <option value="random">Random</option>
                  <option value="date">Date</option>
                  <option value="filename">Use file name</option>
                  <option value="gfycat">Gfycat</option>
                </select>
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-convert">Convert</FieldLabel>
                <select
                  id="uploader-convert"
                  className={selectClass}
                  value={draft.convert}
                  onChange={(event) => setDraft({ ...draft, convert: event.target.value })}
                >
                  <option value="">Default</option>
                  <option value="off">Off</option>
                  <option value="png">PNG</option>
                  <option value="jpg">JPG</option>
                  <option value="webp">WebP</option>
                </select>
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-max-views">Max views</FieldLabel>
                <Input
                  id="uploader-max-views"
                  inputMode="numeric"
                  value={draft.maxViews}
                  placeholder="Default"
                  onChange={(event) => setDraft({ ...draft, maxViews: event.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-domain">Domain</FieldLabel>
                <select
                  id="uploader-domain"
                  className={selectClass}
                  value={draft.domain}
                  onChange={(event) => setDraft({ ...draft, domain: event.target.value })}
                >
                  <option value="">Default</option>
                  {origins.map((origin) => (
                    <option key={origin} value={origin}>
                      {origin}
                    </option>
                  ))}
                </select>
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-keep-name">Keep original name</FieldLabel>
                <select
                  id="uploader-keep-name"
                  className={selectClass}
                  value={draft.keepName}
                  onChange={(event) => setDraft({ ...draft, keepName: event.target.value })}
                >
                  <option value="">Default</option>
                  <option value="on">On</option>
                  <option value="off">Off</option>
                </select>
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-expires">Expiry</FieldLabel>
                <Input
                  id="uploader-expires"
                  value={draft.expires}
                  placeholder="Default, or 7d, 12h, never"
                  onChange={(event) => setDraft({ ...draft, expires: event.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="uploader-password">Password</FieldLabel>
                <Input
                  id="uploader-password"
                  type="password"
                  autoComplete="new-password"
                  value={draft.password}
                  disabled={draft.clearPassword}
                  onChange={(event) => setDraft({ ...draft, password: event.target.value, clearPassword: false })}
                />
                <FieldDescription>
                  {editing?.settings.hasPassword
                    ? "This uploader has a password. A new password replaces it."
                    : "Optional. People who open the link must enter it."}
                </FieldDescription>
              </Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-col items-start gap-3">
            {formError !== "" ? (
              <Alert variant="destructive">
                <AlertDescription>{formError}</AlertDescription>
              </Alert>
            ) : null}
            <div className="flex flex-wrap gap-2">
              <Button type="submit" disabled={pending}>
                {editing ? "Save" : "Create uploader"}
              </Button>
              {editing ? (
                <Button type="button" variant="outline" onClick={startNew}>
                  New uploader
                </Button>
              ) : null}
              {editing?.settings.hasPassword ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setDraft({ ...draft, password: "", clearPassword: !draft.clearPassword })}
                >
                  {draft.clearPassword ? "Keep password" : "Remove password"}
                </Button>
              ) : null}
            </div>
          </CardFooter>
        </form>
      </Card>
      <AlertDialog open={removeId !== null} onOpenChange={(open) => !open && setRemoveId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {removing?.name ?? "this uploader"}?</AlertDialogTitle>
            <AlertDialogDescription>Its token stops working immediately.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (removeId !== null) void remove(removeId)
              }}
            >
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

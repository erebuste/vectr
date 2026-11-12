import { useEffect, useState, type FormEvent } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Session } from "@/lib/api"
import { errorText } from "@/lib/settings"

const selectClass =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"

type Group = {
  nameFormat: string
  convert: string
  keepName: string
}

type DefaultsWire = {
  nameFormat?: string
  convert?: string
  keepName?: boolean
}

const emptyGroup: Group = { nameFormat: "", convert: "", keepName: "" }

function groupFrom(value: DefaultsWire | undefined): Group {
  return {
    nameFormat: value?.nameFormat ?? "",
    convert: value?.convert ?? "",
    keepName: value?.keepName === true ? "on" : value?.keepName === false ? "off" : "",
  }
}

function groupBody(group: Group): DefaultsWire {
  const body: DefaultsWire = {}
  if (group.nameFormat) body.nameFormat = group.nameFormat
  if (group.convert) body.convert = group.convert
  if (group.keepName === "on") body.keepName = true
  if (group.keepName === "off") body.keepName = false
  return body
}

function formatOptions() {
  return (
    <>
      <option value="">Server default</option>
      <option value="random">Random</option>
      <option value="date">Date</option>
      <option value="filename">Use file name</option>
      <option value="gfycat">Gfycat</option>
    </>
  )
}

function convertOptions() {
  return (
    <>
      <option value="">Server default</option>
      <option value="off">Off</option>
      <option value="png">PNG</option>
      <option value="jpg">JPG</option>
      <option value="webp">WebP</option>
    </>
  )
}

function keepOptions() {
  return (
    <>
      <option value="">Server default</option>
      <option value="on">On</option>
      <option value="off">Off</option>
    </>
  )
}

function GroupFields({
  prefix,
  group,
  onChange,
}: {
  prefix: string
  group: Group
  onChange: (next: Group) => void
}) {
  return (
    <>
      <Field>
        <FieldLabel htmlFor={`${prefix}-name-format`}>Name format</FieldLabel>
        <select
          id={`${prefix}-name-format`}
          className={selectClass}
          value={group.nameFormat}
          onChange={(event) => onChange({ ...group, nameFormat: event.target.value })}
        >
          {formatOptions()}
        </select>
      </Field>
      <Field>
        <FieldLabel htmlFor={`${prefix}-convert`}>Convert</FieldLabel>
        <select
          id={`${prefix}-convert`}
          className={selectClass}
          value={group.convert}
          onChange={(event) => onChange({ ...group, convert: event.target.value })}
        >
          {convertOptions()}
        </select>
      </Field>
      <Field>
        <FieldLabel htmlFor={`${prefix}-keep-name`}>Keep original name</FieldLabel>
        <select
          id={`${prefix}-keep-name`}
          className={selectClass}
          value={group.keepName}
          onChange={(event) => onChange({ ...group, keepName: event.target.value })}
        >
          {keepOptions()}
        </select>
        <FieldDescription>On, a download uses the name the file was uploaded with.</FieldDescription>
      </Field>
    </>
  )
}

export function Settings() {
  const session = useOutletContext<Session>()
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [passwordError, setPasswordError] = useState("")
  const [passwordNote, setPasswordNote] = useState("")
  const [passwordPending, setPasswordPending] = useState(false)
  const [app, setApp] = useState<Group>(emptyGroup)
  const [manual, setManual] = useState<Group>(emptyGroup)
  const [domain, setDomain] = useState(session.domain)
  const [savedDomain, setSavedDomain] = useState(session.domain)
  const [defaultsReady, setDefaultsReady] = useState(false)
  const [defaultsError, setDefaultsError] = useState("")
  const [saveError, setSaveError] = useState("")
  const [saveNote, setSaveNote] = useState("")
  const [savePending, setSavePending] = useState(false)

  useEffect(() => {
    let gone = false
    api<{ app?: DefaultsWire; manual?: DefaultsWire }>("GET", "/api/me/upload-defaults")
      .then((prefs) => {
        if (gone) return
        setApp(groupFrom(prefs.app))
        setManual(groupFrom(prefs.manual))
      })
      .catch((err: unknown) => {
        if (!gone) setDefaultsError(errorText(err))
      })
      .finally(() => {
        if (!gone) setDefaultsReady(true)
      })
    return () => {
      gone = true
    }
  }, [])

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

  async function onDefaults(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSaveError("")
    setSaveNote("")
    setSavePending(true)
    try {
      await api("PUT", "/api/me/upload-defaults", { app: groupBody(app), manual: groupBody(manual) })
      if (domain !== savedDomain) {
        await api("PUT", "/api/me/domain", { origin: domain === "" ? null : domain })
        setSavedDomain(domain)
      }
      setSaveNote("Saved.")
    } catch (err) {
      setSaveError(errorText(err))
    } finally {
      setSavePending(false)
    }
  }

  const origins = session.domains.map((item) => item.origin)
  if (session.domain !== "" && !origins.includes(session.domain)) origins.unshift(session.domain)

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
      <Card>
        <CardHeader>
          <CardTitle>Upload defaults</CardTitle>
          <CardDescription>
            App uploads are ShareX and other token uploads. Manual uploads are the Upload page. Server default uses the
            admin's file settings. The domain is one choice for the whole account.
          </CardDescription>
        </CardHeader>
        {!defaultsReady ? (
          <CardContent>
            <Skeleton className="h-64 w-full" />
          </CardContent>
        ) : (
          <form onSubmit={onDefaults} className="contents">
            <CardContent>
              <FieldGroup>
                {defaultsError !== "" ? (
                  <Alert variant="destructive">
                    <AlertDescription>{defaultsError}</AlertDescription>
                  </Alert>
                ) : null}
                <Field>
                  <FieldLabel htmlFor="default-domain">Default domain</FieldLabel>
                  <select
                    id="default-domain"
                    className={selectClass}
                    value={domain}
                    onChange={(event) => setDomain(event.target.value)}
                  >
                    <option value="">Server default</option>
                    {origins.map((origin) => (
                      <option key={origin} value={origin}>
                        {origin}
                      </option>
                    ))}
                  </select>
                  <FieldDescription>
                    Links use this domain. It is saved only when you change this list. Server default follows the primary
                    domain. App uploads and manual uploads share it.
                  </FieldDescription>
                </Field>
                <p className="font-medium">App uploads</p>
                <GroupFields prefix="app" group={app} onChange={setApp} />
                <p className="font-medium">Manual uploads</p>
                <GroupFields prefix="manual" group={manual} onChange={setManual} />
              </FieldGroup>
            </CardContent>
            <CardFooter className="flex flex-col items-start gap-3">
              {saveError !== "" ? (
                <Alert variant="destructive">
                  <AlertDescription>{saveError}</AlertDescription>
                </Alert>
              ) : null}
              <Button type="submit" disabled={savePending || defaultsError !== ""}>
                Save defaults
              </Button>
              {saveNote !== "" ? <p>{saveNote}</p> : null}
            </CardFooter>
          </form>
        )}
      </Card>
    </div>
  )
}

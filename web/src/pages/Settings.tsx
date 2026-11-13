import { useEffect, useState, type FormEvent } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { ChoiceSelect } from "@/components/ChoiceSelect"
import { api, type Session } from "@/lib/api"
import { convertChoices, keepNameChoices, nameFormatChoices, withDefault } from "@/lib/choices"
import { errorText } from "@/lib/settings"
import { Page } from "@/components/Page"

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

const FORMAT_CHOICES = withDefault("Server default", nameFormatChoices)
const CONVERT_CHOICES = withDefault("Server default", convertChoices)
const KEEP_CHOICES = withDefault("Server default", keepNameChoices)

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
        <ChoiceSelect
          id={`${prefix}-name-format`}
          value={group.nameFormat}
          onValueChange={(value) => onChange({ ...group, nameFormat: value })}
          choices={FORMAT_CHOICES}
        />
      </Field>
      <Field>
        <FieldLabel htmlFor={`${prefix}-convert`}>Convert</FieldLabel>
        <ChoiceSelect
          id={`${prefix}-convert`}
          value={group.convert}
          onValueChange={(value) => onChange({ ...group, convert: value })}
          choices={CONVERT_CHOICES}
        />
      </Field>
      <Field>
        <FieldLabel htmlFor={`${prefix}-keep-name`}>Keep original name</FieldLabel>
        <ChoiceSelect
          id={`${prefix}-keep-name`}
          value={group.keepName}
          onValueChange={(value) => onChange({ ...group, keepName: value })}
          choices={KEEP_CHOICES}
        />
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
    <Page title="Settings" description="Your password and upload defaults." width="wide">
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
                  <ChoiceSelect
                    id="default-domain"
                    value={domain}
                    onValueChange={setDomain}
                    choices={[
                      { value: "", label: "Server default" },
                      ...origins.map((origin) => ({ value: origin, label: origin })),
                    ]}
                  />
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
    </Page>
  )
}

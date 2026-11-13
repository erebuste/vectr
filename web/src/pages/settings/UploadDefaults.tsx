import { useEffect, useState, type FormEvent } from "react"
import { useOutletContext } from "react-router"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Skeleton } from "@/components/ui/skeleton"
import { SaveBar, useLeaveGuard } from "@/components/SaveBar"
import { SettingGroup, SettingRow } from "@/components/SettingRows"
import { sameValues } from "@/lib/dirty"
import { ChoiceSelect } from "@/components/ChoiceSelect"
import { api, type Session } from "@/lib/api"
import { convertChoices, keepNameChoices, nameFormatChoices, withDefault } from "@/lib/choices"
import { errorText } from "@/lib/settings"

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

function GroupRows({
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
      <SettingRow label="Name format" htmlFor={`${prefix}-name-format`}>
        <ChoiceSelect
          id={`${prefix}-name-format`}
          value={group.nameFormat}
          onValueChange={(value) => onChange({ ...group, nameFormat: value })}
          choices={FORMAT_CHOICES}
        />
      </SettingRow>
      <SettingRow label="Convert" htmlFor={`${prefix}-convert`}>
        <ChoiceSelect
          id={`${prefix}-convert`}
          value={group.convert}
          onValueChange={(value) => onChange({ ...group, convert: value })}
          choices={CONVERT_CHOICES}
        />
      </SettingRow>
      <SettingRow
        label="Keep original name"
        description="On, a download uses the name the file was uploaded with."
        htmlFor={`${prefix}-keep-name`}
      >
        <ChoiceSelect
          id={`${prefix}-keep-name`}
          value={group.keepName}
          onValueChange={(value) => onChange({ ...group, keepName: value })}
          choices={KEEP_CHOICES}
        />
      </SettingRow>
    </>
  )
}

type Snapshot = Record<string, string>

function snapshot(domain: string, app: Group, manual: Group): Snapshot {
  return {
    domain,
    appNameFormat: app.nameFormat,
    appConvert: app.convert,
    appKeepName: app.keepName,
    manualNameFormat: manual.nameFormat,
    manualConvert: manual.convert,
    manualKeepName: manual.keepName,
  }
}

export function UploadDefaults() {
  const session = useOutletContext<Session>()
  const [app, setApp] = useState<Group>(emptyGroup)
  const [manual, setManual] = useState<Group>(emptyGroup)
  const [domain, setDomain] = useState(session.domain)
  const [savedDomain, setSavedDomain] = useState(session.domain)
  const [defaultsReady, setDefaultsReady] = useState(false)
  const [defaultsError, setDefaultsError] = useState("")
  const [saveError, setSaveError] = useState("")
  const [saveNote, setSaveNote] = useState("")
  const [savePending, setSavePending] = useState(false)
  const [loaded, setLoaded] = useState<Snapshot | null>(null)

  const dirty = !sameValues(loaded, snapshot(domain, app, manual))
  const leaveGuard = useLeaveGuard(dirty)

  useEffect(() => {
    let gone = false
    // The outlet session is from page load and goes stale after a save, so read the domain afresh.
    Promise.all([
      api<{ app?: DefaultsWire; manual?: DefaultsWire }>("GET", "/api/me/upload-defaults"),
      api<Session>("GET", "/api/me"),
    ])
      .then(([prefs, me]) => {
        if (gone) return
        const nextApp = groupFrom(prefs.app)
        const nextManual = groupFrom(prefs.manual)
        setApp(nextApp)
        setManual(nextManual)
        setDomain(me.domain)
        setSavedDomain(me.domain)
        setLoaded(snapshot(me.domain, nextApp, nextManual))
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

  async function onDefaults(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSaveError("")
    setSaveNote("")
    setSavePending(true)
    try {
      await api("PUT", "/api/me/upload-defaults", { app: groupBody(app), manual: groupBody(manual) })
      // The server now has these preferences even if the domain save below fails.
      setLoaded(snapshot(savedDomain, app, manual))
      if (domain !== savedDomain) {
        await api("PUT", "/api/me/domain", { origin: domain === "" ? null : domain })
        setSavedDomain(domain)
      }
      setLoaded(snapshot(domain, app, manual))
      setSaveNote("Saved.")
    } catch (err) {
      setSaveError(errorText(err))
    } finally {
      setSavePending(false)
    }
  }

  function reset() {
    if (loaded === null) return
    setDomain(loaded.domain)
    setApp({ nameFormat: loaded.appNameFormat, convert: loaded.appConvert, keepName: loaded.appKeepName })
    setManual({ nameFormat: loaded.manualNameFormat, convert: loaded.manualConvert, keepName: loaded.manualKeepName })
    setSaveError("")
    setSaveNote("")
  }

  const origins = session.domains.map((item) => item.origin)
  if (savedDomain !== "" && !origins.includes(savedDomain)) origins.unshift(savedDomain)

  if (!defaultsReady) return <Skeleton className="h-64 w-full" />

  return (
    <div className="flex flex-col gap-6">
      {defaultsError !== "" ? (
        <Alert variant="destructive">
          <AlertDescription>{defaultsError}</AlertDescription>
        </Alert>
      ) : null}
      <form id="settings-upload-defaults" onSubmit={onDefaults} className="flex flex-col gap-6">
        <SettingGroup
          title="Links"
          description="The domain is one choice for the whole account. App uploads are ShareX and other token uploads. Manual uploads are the Upload page. Server default uses the admin's file settings."
        >
          <SettingRow
            label="Default domain"
            description="Links use this domain. It is saved only when you change this list. Server default follows the primary domain. App uploads and manual uploads share it."
            htmlFor="default-domain"
          >
            <ChoiceSelect
              id="default-domain"
              value={domain}
              onValueChange={setDomain}
              choices={[
                { value: "", label: "Server default" },
                ...origins.map((origin) => ({ value: origin, label: origin })),
              ]}
            />
          </SettingRow>
        </SettingGroup>
        <SettingGroup title="App uploads" description="ShareX and other token uploads.">
          <GroupRows prefix="app" group={app} onChange={setApp} />
        </SettingGroup>
        <SettingGroup title="Manual uploads" description="Files sent from the Upload page.">
          <GroupRows prefix="manual" group={manual} onChange={setManual} />
        </SettingGroup>
      </form>
      <SaveBar
        dirty={dirty && defaultsError === ""}
        pending={savePending}
        error={saveError}
        note={saveNote}
        form="settings-upload-defaults"
        onReset={reset}
      />
      {leaveGuard}
    </div>
  )
}

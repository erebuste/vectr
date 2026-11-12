import { useCallback, useEffect, useState, type FormEvent } from "react"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { errorText } from "@/lib/settings"

type Domain = {
  origin: string
  isPrimary: boolean
  createdAt: string
}

export function Domains() {
  const [domains, setDomains] = useState<Domain[]>([])
  const [origin, setOrigin] = useState("")
  const [originError, setOriginError] = useState("")
  const [listError, setListError] = useState("")
  const [ready, setReady] = useState(false)
  const [pending, setPending] = useState("")

  const load = useCallback(async () => {
    const next = await api<Domain[]>("GET", "/api/admin/domains")
    setDomains(next)
  }, [])

  useEffect(() => {
    let gone = false
    load()
      .catch((err) => {
        if (!gone) setListError(errorText(err))
      })
      .finally(() => {
        if (!gone) setReady(true)
      })
    return () => {
      gone = true
    }
  }, [load])

  async function addDomain(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setOriginError("")
    setListError("")
    setPending("add")
    try {
      await api("POST", "/api/admin/domains", { origin: origin.trim() })
      setOrigin("")
      await load()
    } catch (err) {
      setOriginError(errorText(err))
    } finally {
      setPending("")
    }
  }

  async function setPrimary(value: string) {
    setListError("")
    setPending(value)
    try {
      await api("POST", "/api/admin/domains/primary", { origin: value })
      await load()
    } catch (err) {
      setListError(errorText(err))
    } finally {
      setPending("")
    }
  }

  async function remove(value: string) {
    setListError("")
    setPending(value)
    try {
      await api("DELETE", `/api/admin/domains/${encodeURIComponent(value)}`)
      await load()
    } catch (err) {
      setListError(errorText(err))
    } finally {
      setPending("")
    }
  }

  if (!ready) return <Skeleton className="h-48 w-full" />

  return (
    <Card>
      <CardHeader>
        <CardTitle>Domains</CardTitle>
        <CardDescription>
          New links use the primary domain unless a user picks another. A file stays available on every domain that reaches this server. The primary domain cannot be removed.
        </CardDescription>
      </CardHeader>
      <form onSubmit={addDomain} className="contents" autoComplete="off">
        <CardContent className="flex flex-col gap-4">
          <FieldGroup>
            <Field data-invalid={originError !== "" || undefined}>
              <FieldLabel htmlFor="domain-origin">Domain</FieldLabel>
              <Input
                id="domain-origin"
                value={origin}
                placeholder="https://i.example.com"
                spellCheck={false}
                aria-invalid={originError !== "" || undefined}
                onChange={(event) => setOrigin(event.target.value)}
                required
              />
              <FieldDescription>An http or https address with a host and no path.</FieldDescription>
              <FieldError>{originError}</FieldError>
            </Field>
          </FieldGroup>
          {listError !== "" ? (
            <Alert variant="destructive">
              <AlertDescription>{listError}</AlertDescription>
            </Alert>
          ) : null}
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b text-left">
                  <th className="py-2 font-medium">Domain</th>
                  <th className="py-2 font-medium">Primary</th>
                  <th className="py-2 font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {domains.map((domain) => (
                  <tr key={domain.origin} className="border-b">
                    <td className="py-2 font-mono">{domain.origin}</td>
                    <td className="py-2">{domain.isPrimary ? "Primary" : ""}</td>
                    <td className="py-2">
                      <div className="flex flex-wrap gap-2">
                        <Button
                          type="button"
                          variant="outline"
                          disabled={domain.isPrimary || pending !== ""}
                          onClick={() => void setPrimary(domain.origin)}
                        >
                          Set primary
                        </Button>
                        <Button
                          type="button"
                          variant="destructive"
                          disabled={domain.isPrimary || pending !== ""}
                          onClick={() => void remove(domain.origin)}
                        >
                          Remove
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {domains.length === 0 && listError === "" ? <p>No domains.</p> : null}
          </div>
        </CardContent>
        <CardFooter>
          <Button type="submit" disabled={pending !== ""}>
            Add domain
          </Button>
        </CardFooter>
      </form>
    </Card>
  )
}

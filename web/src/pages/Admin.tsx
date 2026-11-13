import { Navigate, useParams } from "react-router"
import { Page } from "@/components/Page"
import { SectionLayout } from "@/components/Sections"
import type { Session } from "@/lib/api"
import { adminSections, resolveSection } from "@/lib/sections"
import { Domains } from "@/pages/admin/Domains"
import { FilesSettings } from "@/pages/admin/FilesSettings"
import { Imports } from "@/pages/admin/Imports"
import { Invites } from "@/pages/admin/Invites"
import { RateLimit } from "@/pages/admin/RateLimit"
import { ServerActions } from "@/pages/admin/ServerActions"
import { Users } from "@/pages/admin/Users"

export function Admin({ session }: { session: Session }) {
  const { section } = useParams()
  const { slug, redirect } = resolveSection(adminSections, section)
  if (redirect) return <Navigate to={`/admin/${slug}`} replace />

  return (
    <Page title="Admin" description="Settings for the whole server." width="wide">
      <SectionLayout base="/admin" sections={adminSections}>
        {slug === "users" ? <Users session={session} /> : null}
        {slug === "invites" ? <Invites /> : null}
        {slug === "files" ? <FilesSettings /> : null}
        {slug === "domains" ? <Domains /> : null}
        {slug === "rate-limit" ? <RateLimit /> : null}
        {slug === "actions" ? <ServerActions /> : null}
        {slug === "imports" ? <Imports /> : null}
      </SectionLayout>
    </Page>
  )
}

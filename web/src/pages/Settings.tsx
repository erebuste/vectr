import { Navigate, useParams } from "react-router"
import { Page } from "@/components/Page"
import { SectionLayout } from "@/components/Sections"
import { resolveSection, settingsSections } from "@/lib/sections"
import { Password } from "@/pages/settings/Password"
import { UploadDefaults } from "@/pages/settings/UploadDefaults"

export function Settings() {
  const { section } = useParams()
  const { slug, redirect } = resolveSection(settingsSections, section)
  if (redirect) return <Navigate to={`/settings/${slug}`} replace />

  return (
    <Page title="Settings" description="Your password and upload defaults." width="wide">
      <SectionLayout base="/settings" sections={settingsSections}>
        {slug === "password" ? <Password /> : null}
        {slug === "upload-defaults" ? <UploadDefaults /> : null}
      </SectionLayout>
    </Page>
  )
}

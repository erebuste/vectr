import { useEffect, useState } from "react"
import { BrowserRouter, Navigate, Route, Routes, useOutletContext } from "react-router"
import { Layout } from "@/components/Layout"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { api, type Session } from "@/lib/api"
import { Files } from "@/pages/Files"
import { Login } from "@/pages/Login"
import { Register } from "@/pages/Register"

function Placeholder({ title }: { title: string }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>This page is not built yet.</CardDescription>
      </CardHeader>
    </Card>
  )
}

function AdminPage() {
  const session = useOutletContext<Session>()
  if (session.role !== "admin") return <Navigate to="/files" replace />
  return <Placeholder title="Admin" />
}

function RequireAuth() {
  const [session, setSession] = useState<Session | null>(null)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    let gone = false
    api<Session>("GET", "/api/me")
      .then((me) => {
        if (!gone) setSession(me)
      })
      .catch(() => {
        if (!gone) setSession(null)
      })
      .finally(() => {
        if (!gone) setReady(true)
      })
    return () => {
      gone = true
    }
  }, [])

  if (!ready) return null
  if (session === null) return <Navigate to="/login" replace />
  return <Layout session={session} />
}

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/register" element={<Register />} />
        <Route element={<RequireAuth />}>
          <Route index element={<Navigate to="/files" replace />} />
          <Route path="/files" element={<Files />} />
          <Route path="/upload" element={<Placeholder title="Upload" />} />
          <Route path="/stats" element={<Placeholder title="Stats" />} />
          <Route path="/settings" element={<Placeholder title="Settings" />} />
          <Route path="/admin" element={<AdminPage />} />
        </Route>
        <Route path="*" element={<Navigate to="/files" replace />} />
      </Routes>
    </BrowserRouter>
  )
}

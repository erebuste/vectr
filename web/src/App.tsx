import { useEffect, useState } from "react"
import { createBrowserRouter, Navigate, RouterProvider, useOutletContext } from "react-router"
import { Layout } from "@/components/Layout"
import { api, type Session } from "@/lib/api"
import { adminRedirect } from "@/lib/sections"
import { Admin } from "@/pages/Admin"
import { Files } from "@/pages/Files"
import { Login } from "@/pages/Login"
import { Register } from "@/pages/Register"
import { Exports } from "@/pages/Exports"
import { Settings } from "@/pages/Settings"
import { Stats } from "@/pages/Stats"
import { Upload } from "@/pages/Upload"
import { Uploaders } from "@/pages/Uploaders"

function AdminPage() {
  const session = useOutletContext<Session>()
  const away = adminRedirect(session.role)
  if (away !== null) return <Navigate to={away} replace />
  return <Admin session={session} />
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

  if (!ready) return <Layout session={null} />
  if (session === null) return <Navigate to="/login" replace />
  return <Layout session={session} />
}

const router = createBrowserRouter([
  { path: "/login", element: <Login /> },
  { path: "/register", element: <Register /> },
  {
    element: <RequireAuth />,
    children: [
      { index: true, element: <Navigate to="/files" replace /> },
      { path: "/files", element: <Files /> },
      { path: "/upload", element: <Upload /> },
      { path: "/uploaders", element: <Uploaders /> },
      { path: "/exports", element: <Exports /> },
      { path: "/stats", element: <Stats /> },
      { path: "/settings/:section?", element: <Settings /> },
      { path: "/admin/:section?", element: <AdminPage /> },
    ],
  },
  { path: "*", element: <Navigate to="/files" replace /> },
])

export default function App() {
  return <RouterProvider router={router} />
}

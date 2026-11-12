import { useState } from "react"
import { NavLink, Outlet, useNavigate } from "react-router"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"
import { api, type Session } from "@/lib/api"

const entries = [
  { to: "/files", label: "Files" },
  { to: "/upload", label: "Upload" },
  { to: "/uploaders", label: "Uploaders" },
  { to: "/exports", label: "Exports" },
  { to: "/stats", label: "Stats" },
  { to: "/settings", label: "Settings" },
] as const

export function Layout({ session }: { session: Session }) {
  const navigate = useNavigate()
  const [pending, setPending] = useState(false)
  const items = session.role === "admin" ? [...entries, { to: "/admin", label: "Admin" }] : [...entries]

  async function signOut() {
    setPending(true)
    try {
      await api("POST", "/api/logout")
      navigate("/login")
    } catch {
      // A 401 already sends the browser to /login.
    } finally {
      setPending(false)
    }
  }

  return (
    <div className="flex min-h-svh">
      <aside className="flex w-56 shrink-0 flex-col gap-3 border-e bg-sidebar p-3 text-sidebar-foreground">
        <p className="px-2.5 py-1 font-medium">Vectr</p>
        <nav className="flex flex-col gap-1">
          {items.map((item) => (
            <Button
              key={item.to}
              variant="ghost"
              className="w-full justify-start aria-[current=page]:bg-muted"
              nativeButton={false}
              render={<NavLink to={item.to} />}
            >
              {item.label}
            </Button>
          ))}
        </nav>
        <div className="mt-auto flex flex-col gap-3">
          <Separator />
          <p className="px-2.5">{session.username}</p>
          <Button variant="outline" onClick={signOut} disabled={pending}>
            Sign out
          </Button>
        </div>
      </aside>
      <main className="min-w-0 flex-1 p-6">
        <Outlet context={session} />
      </main>
    </div>
  )
}

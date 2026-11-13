import { useEffect, useState } from "react"
import { NavLink, Outlet, useLocation } from "react-router"
import {
  ChevronsUpDownIcon,
  FilesIcon,
  KeyRoundIcon,
  LogOutIcon,
  PackageIcon,
  SettingsIcon,
  ShieldIcon,
  UploadIcon,
  BarChart3Icon,
  type LucideIcon,
} from "lucide-react"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  useSidebar,
} from "@/components/ui/sidebar"
import { Skeleton } from "@/components/ui/skeleton"
import { TooltipProvider } from "@/components/ui/tooltip"
import { skipUnloadPrompt } from "@/components/SaveBar"
import { api, type Session } from "@/lib/api"

type Entry = { to: string; label: string; icon: LucideIcon }

const main: Entry[] = [
  { to: "/files", label: "Files", icon: FilesIcon },
  { to: "/upload", label: "Upload", icon: UploadIcon },
  { to: "/uploaders", label: "Uploaders", icon: KeyRoundIcon },
  { to: "/exports", label: "Exports", icon: PackageIcon },
  { to: "/stats", label: "Stats", icon: BarChart3Icon },
]

function NavGroup({ label, items }: { label?: string; items: Entry[] }) {
  const { pathname } = useLocation()
  return (
    <SidebarGroup>
      {label ? <SidebarGroupLabel>{label}</SidebarGroupLabel> : null}
      <SidebarGroupContent>
        <SidebarMenu>
          {items.map((item) => (
            <SidebarMenuItem key={item.to}>
              <SidebarMenuButton
                tooltip={item.label}
                isActive={pathname === item.to || pathname.startsWith(`${item.to}/`)}
                render={<NavLink to={item.to} />}
              >
                <item.icon />
                <span>{item.label}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          ))}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}

// The mobile drawer covers the page, so close it once a navigation lands.
function CloseOnNavigate() {
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  useEffect(() => {
    setOpenMobile(false)
  }, [pathname, setOpenMobile])
  return null
}

function sidebarOpenDefault() {
  return !/(?:^|;\s*)sidebar_state=false/.test(document.cookie)
}

// session is null while it loads: the shell renders with a skeleton instead of a blank screen.
export function Layout({ session }: { session: Session | null }) {
  const [pending, setPending] = useState(false)
  const account: Entry[] = [{ to: "/settings", label: "Settings", icon: SettingsIcon }]
  if (session?.role === "admin") account.push({ to: "/admin", label: "Admin", icon: ShieldIcon })

  async function signOut() {
    setPending(true)
    try {
      await api("POST", "/api/logout")
      // A full page load, not navigate(): the session is gone, so the leave guard must not be able to keep
      // the user on a form (Stay), and unsaved edits are moot.
      skipUnloadPrompt()
      window.location.assign("/login")
    } catch {
      // A 401 already sends the browser to /login.
    } finally {
      setPending(false)
    }
  }

  return (
    <TooltipProvider>
      <SidebarProvider defaultOpen={sidebarOpenDefault()}>
        <CloseOnNavigate />
        <Sidebar collapsible="icon">
          <SidebarHeader>
            <div className="flex h-8 items-center gap-2 px-2">
              <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground">
                V
              </span>
              <span className="truncate font-semibold tracking-tight group-data-[collapsible=icon]:hidden">
                Vectr
              </span>
            </div>
          </SidebarHeader>
          <SidebarContent>
            <nav aria-label="Main">
              <NavGroup items={main} />
              <NavGroup label="Account" items={account} />
            </nav>
          </SidebarContent>
          <SidebarFooter>
            {session ? (
              <SidebarMenu>
                <SidebarMenuItem>
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={<SidebarMenuButton size="lg" tooltip={session.username} />}
                    >
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-sidebar-accent text-sm font-medium uppercase">
                        {session.username.slice(0, 1)}
                      </span>
                      <span className="flex-1 truncate text-sm font-medium">{session.username}</span>
                      <ChevronsUpDownIcon className="ml-auto size-4 text-muted-foreground" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent side="top" align="start" className="min-w-48">
                      <DropdownMenuGroup>
                        <DropdownMenuItem render={<NavLink to="/settings" />}>
                          <SettingsIcon />
                          Settings
                        </DropdownMenuItem>
                      </DropdownMenuGroup>
                      <DropdownMenuSeparator />
                      <DropdownMenuGroup>
                        <DropdownMenuItem disabled={pending} onClick={() => void signOut()}>
                          <LogOutIcon />
                          Sign out
                        </DropdownMenuItem>
                      </DropdownMenuGroup>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </SidebarMenuItem>
              </SidebarMenu>
            ) : (
              <Skeleton className="h-12 w-full" />
            )}
          </SidebarFooter>
          <SidebarRail aria-hidden />
        </Sidebar>
        <SidebarInset className="min-w-0">
          {session ? (
            <Outlet context={session} />
          ) : (
            <div className="flex flex-col gap-4 p-6">
              <Skeleton className="h-8 w-48" />
              <Skeleton className="h-40 w-full" />
            </div>
          )}
        </SidebarInset>
      </SidebarProvider>
    </TooltipProvider>
  )
}

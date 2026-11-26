import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { LogOutIcon, PanelLeftCloseIcon, PanelLeftOpenIcon, SearchIcon } from 'lucide-react'
import { BrandMark } from '@/components/brand-mark'
import { MobileNavigation } from '@/components/mobile-navigation'
import { BackendStatusBanner } from '@/components/backend-status'
import { CommandPalette, ShortcutHint } from '@/components/command-palette'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page'
import { TabLinks } from '@/components/ui/tabs'
import { cn } from 'cn'
import { allowedItem, canAccess, downloadRoutes, libraryRoutes, navGroups, routes, settingsGroups, type NavItem, type Route } from '@/lib/navigation'
import { useAuth } from '@/lib/auth-context'

export type NavBadge = { count: number; tone: 'signal' | 'destructive'; label: string }

const collapsedStorageKey = 'constellarr:sidebar-collapsed'

function readCollapsed() {
  try {
    return window.localStorage.getItem(collapsedStorageKey) === '1'
  } catch {
    return false
  }
}

function NavLink({ item, href, route, collapsed, badge }: { item: NavItem; href: string; route: Route; collapsed: boolean; badge?: NavBadge }) {
  const active = item.routes.includes(route)
  const Icon = item.icon
  const tone = badge?.tone === 'destructive' ? 'text-destructive' : 'text-signal'
  return (
    <a
      href={href}
      aria-current={active ? 'page' : undefined}
      className={cn(
        'group/nav relative flex h-8 items-center gap-3 rounded-md px-2.5 text-[13.5px] font-medium outline-none transition-colors duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring',
        collapsed && 'justify-center px-0',
        active ? 'bg-foreground/[0.08] text-foreground' : 'text-muted-foreground hover:bg-foreground/[0.04] hover:text-foreground active:bg-foreground/[0.07]',
      )}
    >
      <Icon aria-hidden="true" className="size-4 shrink-0" />
      <span className={cn('truncate', collapsed && 'sr-only')}>{item.label}</span>
      {badge && badge.count > 0 && (
        <>
          {collapsed ? (
            <span aria-hidden="true" className={cn('absolute top-1.5 right-2 size-1.5 rounded-full bg-current', tone)} />
          ) : (
            <span aria-hidden="true" className={cn('figures ml-auto text-xs', tone)}>{badge.count}</span>
          )}
          <span className="sr-only">{`, ${badge.label}`}</span>
        </>
      )}
      {collapsed && (
        <span aria-hidden="true" className="pointer-events-none absolute left-full z-50 ml-3 rounded-md border border-border bg-popover px-2 py-1 text-xs whitespace-nowrap text-foreground opacity-0 shadow-overlay transition-opacity duration-150 group-hover/nav:opacity-100 group-focus-visible/nav:opacity-100">
          {item.label}
        </span>
      )}
    </a>
  )
}

function Sidebar({ route, badges, collapsed, onToggle, onSearch }: {
  route: Route
  badges: Record<string, NavBadge>
  collapsed: boolean
  onToggle: () => void
  onSearch: () => void
}) {
  const { can, user, logout } = useAuth()
  const groups = navGroups
    .map((group) => ({ ...group, items: group.items.map((item) => allowedItem(item, can)).filter((item) => item !== null) }))
    .filter((group) => group.items.length > 0)
  const ToggleIcon = collapsed ? PanelLeftOpenIcon : PanelLeftCloseIcon
  return (
    <aside className={cn('fixed inset-y-0 left-0 z-40 hidden flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-200 ease-out lg:flex', collapsed ? 'w-[60px]' : 'w-[232px]')}>
      <a href="#overview" aria-label="Constellarr home" className={cn('flex h-14 shrink-0 items-center gap-2.5 px-5 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset', collapsed && 'justify-center px-0')}>
        <BrandMark className="size-[18px] shrink-0 text-foreground" />
        {!collapsed && <span className="text-[15px] font-semibold tracking-[-0.015em]">Constellarr</span>}
      </a>
      <div className={cn('px-3 pb-2', collapsed && 'px-2.5')}>
        <button
          type="button"
          onClick={onSearch}
          aria-label="Search"
          aria-keyshortcuts="Meta+K Control+K"
          className={cn(
            'flex h-8 w-full items-center gap-2.5 rounded-md border border-border px-2.5 text-[13px] text-muted-foreground outline-none transition-colors duration-150 hover:border-border-strong hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.04]',
            collapsed && 'justify-center px-0',
          )}
        >
          <SearchIcon aria-hidden="true" className="size-4 shrink-0" />
          {!collapsed && (
            <>
              <span className="flex-1 text-left">Search</span>
              <ShortcutHint />
            </>
          )}
        </button>
      </div>
      <nav aria-label="Primary" className={cn('flex min-h-0 flex-1 flex-col px-3 pt-2 pb-3', collapsed ? 'px-2.5' : 'overflow-y-auto')}>
        {groups.map((group) => (
          <div key={group.label} className={cn(group.label === 'Settings' ? 'mt-auto pt-4' : 'not-first:mt-5', collapsed && group.label !== 'Settings' && 'not-first:mt-3 not-first:border-t not-first:border-sidebar-border not-first:pt-3')}>
            {group.label && group.label !== 'Settings' && !collapsed && <p className="eyebrow px-2.5 pb-1">{group.label}</p>}
            <ul className="flex flex-col gap-px">
              {group.items.map((item) => (
                <li key={item.id}>
                  <NavLink item={item} href={item.href} route={route} collapsed={collapsed} badge={badges[item.id]} />
                </li>
              ))}
            </ul>
          </div>
        ))}
      </nav>
      <div className={cn('flex items-center gap-2 border-t border-sidebar-border px-3 py-3', collapsed && 'flex-col px-2.5')}>
        <span aria-hidden="true" className="grid size-7 shrink-0 place-items-center rounded-full bg-foreground/[0.08] text-[11px] font-semibold">
          {(user?.name ?? '?').slice(0, 1).toUpperCase()}
        </span>
        {!collapsed && <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{user?.name}</span>}
        <Button variant="ghost" size="icon-sm" aria-label={`Sign out ${user?.name ?? ''}`.trim()} title="Sign out" onClick={() => void logout().catch(() => {})}>
          <LogOutIcon />
        </Button>
        <Button variant="ghost" size="icon-sm" aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} onClick={onToggle}>
          <ToggleIcon />
        </Button>
      </div>
    </aside>
  )
}

// Download pages share a title and the Usenet / Torrents switcher.
export function DownloadsFrame({ route, children }: { route: Route; children: ReactNode }) {
  const { can } = useAuth()
  const tabs = downloadRoutes.filter((item) => canAccess(item, can))
  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Downloads" />
      {tabs.length > 1 && <TabLinks label="Download engines" items={tabs.map((item) => ({ href: `#${item}`, label: routes[item].label, active: item === route }))} />}
      {children}
    </div>
  )
}

// Settings pages share a grouped side navigation on desktop and a scrolling tab row on phones.
export function SettingsFrame({ route, children }: { route: Route; children: ReactNode }) {
  const { can } = useAuth()
  const navRef = useRef<HTMLElement>(null)
  const groups = settingsGroups.map((group) => ({ ...group, routes: group.routes.filter((item) => canAccess(item, can)) })).filter((group) => group.routes.length > 0)
  useEffect(() => {
    navRef.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [route])
  return (
    <div className="grid gap-6 lg:grid-cols-[180px_minmax(0,1fr)] lg:gap-12">
      <nav ref={navRef} aria-label="Settings" className="scrollbar-none -mx-4 flex min-w-0 gap-5 overflow-x-auto border-b border-border px-4 sm:-mx-6 sm:px-6 lg:sticky lg:top-8 lg:mx-0 lg:flex-col lg:gap-5 lg:self-start lg:overflow-visible lg:border-0 lg:px-0">
        {groups.map((group) => (
          <div key={group.label} className="contents lg:block">
            <p className="eyebrow hidden px-2.5 pb-1 lg:block">{group.label}</p>
            <ul className="contents lg:flex lg:flex-col lg:gap-px">
              {group.routes.map((item) => {
                const active = item === route
                return (
                  <li key={item} className="shrink-0">
                    <a
                      href={`#${item}`}
                      aria-current={active ? 'page' : undefined}
                      className={cn(
                        'relative flex h-11 items-center text-[13.5px] font-medium whitespace-nowrap outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-ring lg:h-8 lg:rounded-md lg:px-2.5',
                        active ? 'text-foreground lg:bg-foreground/[0.08]' : 'text-muted-foreground hover:text-foreground lg:hover:bg-foreground/[0.04]',
                      )}
                    >
                      {routes[item].label}
                      <span aria-hidden="true" className={cn('absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-foreground lg:hidden', !active && 'hidden')} />
                    </a>
                  </li>
                )
              })}
            </ul>
          </div>
        ))}
      </nav>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

export function AppShell({ route, badges, children }: { route: Route; badges: Record<string, NavBadge>; children: ReactNode }) {
  const { can } = useAuth()
  const [searchOpen, setSearchOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const [lastLibrary, setLastLibrary] = useState<Route>('movies')
  const mainRef = useRef<HTMLElement>(null)
  const previousRoute = useRef(route)
  if (libraryRoutes.includes(route) && route !== lastLibrary) setLastLibrary(route)
  const libraryTabs = libraryRoutes.filter((item) => canAccess(item, can))

  useEffect(() => {
    try {
      window.localStorage.setItem(collapsedStorageKey, collapsed ? '1' : '0')
    } catch {
      // Storage can be unavailable in private modes; collapsing still works for the session.
    }
  }, [collapsed])

  useEffect(() => {
    document.title = route === 'overview' ? 'Constellarr' : `${routes[route].label} · Constellarr`
  }, [route])

  // Comparing with the previous route keeps the initial mount (and StrictMode's re-run) from stealing focus.
  useEffect(() => {
    if (previousRoute.current === route) return
    previousRoute.current = route
    mainRef.current?.focus({ preventScroll: true })
    window.scrollTo({ top: 0 })
  }, [route])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setSearchOpen((open) => !open)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  return (
    <div className="min-h-svh">
      <Sidebar route={route} badges={badges} collapsed={collapsed} onToggle={() => setCollapsed((current) => !current)} onSearch={() => setSearchOpen(true)} />
      <div className={cn('flex min-h-svh flex-col transition-[padding] duration-200 ease-out', collapsed ? 'lg:pl-[60px]' : 'lg:pl-[232px]')}>
        <header className="flex h-13 shrink-0 items-center justify-between pr-1.5 pl-4 sm:pl-6 lg:hidden">
          <a href="#overview" aria-label="Constellarr home" className="-ml-1 flex items-center gap-2 rounded-md px-1 py-1.5 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <BrandMark className="size-[18px] text-foreground" />
            <span className="text-[15px] font-semibold tracking-[-0.015em]">Constellarr</span>
          </a>
          <Button variant="ghost" size="icon" aria-label="Search" onClick={() => setSearchOpen(true)}>
            <SearchIcon />
          </Button>
        </header>
        <main
          id="main-content"
          ref={mainRef}
          tabIndex={-1}
          onInvalidCapture={(event) => {
            let section = (event.target as HTMLElement).closest('details')
            while (section) {
              section.open = true
              section = section.parentElement?.closest('details') ?? null
            }
          }}
          className="flex-1 px-4 pt-2 pb-[calc(64px+env(safe-area-inset-bottom)+2rem)] outline-none sm:px-6 lg:px-10 lg:pt-10 lg:pb-16 xl:px-14"
        >
          <div className="mx-auto w-full max-w-[1360px]">
            <BackendStatusBanner />
            {libraryRoutes.includes(route) && libraryTabs.length > 1 && (
              <TabLinks label="Library" className="-mx-4 mb-5 px-4 sm:-mx-6 sm:px-6 lg:hidden" items={libraryTabs.map((item) => ({ href: `#${item}`, label: routes[item].label, active: item === route }))} />
            )}
            {children}
          </div>
        </main>
        <MobileNavigation route={route} badges={badges} libraryRoute={lastLibrary} />
      </div>
      <CommandPalette open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
  )
}

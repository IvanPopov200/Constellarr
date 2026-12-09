import { useEffect, useRef, useState } from 'react'
import type { FocusEvent, MouseEvent, ReactNode } from 'react'
import { ChevronsUpDownIcon, LogOutIcon, PanelLeftCloseIcon, PanelLeftOpenIcon, SearchIcon } from 'lucide-react'
import { BrandMark } from '@/components/brand-mark'
import { MobileNavigation } from '@/components/mobile-navigation'
import { BackendStatusBanner } from '@/components/backend-status'
import { CommandPalette, ShortcutHint } from '@/components/command-palette'
import { Avatar } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Menu, MenuItem, MenuLabel } from '@/components/ui/menu'
import { PageHeader } from '@/components/ui/page'
import { TabLinks } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { cn } from 'cn'
import { errorMessage } from '@/lib/api'
import { allowedItem, badgeLabel, canAccess, downloadRoutes, libraryRoutes, navGroups, routes, settingsGroups, type NavBadge, type NavItem, type Route } from '@/lib/navigation'
import { useAuth } from '@/lib/auth-context'

const collapsedStorageKey = 'constellarr:sidebar-collapsed'

function readCollapsed() {
  try {
    return window.localStorage.getItem(collapsedStorageKey) === '1'
  } catch {
    return false
  }
}

type Hint = { label: string; top: number } | null

function NavLink({ item, href, route, collapsed, badge, onHint }: { item: NavItem; href: string; route: Route | null; collapsed: boolean; badge?: NavBadge; onHint: (hint: Hint) => void }) {
  const active = route !== null && item.routes.includes(route)
  const Icon = item.icon
  const show = (event: MouseEvent<HTMLElement> | FocusEvent<HTMLElement>) => {
    if (item.id === 'explore') void import('@/components/explore-page')
    const box = event.currentTarget.getBoundingClientRect()
    if (collapsed) onHint({ label: item.label, top: box.top + box.height / 2 })
  }
  const shown = badge && (badge.active > 0 || badge.failed > 0 || badge.note)
  return (
    <a
      href={href}
      aria-current={active ? 'page' : undefined}
      onMouseEnter={show}
      onFocus={show}
      onMouseLeave={() => onHint(null)}
      onBlur={() => onHint(null)}
      className={cn(
        'relative flex h-8 items-center gap-3 rounded-md px-2.5 text-[13.5px] font-medium outline-none transition-colors duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring',
        collapsed && 'justify-center px-0',
        active ? 'bg-foreground/[0.08] text-foreground' : 'text-muted-foreground hover:bg-foreground/[0.04] hover:text-foreground active:bg-foreground/[0.07]',
      )}
    >
      <Icon aria-hidden="true" className="size-4 shrink-0" />
      <span className={cn('truncate', collapsed && 'sr-only')}>{item.label}</span>
      {shown && (
        <>
          {collapsed ? (
            <span aria-hidden="true" className={cn('absolute top-1.5 right-2 size-1.5 rounded-full', badge.failed ? 'bg-destructive' : badge.active ? 'bg-signal' : 'bg-info')} />
          ) : (
            <span aria-hidden="true" className="figures ml-auto flex items-center gap-2 text-xs">
              {badge.active > 0 && <span className="text-signal">{badge.active}</span>}
              {badge.failed > 0 && (
                <span className="flex items-center gap-1 text-destructive">
                  <span className="size-1.5 rounded-full bg-current" />
                  {badge.failed}
                </span>
              )}
              {badge.note && !badge.active && !badge.failed && <span className="size-1.5 rounded-full bg-info" />}
            </span>
          )}
          <span className="sr-only">{`, ${badgeLabel(badge)}`}</span>
        </>
      )}
    </a>
  )
}

function AccountMenu({ collapsed }: { collapsed: boolean }) {
  const { user, logout } = useAuth()
  return (
    <Menu
      side="top"
      align="start"
      trigger={
        <button
          type="button"
          aria-label={collapsed ? `Account: ${user?.name ?? ''}` : undefined}
          className={cn(
            'flex h-10 w-full items-center gap-2.5 rounded-md px-1.5 text-left outline-none transition-colors duration-150 hover:bg-foreground/[0.04] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.07] data-[state=open]:bg-foreground/[0.07]',
            collapsed && 'justify-center px-0',
          )}
        >
          <Avatar name={user?.name ?? ''} className="w-7" />
          {!collapsed && (
            <>
              <span className="min-w-0 flex-1 truncate text-[13px] font-medium"><span className="sr-only">Account: </span>{user?.name}</span>
              <ChevronsUpDownIcon aria-hidden="true" className="size-3.5 shrink-0 text-faint-foreground" />
            </>
          )}
        </button>
      }
    >
      <MenuLabel>Signed in as {user?.name}</MenuLabel>
      <MenuItem onSelect={() => void logout().catch((cause) => toast(`Couldn’t sign out: ${errorMessage(cause)}`, { tone: 'error' }))}>
        <LogOutIcon aria-hidden="true" />
        Sign out
      </MenuItem>
    </Menu>
  )
}

function Sidebar({ route, badges, collapsed, onToggle, onSearch }: {
  route: Route | null
  badges: Record<string, NavBadge>
  collapsed: boolean
  onToggle: () => void
  onSearch: () => void
}) {
  const { can } = useAuth()
  const [hint, setHint] = useState<Hint>(null)
  const groups = navGroups
    .map((group) => ({ ...group, items: group.items.map((item) => allowedItem(item, can)).filter((item) => item !== null) }))
    .filter((group) => group.items.length > 0)
  const ToggleIcon = collapsed ? PanelLeftOpenIcon : PanelLeftCloseIcon
  const toggle = (
    <Button variant="ghost" size="icon-sm" className="text-muted-foreground" aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} onClick={onToggle}>
      <ToggleIcon />
    </Button>
  )
  return (
    <aside className={cn('fixed inset-y-0 left-0 z-40 hidden flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-200 ease-out motion-reduce:transition-none lg:flex', collapsed ? 'w-[60px]' : 'w-[232px]')}>
      {collapsed ? (
        <div className="flex h-14 shrink-0 items-center justify-center">{toggle}</div>
      ) : (
        <div className="flex h-14 shrink-0 items-center justify-between pr-3 pl-5">
          <a href="#overview" aria-label="Constellarr home" className="-ml-1 flex items-center gap-2.5 rounded-md px-1 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <BrandMark className="size-[18px] shrink-0 text-foreground" />
            <span className="text-[15px] font-semibold tracking-[-0.015em]">Constellarr</span>
          </a>
          {toggle}
        </div>
      )}
      <div className={cn('px-3 pb-2', collapsed && 'px-2.5')}>
        <button
          type="button"
          onClick={onSearch}
          aria-label={collapsed ? 'Search' : undefined}
          aria-keyshortcuts="Meta+K Control+K"
          onMouseEnter={(event) => collapsed && setHint({ label: 'Search', top: event.currentTarget.getBoundingClientRect().top + 16 })}
          onMouseLeave={() => setHint(null)}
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
      <nav aria-label="Primary" onScroll={() => setHint(null)} className={cn('scrollbar-none flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2 pb-3', collapsed && 'px-2.5')}>
        {groups.map((group) => (
          <div key={group.label} className={cn(group.label === 'Settings' ? 'mt-auto pt-4' : 'not-first:mt-5', collapsed && group.label !== 'Settings' && 'not-first:mt-3 not-first:border-t not-first:border-sidebar-border not-first:pt-3')}>
            {group.label && group.label !== 'Settings' && !collapsed && <p className="eyebrow px-2.5 pb-1">{group.label}</p>}
            <ul className="flex flex-col gap-px">
              {group.items.map((item) => (
                <li key={item.id}>
                  <NavLink item={item} href={item.href} route={route} collapsed={collapsed} badge={badges[item.id]} onHint={setHint} />
                </li>
              ))}
            </ul>
          </div>
        ))}
      </nav>
      <div className={cn('border-t border-sidebar-border p-2', collapsed && 'px-2.5')}>
        <AccountMenu collapsed={collapsed} />
      </div>
      {/* Fixed so the label escapes the scrolling nav instead of being clipped by it. */}
      {collapsed && hint && (
        <span aria-hidden="true" style={{ top: hint.top }} className="pointer-events-none fixed left-[68px] z-50 -translate-y-1/2 rounded-md border border-border bg-popover px-2 py-1 text-xs whitespace-nowrap text-foreground shadow-overlay animate-in fade-in-0 duration-150 motion-reduce:animate-none">
          {hint.label}
        </span>
      )}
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
export function SettingsFrame({ route, notes, children }: { route: Route; notes?: Partial<Record<Route, string>>; children: ReactNode }) {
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
                      href={item === 'system' && notes?.system ? '#system?tab=updates' : `#${item}`}
                      aria-current={active ? 'page' : undefined}
                      className={cn(
                        'relative flex h-11 items-center text-[13.5px] font-medium whitespace-nowrap outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-ring lg:h-8 lg:rounded-md lg:px-2.5',
                        active ? 'text-foreground lg:bg-foreground/[0.08]' : 'text-muted-foreground hover:text-foreground lg:hover:bg-foreground/[0.04]',
                      )}
                    >
                      {routes[item].label}
                      {notes?.[item] && (
                        <>
                          <span aria-hidden="true" className="ml-1.5 size-1.5 rounded-full bg-info" />
                          <span className="sr-only">{`, ${notes[item]}`}</span>
                        </>
                      )}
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

// Compact Movies / TV shows / Music switcher that sits in the phone header on library pages.
function LibrarySwitcher({ route, items }: { route: Route; items: Route[] }) {
  return (
    <nav aria-label="Library" className="inline-flex items-center gap-0.5 rounded-lg bg-foreground/[0.06] p-0.5">
      {items.map((item) => (
        <a
          key={item}
          href={`#${item}`}
          aria-current={item === route ? 'page' : undefined}
          className={cn(
            'inline-flex h-9 items-center rounded-md px-3 text-[13px] font-medium whitespace-nowrap outline-none transition-[background-color,color] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring active:opacity-70',
            item === route ? 'bg-foreground/[0.14] text-foreground shadow-[0_1px_2px_rgb(0_0_0/40%)]' : 'text-muted-foreground hover:text-foreground',
          )}
        >
          {routes[item].label}
        </a>
      ))}
    </nav>
  )
}

// A null route means the hash matched no page: nothing in the navigation is current.
export function AppShell({ route, badges, children }: { route: Route | null; badges: Record<string, NavBadge>; children: ReactNode }) {
  const { can } = useAuth()
  const [searchOpen, setSearchOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const [lastLibrary, setLastLibrary] = useState<Route>('movies')
  const mainRef = useRef<HTMLElement>(null)
  const previousRoute = useRef(route)
  const onLibrary = route !== null && libraryRoutes.includes(route)
  if (onLibrary && route !== lastLibrary) setLastLibrary(route)
  const libraryTabs = libraryRoutes.filter((item) => canAccess(item, can))

  useEffect(() => {
    try {
      window.localStorage.setItem(collapsedStorageKey, collapsed ? '1' : '0')
    } catch {
      // Storage can be unavailable in private modes; collapsing still works for the session.
    }
  }, [collapsed])

  useEffect(() => {
    document.title = route === 'overview' ? 'Constellarr' : `${route ? routes[route].label : 'Page not found'} · Constellarr`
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
      <div className={cn('flex min-h-svh flex-col transition-[padding] duration-200 ease-out motion-reduce:transition-none', collapsed ? 'lg:pl-[60px]' : 'lg:pl-[232px]')}>
        {/* Phones get the page's large title alone; this row carries only the library switcher and search. */}
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 pt-1 pr-1.5 pl-4 sm:pl-6 lg:hidden">
          {onLibrary && libraryTabs.length > 1 && <LibrarySwitcher route={route} items={libraryTabs} />}
          <Button variant="ghost" size="icon" className="ml-auto size-11" aria-label="Search" onClick={() => setSearchOpen(true)}>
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
          {/* Home, Explore, library grids, and title pages use the full width; other pages keep a readable measure. */}
          <div className={cn('mx-auto w-full', !onLibrary && route !== 'overview' && route !== 'explore' && 'max-w-[1360px]')}>
            <BackendStatusBanner />
            {children}
          </div>
        </main>
        <MobileNavigation route={route} badges={badges} libraryRoute={lastLibrary} />
      </div>
      <CommandPalette open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
  )
}

import { useEffect, useRef, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { Dialog } from 'radix-ui'
import {
  ChevronRightIcon,
  DownloadIcon,
  LogOutIcon,
  MenuIcon,
  PanelLeftCloseIcon,
  PanelLeftIcon,
  SearchIcon,
  SettingsIcon,
  XIcon,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { BrandMark } from '@/components/brand-mark'
import { MobileNavigation } from '@/components/mobile-navigation'
import { BackendStatusChip } from '@/components/backend-status'
import { CommandPalette } from '@/components/command-palette'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page'
import { cn } from 'cn'
import {
  canAccess,
  downloadRoutes,
  routeLabels,
  routeSection,
  settingsGroups,
  type Route,
  type Section,
} from '@/lib/navigation'
import { routeIcons } from '@/lib/route-icons'
import { useAuth } from '@/lib/auth-context'

type NavItem = { key: string; label: string; href: string; icon: LucideIcon; hue: Section; routes: Route[]; badge?: number }

const sectionLabels: Record<Section, string> = {
  home: 'Home',
  movies: 'Library',
  tv: 'Library',
  music: 'Library',
  subtitles: 'Library',
  discover: 'Discover',
  downloads: 'Activity',
  system: 'Settings',
}

const hueVars: Record<Section, string> = {
  home: 'var(--primary)',
  movies: 'var(--hue-movies)',
  tv: 'var(--hue-tv)',
  music: 'var(--hue-music)',
  subtitles: 'var(--hue-subtitles)',
  discover: 'var(--hue-discover)',
  downloads: 'var(--hue-downloads)',
  system: 'var(--hue-system)',
}

const collapsedStorageKey = 'constellarr:sidebar-collapsed'

function readCollapsed() {
  try {
    return window.localStorage.getItem(collapsedStorageKey) === '1'
  } catch {
    return false
  }
}

function single(route: Route, extra: Partial<NavItem> = {}): NavItem {
  return { key: route, label: routeLabels[route], href: `#${route}`, icon: routeIcons[route], hue: routeSection[route], routes: [route], ...extra }
}

function useNavGroups(activeDownloads: number) {
  const { can } = useAuth()
  const allowed = (route: Route) => canAccess(route, can)
  const settingsRoutes = settingsGroups.flatMap((group) => group.routes).filter(allowed)
  const groups: { label?: string; items: NavItem[] }[] = [
    { items: [single('overview')] },
    { label: 'Library', items: (['movies', 'tv-shows', 'music', 'subtitles'] as Route[]).filter(allowed).map((route) => single(route)) },
    { label: 'Discover', items: (['requests', 'calendar', 'discover'] as Route[]).filter(allowed).map((route) => single(route)) },
    {
      label: 'Activity',
      items: downloadRoutes.some(allowed)
        ? [{ key: 'downloads', label: 'Downloads', href: '#usenet', icon: DownloadIcon, hue: 'downloads', routes: downloadRoutes, badge: activeDownloads }]
        : [],
    },
  ]
  const settings: NavItem | null = settingsRoutes.length
    ? { key: 'settings', label: 'Settings', href: `#${settingsRoutes[0]}`, icon: SettingsIcon, hue: 'system', routes: settingsRoutes }
    : null
  return { groups: groups.filter((group) => group.items.length > 0), settings }
}

function NavLink({ item, route, collapsed, onNavigate }: { item: NavItem; route: Route; collapsed: boolean; onNavigate?: () => void }) {
  const active = item.routes.includes(route)
  const Icon = item.icon
  const badge = item.badge ?? 0
  return (
    <a
      href={item.href}
      aria-current={active ? 'page' : undefined}
      title={collapsed ? item.label : undefined}
      onClick={onNavigate}
      style={{ '--item-hue': hueVars[item.hue] } as CSSProperties}
      className={cn(
        'group relative flex h-9 items-center gap-3 rounded-lg px-3 text-[13.5px] font-semibold transition-colors duration-150',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring/70',
        collapsed && 'justify-center px-0',
        active ? 'bg-white/[0.06] text-foreground' : 'text-sidebar-foreground hover:bg-white/[0.035] hover:text-foreground',
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          'absolute top-1/2 -left-3 h-5 w-[3px] -translate-y-1/2 rounded-r-full bg-[var(--item-hue)] shadow-[0_0_12px_var(--item-hue)] transition-opacity duration-200',
          active ? 'opacity-100' : 'opacity-0',
        )}
      />
      <Icon
        className={cn('size-[17px] shrink-0 transition-colors', active ? 'text-[var(--item-hue)]' : 'text-faint-foreground group-hover:text-[var(--item-hue)]')}
        aria-hidden="true"
      />
      <span className={cn('truncate', collapsed && 'sr-only')}>{item.label}</span>
      {badge > 0 &&
        (collapsed ? (
          <span aria-hidden="true" className="absolute top-1.5 right-2 size-1.5 rounded-full bg-primary" />
        ) : (
          <span aria-hidden="true" className="ml-auto flex items-center gap-1 rounded-full bg-primary/12 px-1.5 text-[11px] leading-[18px] font-semibold tabular-nums text-primary">
            <span className="size-1.5 animate-pulse rounded-full bg-primary motion-reduce:animate-none" />
            {badge}
          </span>
        ))}
      {badge > 0 && <span className="sr-only">{`, ${badge} active`}</span>}
    </a>
  )
}

function UserCard({ collapsed }: { collapsed: boolean }) {
  const { user, logout } = useAuth()
  const initials = (user?.name ?? '?').slice(0, 2).toUpperCase()
  return (
    <div className={cn('flex items-center gap-2.5 rounded-xl p-2', !collapsed && 'bg-white/[0.025] ring-1 ring-white/[0.05]', collapsed && 'flex-col')}>
      <a
        href="#users"
        title="My account"
        className="grid size-8 shrink-0 place-items-center rounded-[9px] bg-gradient-to-br from-primary/30 to-hue-tv/25 text-[11px] font-bold text-foreground ring-1 ring-white/10 focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none"
      >
        <span aria-hidden="true">{initials}</span>
        <span className="sr-only">My account</span>
      </a>
      {!collapsed && (
        <div className="min-w-0 flex-1 leading-tight">
          <p className="truncate text-[13px] font-semibold">{user?.name}</p>
          <p className="truncate text-[11px] text-muted-foreground">{user?.roles?.[0] ?? 'Signed in'}</p>
        </div>
      )}
      <Button variant="ghost" size="icon-sm" aria-label="Sign out" title="Sign out" onClick={() => void logout().catch(() => {})}>
        <LogOutIcon />
      </Button>
    </div>
  )
}

function SearchButton({ collapsed, onOpen }: { collapsed: boolean; onOpen: () => void }) {
  const mac = typeof navigator !== 'undefined' && /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent)
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label="Search and jump to"
      aria-keyshortcuts={mac ? 'Meta+K' : 'Control+K'}
      title={collapsed ? 'Search (⌘K)' : undefined}
      className={cn(
        'flex h-9 w-full items-center gap-2.5 rounded-lg border border-white/[0.07] bg-white/[0.03] px-3 text-[13px] text-muted-foreground transition-colors hover:border-white/12 hover:bg-white/[0.05] hover:text-foreground focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none',
        collapsed && 'justify-center px-0',
      )}
    >
      <SearchIcon aria-hidden="true" className="size-4 shrink-0" />
      {!collapsed && (
        <>
          <span className="flex-1 text-left">Search…</span>
          <kbd className="rounded border border-white/10 bg-white/[0.04] px-1.5 font-mono text-[10px] leading-4 text-faint-foreground">{mac ? '⌘K' : 'Ctrl K'}</kbd>
        </>
      )}
    </button>
  )
}

function Sidebar({
  route,
  activeDownloads,
  collapsed,
  onNavigate,
  onSearch,
}: {
  route: Route
  activeDownloads: number
  collapsed: boolean
  onNavigate?: () => void
  onSearch: () => void
}) {
  const { groups, settings } = useNavGroups(activeDownloads)
  return (
    <>
      <div className={cn('px-3 pt-3 pb-2', collapsed && 'px-2')}>
        <SearchButton collapsed={collapsed} onOpen={onSearch} />
      </div>
      <nav aria-label="Primary" className={cn('flex flex-1 flex-col gap-5 overflow-y-auto px-3 py-3', collapsed && 'px-2')}>
        {groups.map((group, index) => (
          <div key={group.label ?? index}>
            {group.label && (
              <p className={cn('eyebrow px-3 pb-1.5 text-[10.5px] text-faint-foreground!', collapsed && 'sr-only')}>{group.label}</p>
            )}
            <ul className="flex flex-col gap-0.5">
              {group.items.map((item) => (
                <li key={item.key}>
                  <NavLink item={item} route={route} collapsed={collapsed} onNavigate={onNavigate} />
                </li>
              ))}
            </ul>
          </div>
        ))}
        {settings && (
          <ul className="mt-auto flex flex-col gap-0.5 border-t border-sidebar-border pt-3">
            <li>
              <NavLink item={settings} route={route} collapsed={collapsed} onNavigate={onNavigate} />
            </li>
          </ul>
        )}
      </nav>
      <div className={cn('p-3', collapsed && 'p-2')}>
        <UserCard collapsed={collapsed} />
      </div>
    </>
  )
}

function Brand({ collapsed = false }: { collapsed?: boolean }) {
  return (
    <a href="#overview" className={cn('flex h-14 items-center gap-2.5 px-5 focus-visible:outline-none', collapsed && 'justify-center px-0')}>
      <span className="grid size-7 place-items-center rounded-lg bg-gradient-to-br from-primary/25 to-primary/5 ring-1 ring-primary/30">
        <BrandMark className="size-[18px] text-primary" />
      </span>
      {!collapsed && <span className="font-heading text-[15px] font-extrabold tracking-[-0.02em]">Constellarr</span>}
    </a>
  )
}

// Wraps download pages with a shared title and Usenet / Torrents switcher.
export function DownloadsFrame({ route, children }: { route: Route; children: ReactNode }) {
  const { can } = useAuth()
  const tabs = downloadRoutes.filter((item) => canAccess(item, can))
  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Activity"
        icon={DownloadIcon}
        title="Downloads"
        description="One place for everything Constellarr is fetching. Speed limits and schedules apply to both engines."
      />
      <nav aria-label="Download engines" className="flex w-fit items-center gap-1 rounded-xl border border-border bg-inset p-1">
        {tabs.map((item) => {
          const Icon = routeIcons[item]
          const active = item === route
          return (
            <a
              key={item}
              href={`#${item}`}
              aria-current={active ? 'page' : undefined}
              className={cn(
                'flex h-8 items-center gap-2 rounded-lg px-3.5 text-[13px] font-semibold transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none',
                active ? 'bg-raised text-foreground shadow-[inset_0_1px_0_rgb(255_255_255/7%),0_1px_2px_rgb(0_0_0/40%)]' : 'text-muted-foreground hover:text-foreground',
              )}
            >
              <Icon aria-hidden="true" className={cn('size-4', active ? 'text-section' : 'text-faint-foreground')} />
              {routeLabels[item]}
            </a>
          )
        })}
      </nav>
      {children}
    </div>
  )
}

// Settings pages share a secondary navigation, like the settings area of the classic media servers.
export function SettingsFrame({ route, children }: { route: Route; children: ReactNode }) {
  const { can } = useAuth()
  const groups = settingsGroups
    .map((group) => ({ ...group, routes: group.routes.filter((item) => canAccess(item, can)) }))
    .filter((group) => group.routes.length > 0)
  return (
    <div className="grid gap-8 lg:grid-cols-[200px_minmax(0,1fr)]">
      <nav aria-label="Settings" className="min-w-0 lg:sticky lg:top-20 lg:self-start">
        <p className="eyebrow mb-3 hidden px-3 lg:block">Settings</p>
        <div className="scrollbar-none -mx-4 flex gap-1 overflow-x-auto px-4 lg:mx-0 lg:flex-col lg:gap-5 lg:overflow-visible lg:px-0">
          {groups.map((group) => (
            <div key={group.label} className="contents lg:block">
              <p className="hidden px-3 pb-1 text-[11px] font-semibold text-faint-foreground lg:block">{group.label}</p>
              <ul className="contents lg:flex lg:flex-col lg:gap-0.5">
                {group.routes.map((item) => {
                  const Icon = routeIcons[item]
                  const active = item === route
                  return (
                    <li key={item} className="shrink-0">
                      <a
                        href={`#${item}`}
                        aria-current={active ? 'page' : undefined}
                        className={cn(
                          'flex h-9 items-center gap-2.5 rounded-lg px-3 text-[13px] font-semibold whitespace-nowrap transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:outline-none',
                          active ? 'bg-white/[0.07] text-foreground' : 'text-muted-foreground hover:bg-white/[0.035] hover:text-foreground',
                        )}
                      >
                        <Icon aria-hidden="true" className={cn('size-4 shrink-0', active ? 'text-foreground' : 'text-faint-foreground')} />
                        {routeLabels[item]}
                      </a>
                    </li>
                  )
                })}
              </ul>
            </div>
          ))}
        </div>
      </nav>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

export function PageHeading({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return <PageHeader title={title} description={description} actions={action} />
}

export function AppShell({
  route,
  activeDownloads,
  children,
}: {
  route: Route
  activeDownloads: number
  children: ReactNode
}) {
  const [mobileOpen, setMobileOpen] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const { can } = useAuth()
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const [scrolled, setScrolled] = useState(false)
  const mainRef = useRef<HTMLElement>(null)
  const navigatedRef = useRef(false)
  const firstRoute = useRef(true)
  const mobileMoreTrigger = useRef<HTMLButtonElement | null>(null)
  const section = routeSection[route]

  useEffect(() => {
    try {
      window.localStorage.setItem(collapsedStorageKey, collapsed ? '1' : '0')
    } catch {
      // Storage can be unavailable in private modes; collapsing still works for the session.
    }
  }, [collapsed])

  useEffect(() => {
    document.title = `${routeLabels[route]} · Constellarr`
  }, [route])

  // Set on the root so portalled dialogs pick up the section hue too.
  useEffect(() => {
    if (section === 'home') delete document.documentElement.dataset.section
    else document.documentElement.dataset.section = section
  }, [section])

  useEffect(() => {
    if (firstRoute.current) {
      firstRoute.current = false
      return
    }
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
    const onScroll = () => setScrolled(window.scrollY > 4)
    window.addEventListener('keydown', onKey)
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('scroll', onScroll)
    }
  }, [])

  const navigateFromDialog = () => {
    navigatedRef.current = true
    setMobileOpen(false)
  }

  return (
    <div className="min-h-svh">
      <div aria-hidden="true" className="app-sky" />
      <aside
        className={cn(
          'fixed inset-y-0 left-0 z-40 hidden flex-col border-r border-sidebar-border bg-sidebar/80 backdrop-blur-xl lg:flex',
          collapsed ? 'w-[68px]' : 'w-[248px]',
        )}
      >
        <div className="flex items-center justify-between">
          <Brand collapsed={collapsed} />
        </div>
        <Sidebar route={route} activeDownloads={activeDownloads} collapsed={collapsed} onSearch={() => setSearchOpen(true)} />
      </aside>

      <div className={cn('flex min-h-svh flex-col', collapsed ? 'lg:pl-[68px]' : 'lg:pl-[248px]')}>
        <header
          className={cn(
            'sticky top-0 z-30 flex h-14 shrink-0 items-center gap-1.5 px-3 transition-[background-color,border-color] duration-200 sm:px-6 lg:px-8',
            scrolled ? 'border-b border-border bg-background/75 backdrop-blur-xl' : 'border-b border-transparent',
          )}
        >
          <Dialog.Root open={mobileOpen} onOpenChange={setMobileOpen}>
            <Dialog.Trigger asChild>
              <Button variant="ghost" size="icon-sm" className="lg:hidden" aria-label="Open navigation">
                <MenuIcon />
              </Button>
            </Dialog.Trigger>
            <Dialog.Portal>
              <Dialog.Overlay className="fixed inset-0 z-50 bg-black/60 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 motion-reduce:animate-none" />
              <Dialog.Content
                onCloseAutoFocus={(event) => {
                  if (navigatedRef.current) {
                    navigatedRef.current = false
                    event.preventDefault()
                    mainRef.current?.focus()
                  } else if (mobileMoreTrigger.current) {
                    event.preventDefault()
                    mobileMoreTrigger.current.focus()
                  }
                  mobileMoreTrigger.current = null
                }}
                className="fixed inset-y-0 left-0 z-50 flex w-[288px] max-w-[85vw] flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground shadow-overlay data-[state=open]:animate-in data-[state=open]:slide-in-from-left data-[state=closed]:animate-out data-[state=closed]:slide-out-to-left motion-reduce:animate-none"
              >
                <Dialog.Title className="sr-only">Navigation</Dialog.Title>
                <Dialog.Description className="sr-only">Constellarr sections: library, discovery, downloads, and settings.</Dialog.Description>
                <div className="flex shrink-0 items-center justify-between pr-2">
                  <Brand />
                  <Dialog.Close asChild>
                    <Button variant="ghost" size="icon-sm" aria-label="Close navigation">
                      <XIcon />
                    </Button>
                  </Dialog.Close>
                </div>
                <Sidebar
                  route={route}
                  activeDownloads={activeDownloads}
                  collapsed={false}
                  onNavigate={navigateFromDialog}
                  onSearch={() => {
                    setMobileOpen(false)
                    setSearchOpen(true)
                  }}
                />
              </Dialog.Content>
            </Dialog.Portal>
          </Dialog.Root>

          <Button
            variant="ghost"
            size="icon-sm"
            className="hidden lg:inline-flex"
            aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
            onClick={() => setCollapsed((current) => !current)}
          >
            {collapsed ? <PanelLeftIcon /> : <PanelLeftCloseIcon />}
          </Button>

          <a href="#overview" aria-hidden={scrolled} tabIndex={scrolled ? -1 : undefined} className={cn('flex items-center gap-2 transition-opacity duration-200 sm:hidden', scrolled ? 'pointer-events-none absolute opacity-0' : 'opacity-100')}>
            <BrandMark className="size-5 text-primary" />
            <span className="font-heading text-[15px] font-extrabold tracking-[-0.02em]">Constellarr</span>
          </a>
          <nav aria-label="Breadcrumb" className={cn('min-w-0 transition-opacity duration-200', !scrolled && 'max-sm:pointer-events-none max-sm:absolute max-sm:opacity-0')}>
            <ol className="flex items-center gap-1.5 text-[13px]">
              {route !== 'overview' && (
                <>
                  <li className="hidden text-muted-foreground sm:block">{sectionLabels[section]}</li>
                  <li aria-hidden="true" className="hidden sm:block">
                    <ChevronRightIcon className="size-3.5 text-faint-foreground" />
                  </li>
                </>
              )}
              <li aria-current="page" className="truncate font-semibold">
                {routeLabels[route]}
              </li>
            </ol>
          </nav>

          <div className="ml-auto flex items-center gap-1.5">
            <Button variant="ghost" size="icon-sm" className="lg:hidden" aria-label="Search" onClick={() => setSearchOpen(true)}>
              <SearchIcon />
            </Button>
            {can('monitoring.read') && <BackendStatusChip />}
          </div>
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
          className="flex-1 px-4 pt-4 pb-[calc(112px+env(safe-area-inset-bottom))] outline-none sm:px-6 sm:pt-6 lg:px-8 lg:pb-12 xl:px-10"
        >
          <div className="mx-auto w-full max-w-[1400px]">{children}</div>
        </main>
        <MobileNavigation
          route={route}
          activeDownloads={activeDownloads}
          onMore={(trigger) => {
            mobileMoreTrigger.current = trigger
            setMobileOpen(true)
          }}
        />
      </div>
      <CommandPalette open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
  )
}

import { useState } from 'react'
import { EllipsisIcon, LibraryIcon, LogOutIcon } from 'lucide-react'
import { cn } from 'cn'
import { DialogShell } from '@/components/ui/dialog'
import { List, ListRow } from '@/components/ui/list'
import type { NavBadge } from '@/components/app-shell'
import { useAuth } from '@/lib/auth-context'
import { allowedItem, downloadsItem, libraryRoutes, navGroups, routes, type NavItem, type Route } from '@/lib/navigation'

const libraryItem: NavItem = { id: 'library', label: 'Library', icon: LibraryIcon, routes: libraryRoutes }
const barIds = ['overview', 'library', 'downloads', 'calendar']

const itemClass = 'relative flex min-w-0 flex-1 flex-col items-center justify-center gap-1 text-[11px] font-medium outline-none transition-[color,opacity] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset active:opacity-60'

// Phone and tablet tab bar: four destinations and a compact sheet for everything else.
export function MobileNavigation({ route, badges, libraryRoute }: { route: Route; badges: Record<string, NavBadge>; libraryRoute: Route }) {
  const { can, user, logout } = useAuth()
  const [moreOpen, setMoreOpen] = useState(false)
  const allowed = (item: NavItem) => allowedItem(item, can)
  const bar = [allowed({ id: 'overview', label: 'Home', icon: routes.overview.icon, routes: ['overview'] }), allowed(libraryItem), allowed(downloadsItem), allowed({ id: 'calendar', label: 'Calendar', icon: routes.calendar.icon, routes: ['calendar'] })].filter((item) => item !== null)
  const rest = navGroups.flatMap((group) => group.items).filter((item) => !barIds.includes(item.id)).map(allowed).filter((item) => item !== null)
  const inRest = rest.some((item) => item.routes.includes(route))

  return (
    <>
      <nav aria-label="Tabs" className="fixed inset-x-0 bottom-0 z-40 flex h-[calc(64px+env(safe-area-inset-bottom))] border-t border-border bg-background px-1 pb-[env(safe-area-inset-bottom)] lg:hidden">
        {bar.map((item) => {
          const selected = item.routes.includes(route)
          const badge = badges[item.id]
          const Icon = item.icon
          return (
            <a key={item.id} href={item.id === 'library' && can('library.read') ? `#${libraryRoute}` : item.href} aria-current={selected ? 'page' : undefined} className={cn(itemClass, selected ? 'text-foreground' : 'text-muted-foreground')}>
              <Icon aria-hidden="true" className="size-[22px]" />
              {item.label}
              {badge && badge.count > 0 && (
                <>
                  <span aria-hidden="true" className={cn('figures absolute top-2 left-[calc(50%+6px)] min-w-4 rounded-full px-1 text-center text-[10px] leading-4 font-semibold text-background', badge.tone === 'destructive' ? 'bg-destructive' : 'bg-signal')}>
                    {badge.count > 99 ? '99+' : badge.count}
                  </span>
                  <span className="sr-only">{`, ${badge.label}`}</span>
                </>
              )}
            </a>
          )
        })}
        <button type="button" aria-haspopup="dialog" onClick={() => setMoreOpen(true)} className={cn(itemClass, inRest ? 'text-foreground' : 'text-muted-foreground')}>
          <EllipsisIcon aria-hidden="true" className="size-[22px]" />
          More
        </button>
      </nav>
      <DialogShell open={moreOpen} onClose={() => setMoreOpen(false)} title="More" size="sm">
        {/* Any link inside closes the sheet, including one for the page already open. */}
        <div className="flex flex-col gap-6" onClickCapture={(event) => (event.target as HTMLElement).closest('a') && setMoreOpen(false)}>
          {rest.length > 0 && (
            <List>
              {rest.map((item) => {
                const Icon = item.icon
                const badge = badges[item.id]
                return (
                  <ListRow
                    key={item.id}
                    href={item.href}
                    title={item.label}
                    leading={<Icon aria-hidden="true" className={cn('size-[18px]', item.routes.includes(route) ? 'text-foreground' : 'text-muted-foreground')} />}
                    trailing={badge && badge.count > 0 ? <span className={cn('figures', badge.tone === 'destructive' ? 'text-destructive' : 'text-signal')}>{badge.count}</span> : undefined}
                    chevron
                  />
                )
              })}
            </List>
          )}
          <List>
            <ListRow
              title={user?.name ?? 'Signed in'}
              subtitle="Signed in"
              leading={<span aria-hidden="true" className="grid size-8 place-items-center rounded-full bg-foreground/[0.08] text-xs font-semibold">{(user?.name ?? '?').slice(0, 1).toUpperCase()}</span>}
              trailing={
                <button type="button" onClick={() => void logout().catch(() => {})} className="-mr-2 flex h-11 items-center gap-2 rounded-lg px-3 text-[13.5px] font-medium text-foreground outline-none transition-colors hover:bg-foreground/[0.06] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.1]">
                  <LogOutIcon aria-hidden="true" className="size-4" />
                  Sign out
                </button>
              }
            />
          </List>
        </div>
      </DialogShell>
    </>
  )
}

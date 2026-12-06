import { useState } from 'react'
import { EllipsisIcon, LibraryIcon, LogOutIcon } from 'lucide-react'
import { cn } from 'cn'
import { Avatar } from '@/components/ui/avatar'
import { DialogShell } from '@/components/ui/dialog'
import { List, ListRow } from '@/components/ui/list'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { allowedItem, badgeLabel, downloadsItem, libraryRoutes, navGroups, routes, type NavBadge, type NavItem, type Route } from '@/lib/navigation'

const libraryItem: NavItem = { id: 'library', label: 'Library', icon: LibraryIcon, routes: libraryRoutes }
const pageItem = (route: Route): NavItem => ({ id: route, label: routes[route].label, icon: routes[route].icon, routes: [route] })

const itemClass = 'relative flex min-w-0 flex-1 flex-col items-center justify-center gap-1 text-[11px] font-medium outline-none transition-[color,opacity] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset active:opacity-60'

// Active transfers show their count in orange; failures alone show in red, or as a red dot beside the active count.
function TabBadge({ badge }: { badge?: NavBadge }) {
  if (!badge || (!badge.active && !badge.failed)) return null
  const count = badge.active || badge.failed
  return (
    <>
      <span aria-hidden="true" className={cn('figures absolute top-2 left-[calc(50%+6px)] flex min-w-4 items-center rounded-full px-1 text-[10px] leading-4 font-semibold text-background', badge.active ? 'bg-signal' : 'bg-destructive')}>
        {count > 99 ? '99+' : count}
        {badge.active > 0 && badge.failed > 0 && <span className="absolute -top-0.5 -right-1 size-2 rounded-full border border-background bg-destructive" />}
      </span>
      <span className="sr-only">{`, ${badgeLabel(badge)}`}</span>
    </>
  )
}

// Phone and tablet tab bar: four destinations and a compact sheet for everything else.
export function MobileNavigation({ route, badges, libraryRoute }: { route: Route | null; badges: Record<string, NavBadge>; libraryRoute: Route }) {
  const { can, user, logout } = useAuth()
  const [moreOpen, setMoreOpen] = useState(false)
  const allowed = (item: NavItem) => allowedItem(item, can)
  const bar = [pageItem('overview'), libraryItem, downloadsItem, pageItem('calendar')].map(allowed).filter((item) => item !== null)
  const barRoutes = new Set(bar.flatMap((item) => item.routes))
  const rest = navGroups.flatMap((group) => group.items).map(allowed).filter((item) => item !== null).filter((item) => !item.routes.some((itemRoute) => barRoutes.has(itemRoute)))
  const current = (item: NavItem) => route !== null && item.routes.includes(route)

  return (
    <>
      <nav aria-label="Tabs" className="fixed inset-x-0 bottom-0 z-40 flex h-[calc(64px+env(safe-area-inset-bottom))] border-t border-border bg-background px-1 pb-[env(safe-area-inset-bottom)] lg:hidden">
        {bar.map((item) => {
          const Icon = item.icon
          return (
            <a key={item.id} href={item.id === 'library' && can('library.read') ? `#${libraryRoute}` : item.href} aria-current={current(item) ? 'page' : undefined} className={cn(itemClass, current(item) ? 'text-foreground' : 'text-muted-foreground')}>
              <Icon aria-hidden="true" className="size-[22px]" />
              {item.label}
              <TabBadge badge={badges[item.id]} />
            </a>
          )
        })}
        <button type="button" aria-haspopup="dialog" onClick={() => setMoreOpen(true)} className={cn(itemClass, rest.some(current) ? 'text-foreground' : 'text-muted-foreground')}>
          <EllipsisIcon aria-hidden="true" className="size-[22px]" />
          More
          {rest.some((item) => badges[item.id]?.note) && (
            <>
              <span aria-hidden="true" className="absolute top-2.5 left-[calc(50%+8px)] size-2 rounded-full bg-info" />
              <span className="sr-only">, {rest.map((item) => badges[item.id]?.note).filter(Boolean).join(', ')}</span>
            </>
          )}
        </button>
      </nav>
      <DialogShell open={moreOpen} onClose={() => setMoreOpen(false)} title="More" size="sm">
        {/* Any link inside closes the sheet, including one for the page already open. */}
        <div className="flex flex-col gap-6" onClickCapture={(event) => (event.target as HTMLElement).closest('a') && setMoreOpen(false)}>
          {rest.length > 0 && (
            <List>
              {rest.map((item) => {
                const Icon = item.icon
                const note = badges[item.id]?.note
                return <ListRow key={item.id} href={note && item.id === 'settings' ? '#system?tab=updates' : item.href} title={item.label} trailing={note && <span className="text-xs text-info">{note}</span>} leading={<Icon aria-hidden="true" className={cn('size-[18px]', current(item) ? 'text-foreground' : 'text-muted-foreground')} />} chevron />
              })}
            </List>
          )}
          <List>
            <ListRow
              title={user?.name ?? 'Signed in'}
              leading={<Avatar name={user?.name ?? ''} className="w-8" />}
              trailing={
                <button type="button" onClick={() => void logout().catch((cause) => toast(`Couldn’t sign out: ${errorMessage(cause)}`, { tone: 'error' }))} className="-mr-2 flex h-11 items-center gap-2 rounded-lg px-3 text-[13.5px] font-medium text-foreground outline-none transition-colors duration-150 hover:bg-foreground/[0.06] focus-visible:ring-2 focus-visible:ring-ring active:bg-foreground/[0.1]">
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

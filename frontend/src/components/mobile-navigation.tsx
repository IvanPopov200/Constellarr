import { DownloadIcon, FilmIcon, HouseIcon, MenuIcon, SparklesIcon } from 'lucide-react'
import { cn } from 'cn'
import { useAuth } from '@/lib/auth-context'
import type { Route } from '@/lib/navigation'

const destinations = [
  { route: 'overview', label: 'Home', icon: HouseIcon, permission: null, related: ['overview'] },
  { route: 'movies', label: 'Library', icon: FilmIcon, permission: 'library.read', related: ['movies', 'tv-shows', 'music', 'subtitles'] },
  { route: 'usenet', label: 'Downloads', icon: DownloadIcon, permission: 'downloads.read', related: ['usenet', 'torrents'] },
  { route: 'calendar', label: 'Discover', icon: SparklesIcon, permission: 'library.read', related: ['calendar', 'requests', 'discover'] },
] as const

export function MobileNavigation({ route, activeDownloads, onMore }: {
  route: Route
  activeDownloads: number
  onMore: (trigger: HTMLButtonElement) => void
}) {
  const { can } = useAuth()
  const visible = destinations.filter(item => !item.permission || can(item.permission))
  const inSystem = !destinations.some(item => (item.related as readonly string[]).includes(route))
  const itemClass = 'relative flex min-h-[50px] min-w-0 flex-1 flex-col items-center justify-center gap-1 px-1 text-[10.5px] font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'

  return (
    <nav aria-label="Quick navigation" className="fixed inset-x-0 bottom-0 z-40 flex border-t border-border bg-background/95 px-2 pb-[env(safe-area-inset-bottom)] backdrop-blur-md lg:hidden">
      {visible.map(({ route: target, label, icon: Icon, related }) => {
        const selected = (related as readonly string[]).includes(route)
        return (
          <a key={target} href={`#${target}`} aria-current={selected ? 'page' : undefined}
            className={cn(itemClass, selected ? 'text-foreground' : 'text-faint-foreground active:text-muted-foreground')}>
            <Icon className="size-5" aria-hidden="true" />
            <span>{label}</span>
            {target === 'usenet' && activeDownloads > 0 && <>
              <span aria-hidden="true" className="figures absolute top-1 right-[calc(50%-22px)] min-w-4 rounded-full bg-signal px-1 text-center text-[10px] leading-4 font-medium text-primary-foreground">{activeDownloads > 99 ? '99+' : activeDownloads}</span>
              <span className="sr-only">{activeDownloads} active downloads</span>
            </>}
          </a>
        )
      })}
      <button type="button" onClick={event => onMore(event.currentTarget)} aria-label="More sections" aria-haspopup="dialog"
        className={cn(itemClass, inSystem ? 'text-foreground' : 'text-faint-foreground active:text-muted-foreground')}>
        <MenuIcon className="size-5" aria-hidden="true" />
        <span>More</span>
      </button>
    </nav>
  )
}

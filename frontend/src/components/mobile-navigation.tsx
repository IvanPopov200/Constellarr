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
  const itemClass = 'relative flex min-h-[52px] min-w-0 flex-1 flex-col items-center justify-center gap-1 rounded-2xl px-1 text-[10.5px] font-semibold tracking-[0.01em] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'

  return (
    <nav aria-label="Quick navigation" className="fixed inset-x-3 bottom-[max(10px,env(safe-area-inset-bottom))] z-40 mx-auto flex max-w-md gap-1 rounded-[26px] border border-white/10 bg-popover/85 p-1.5 shadow-overlay backdrop-blur-2xl lg:hidden">
      {visible.map(({ route: target, label, icon: Icon, related }) => {
        const selected = (related as readonly string[]).includes(route)
        return (
          <a key={target} href={`#${target}`} aria-current={selected ? 'page' : undefined}
            className={cn(itemClass, selected ? 'bg-white/[0.08] text-foreground' : 'text-muted-foreground active:bg-white/[0.05]')}>
            <Icon className={cn('size-5', selected && 'text-section')} aria-hidden="true" />
            <span>{label}</span>
            {target === 'usenet' && activeDownloads > 0 && <>
              <span aria-hidden="true" className="absolute top-1.5 right-[calc(50%-20px)] min-w-4 rounded-full bg-primary px-1 text-center text-[10px] leading-4 font-bold text-primary-foreground">{activeDownloads > 99 ? '99+' : activeDownloads}</span>
              <span className="sr-only">{activeDownloads} active downloads</span>
            </>}
          </a>
        )
      })}
      <button type="button" onClick={event => onMore(event.currentTarget)} aria-label="More sections" aria-haspopup="dialog"
        className={cn(itemClass, inSystem ? 'bg-white/[0.08] text-foreground' : 'text-muted-foreground active:bg-white/[0.05]')}>
        <MenuIcon className={cn('size-5', inSystem && 'text-section')} aria-hidden="true" />
        <span>More</span>
      </button>
    </nav>
  )
}

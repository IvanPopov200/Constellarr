import { useRef, useState, useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
import { ArrowLeftIcon, ArrowUpRightIcon, EllipsisIcon, PauseIcon, PlayIcon, Volume2Icon, VolumeXIcon } from 'lucide-react'
import { cardAction, useExploreCards } from '@/components/explore-card'
import { HeroArtwork } from '@/components/hero-artwork'
import { Rail } from '@/components/home-rails'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { RequestAction } from '@/components/title-request'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { Avatar } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Menu } from '@/components/ui/menu'
import { MetaRow } from '@/components/ui/page'
import { Tabs, tabPanelProps } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, useLive, type ExploreRow, type Permissions, type TitleView } from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import type { Title } from '@/lib/movies-api'
import { cn } from 'cn'

export type TitleTab = 'overview' | 'library'

const noPermissions: Permissions = { approve: false, requestsWrite: false, libraryWrite: false }
const reducedMotion = '(prefers-reduced-motion: reduce)'
const subscribeMotion = (onChange: () => void) => {
  const media = window.matchMedia(reducedMotion)
  media.addEventListener('change', onChange)
  return () => media.removeEventListener('change', onChange)
}

// The hero keeps still artwork when motion is reduced or the connection asks to save data.
function useStillHero() {
  const reduced = useSyncExternalStore(subscribeMotion, () => window.matchMedia(reducedMotion).matches, () => true)
  return reduced || Boolean((navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData)
}

const youtube = (key: string, query: string) => `https://www.youtube-nocookie.com/embed/${encodeURIComponent(key)}?${query}`

function runtime(minutes: number) {
  if (minutes <= 0) return null
  const hours = Math.floor(minutes / 60)
  return hours ? `${hours} h ${minutes % 60 ? `${minutes % 60} min` : ''}`.trim() : `${minutes} min`
}

function ExternalLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Button asChild variant="outline" size="xs" className="rounded-full">
      <a href={href} target="_blank" rel="noreferrer">
        {children}
        <ArrowUpRightIcon data-icon="inline-end" />
      </a>
    </Button>
  )
}

// A movie or series page: artwork and trailer up top, TMDB discovery under Overview, and, for a library title, the caller's files and settings under Library.
// Explore pages pass the TitleView they already loaded and leave out the library parts.
export function TitlePage({
  kind,
  id,
  metadata,
  loaded,
  section,
  primary,
  request,
  menu,
  library,
  tab = 'overview',
  onTab,
  onBack,
}: {
  kind: 'movie' | 'tv'
  id?: string
  metadata: Title & { totalSeasons?: number }
  loaded?: TitleView
  section: string
  primary: ReactNode
  // Lets a requester follow their request for a library title, and ask for it while it is incomplete or TMDB lists a season it lacks.
  request?: { allowed: boolean; seasons?: number[] }
  menu?: ReactNode
  library?: ReactNode
  tab?: TitleTab
  onTab?: (tab: TitleTab) => void
  onBack: () => void
}) {
  const title = metadata.title || 'Untitled'
  const imdbId = metadata.imdbId
  const extras = useLive(`title-${kind}-${loaded ? `tmdb-${loaded.tmdbId}` : imdbId}`, (signal) =>
    loaded ? Promise.resolve(loaded) : imdbId ? discoveryApi.title(kind, imdbId, signal) : Promise.reject(new Error('No IMDb ID')),
  )
  const view = loaded ?? (extras.stale ? null : extras.data)
  const permissions = view?.permissions ?? noPermissions
  const { user } = useAuth()
  // Without TMDB a library title still shows the caller's request, found by the library record's IMDb ID.
  const offline = Boolean(request && imdbId && !view && extras.error)
  const own = useLive(`title-request-${kind}-${imdbId}-${offline}`, (signal) =>
    offline && imdbId && user ? discoveryApi.listRequests(signal, { user: user.id, type: kind, provider: imdbId }) : Promise.resolve(null),
  )
  const mine = own.data?.requests?.find((item) => item.status !== 'cancelled')
  const fallback = offline && own.data && imdbId
    ? {
        permissions: own.data.permissions ?? noPermissions,
        card: { imdbId, tmdbId: 0, requestId: mine?.id, requestStatus: mine?.status, requestNote: mine?.status === 'rejected' ? mine.decisionNote : mine?.status === 'approving' ? mine.delivery.message : '' },
      }
    : null
  const requestView = view ?? fallback
  const requestPermissions = requestView?.permissions ?? noPermissions
  const requesting = request && requestView && !requestPermissions.libraryWrite && (requestPermissions.requestsWrite || requestView.card.requestId) ? requestView : null
  useEvents((topic) => {
    if (topic !== 'requests' && topic !== 'resync') return
    if (view) extras.reload()
    else own.reload()
  }, Boolean(requesting?.card.requestId))
  // Related titles take more TMDB calls, so they load after the main content and fill in when ready.
  const tmdbId = view?.tmdbId ?? 0
  const related = useLive(`title-rows-${kind}-${tmdbId}`, (signal) => (tmdbId ? discoveryApi.titleRows(kind, tmdbId, signal) : Promise.resolve([])))
  const rows = (!related.stale && related.data) || []
  const cards = useExploreCards(permissions, (updated) => {
    related.update((current) => current.map((row) => ({ ...row, cards: (row.cards ?? []).map((card) => (card.mediaType === updated.mediaType && card.tmdbId === updated.tmdbId ? updated : card)) })))
    window.dispatchEvent(new Event(updated.mediaType === 'movie' ? 'movies-changed' : 'tv-changed'))
  })
  const still = useStillHero()
  const trailer = view?.trailers?.[0]
  const [playing, setPlaying] = useState(true)
  const [muted, setMuted] = useState(true)
  const [ready, setReady] = useState(false)
  const [watching, setWatching] = useState<{ key: string; name: string } | null>(null)
  const [addingAll, setAddingAll] = useState(false)
  const frame = useRef<HTMLIFrameElement>(null)
  const showTrailer = Boolean(trailer) && !still && playing

  const command = (func: string) => frame.current?.contentWindow?.postMessage(JSON.stringify({ event: 'command', func, args: [] }), '*')
  const addAll = async (row: ExploreRow) => {
    setAddingAll(true)
    let added = 0
    for (const card of (row.cards ?? []).filter((item) => cardAction(item, permissions) === 'add')) {
      if (await cards.acquire(card, 'add', true)) added += 1
    }
    setAddingAll(false)
    if (added) toast(`Added ${added} from ${row.title}; Constellarr is looking for releases.`, { tone: 'success' })
  }

  const ratings = [
    (metadata.rating ?? 0) > 0 && { source: 'IMDb', value: metadata.rating!.toFixed(1) },
    ...(metadata.ratings ?? []).map((rating) => ({ source: rating.source, value: rating.value.replace(/\/100$/, '') })),
  ].filter((rating) => rating !== false)
  const facts = [metadata.year > 0 && String(metadata.year), kind === 'movie' ? runtime(metadata.runtime) : (metadata.totalSeasons ?? 0) > 0 && `${metadata.totalSeasons} season${metadata.totalSeasons === 1 ? '' : 's'}`].filter(Boolean)
  const directors = (metadata.directors ?? []).filter(Boolean)
  const cast = (metadata.cast ?? []).filter(Boolean)
  const genres = (metadata.genres ?? []).filter(Boolean)

  return (
    <article className="flex flex-col gap-6">
      <header className="relative isolate -mx-4 overflow-hidden bg-black [container-type:size] max-sm:h-[min(78svh,560px)] sm:mx-0 sm:aspect-[16/8] sm:max-h-[75svh] sm:rounded-2xl lg:aspect-[21/9]">
        <HeroArtwork backdrop={view?.backdrop} poster={metadata.poster}>
          {showTrailer && trailer && (
            <iframe
              ref={frame}
              key={trailer.key}
              title={`${title} trailer`}
              tabIndex={-1}
              aria-hidden="true"
              src={youtube(trailer.key, `autoplay=1&mute=1&loop=1&playlist=${encodeURIComponent(trailer.key)}&controls=0&playsinline=1&rel=0&enablejsapi=1&origin=${encodeURIComponent(window.location.origin)}`)}
              allow="autoplay; encrypted-media"
              onLoad={() => window.setTimeout(() => setReady(true), 1500)}
              className={cn('pointer-events-none absolute top-1/2 left-1/2 -z-10 h-[max(100cqh,56.25cqw)] w-[max(100cqw,177.78cqh)] -translate-1/2 scale-110 transition-opacity duration-1000', ready ? 'opacity-100' : 'opacity-0')}
            />
          )}
        </HeroArtwork>
        <nav aria-label="Breadcrumb" className="absolute top-3 left-3 flex items-center gap-2 sm:top-4 sm:left-4">
          <Button variant="ghost" size="sm" onClick={onBack} className="rounded-full bg-black/45 text-foreground backdrop-blur-sm hover:bg-black/65">
            <ArrowLeftIcon data-icon="inline-start" />
            {section}
          </Button>
        </nav>
        <div className="absolute inset-x-0 bottom-0 flex flex-col gap-4 p-4 sm:max-w-[min(42rem,70%)] sm:p-8">
          <h1 className="font-display text-[30px] leading-tight sm:text-[44px]">
            {view?.logo ? (
              <>
                <img src={view.logo} alt="" className="max-h-24 max-w-[min(26rem,80%)] object-contain object-left drop-shadow-[0_2px_12px_rgb(0_0_0/60%)] sm:max-h-32" />
                <span className="sr-only">{title}</span>
              </>
            ) : (
              title
            )}
          </h1>
          {view?.tagline && <p className="-mt-2 text-[14px] text-foreground/80 italic">{view.tagline}</p>}
          <div className="flex flex-wrap items-center gap-2">
            {primary}
            {requesting && (
              <RequestAction
                kind={kind}
                title={title}
                year={metadata.year}
                card={requesting.card}
                seasons={view?.seasons}
                allowed={Boolean((request?.allowed || view?.seasons?.some((season) => season.number > 0 && !request?.seasons?.includes(season.number))) && requestPermissions.requestsWrite)}
                onUpdated={(card) => (view ? extras.update((current) => ({ ...current, card: { ...current.card, ...card } })) : own.reload())}
              />
            )}
            {id && <OpenInJellyfin kind={kind} id={id} />}
            {menu && (
              <Menu
                trigger={
                  <Button variant="outline" size="icon" aria-label={`More actions for ${title}`} className="rounded-full">
                    <EllipsisIcon />
                  </Button>
                }
              >
                {menu}
              </Menu>
            )}
          </div>
        </div>
        {trailer && !still && (
          <div className="absolute top-3 right-3 flex gap-2 sm:top-auto sm:right-6 sm:bottom-8">
            {playing && (
              <Button
                variant="outline"
                size="icon"
                aria-label={muted ? 'Unmute trailer' : 'Mute trailer'}
                className="rounded-full bg-black/40"
                onClick={() => {
                  command(muted ? 'unMute' : 'mute')
                  setMuted(!muted)
                }}
              >
                {muted ? <VolumeXIcon /> : <Volume2Icon />}
              </Button>
            )}
            <Button
              variant="outline"
              size="icon"
              aria-label={playing ? 'Pause trailer' : 'Play trailer'}
              className="rounded-full bg-black/40"
              onClick={() => {
                setPlaying(!playing)
                setReady(false)
                setMuted(true)
              }}
            >
              {playing ? <PauseIcon /> : <PlayIcon />}
            </Button>
          </div>
        )}
      </header>

      {library && onTab && <Tabs label={`${title} sections`} idBase="title" items={[{ id: 'overview', label: 'Overview' }, { id: 'library', label: 'Library' }]} value={tab} onChange={onTab} />}

      <div {...(library ? tabPanelProps('title', 'overview', tab === 'overview') : {})} className="flex flex-col gap-10">
        <section className="grid gap-x-12 gap-y-6 lg:grid-cols-[minmax(0,1fr)_minmax(16rem,24rem)]">
          <div className="flex min-w-0 flex-col gap-4">
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[14px] text-muted-foreground">
              {facts.map((fact) => <span key={fact as string} className="figures">{fact}</span>)}
              {metadata.certification && <span className="rounded-sm border border-border-strong px-1.5 text-[12px] font-medium">{metadata.certification}</span>}
              {ratings.map((rating) => (
                <span key={rating.source}>
                  {rating.source} <span className="figures font-semibold text-foreground">{rating.value}</span>
                </span>
              ))}
            </p>
            {(imdbId || view) && (
              <div className="flex flex-wrap gap-2">
                {imdbId && <ExternalLink href={`https://www.imdb.com/title/${encodeURIComponent(imdbId)}/`}>IMDb</ExternalLink>}
                {view && <ExternalLink href={`https://www.themoviedb.org/${kind}/${view.tmdbId}`}>TMDB</ExternalLink>}
                {imdbId && <ExternalLink href={`https://trakt.tv/search/imdb/${encodeURIComponent(imdbId)}`}>Trakt</ExternalLink>}
                {imdbId && kind === 'movie' && <ExternalLink href={`https://letterboxd.com/imdb/${encodeURIComponent(imdbId)}/`}>Letterboxd</ExternalLink>}
              </div>
            )}
            {metadata.plot && <p className="max-w-3xl text-[15px] leading-relaxed text-foreground/90">{metadata.plot}</p>}
            {(view?.keywords?.length ?? 0) > 0 && (
              <ul aria-label="Keywords" className="flex flex-wrap gap-1.5">
                {view?.keywords?.slice(0, 12).map((keyword) => (
                  <li key={keyword} className="rounded-full border border-border px-2.5 py-0.5 text-[12px] text-muted-foreground">{keyword}</li>
                ))}
              </ul>
            )}
          </div>
          <dl className="divide-y divide-border self-start">
            {directors.length > 0 && <MetaRow label="Directed by">{directors.join(', ')}</MetaRow>}
            {cast.length > 0 && <MetaRow label="Starring">{cast.slice(0, 3).join(', ')}</MetaRow>}
            {genres.length > 0 && <MetaRow label="Genres">{genres.join(', ')}</MetaRow>}
            {view?.studio && <MetaRow label={kind === 'tv' ? 'Network' : 'Studio'}>{view.studio}</MetaRow>}
          </dl>
        </section>

        {view?.trailers?.length ? (
          <Rail title="Trailers" count={view.trailers.length}>
            {view.trailers.map((video) => (
              <button key={video.key} type="button" onClick={() => setWatching(video)} className="group w-60 shrink-0 snap-start rounded-lg text-left outline-none focus-visible:ring-2 focus-visible:ring-ring sm:w-72">
                <span className="relative block aspect-video overflow-hidden rounded-lg bg-muted">
                  <img src={`https://i.ytimg.com/vi/${encodeURIComponent(video.key)}/mqdefault.jpg`} alt="" loading="lazy" className="size-full object-cover transition-transform duration-200 group-hover:scale-[1.03] motion-reduce:transform-none" />
                  <PlayIcon aria-hidden="true" className="absolute bottom-2 left-2 size-7 rounded-full bg-black/60 p-1.5" />
                </span>
                <span className="mt-2 block truncate text-[13.5px] font-medium">{video.name}</span>
                <span className="block text-xs text-muted-foreground">{video.type}</span>
              </button>
            ))}
          </Rail>
        ) : null}

        {view?.people?.length ? (
          <Rail title="Cast and crew" count={view.people.length}>
            {view.people.map((person) => (
              <a key={`${person.id}-${person.role}`} href={`https://www.themoviedb.org/person/${person.id}`} target="_blank" rel="noreferrer" className="w-24 shrink-0 snap-start rounded-lg text-center outline-none focus-visible:ring-2 focus-visible:ring-ring sm:w-28">
                {person.photo ? <img src={person.photo} alt="" loading="lazy" className="mx-auto aspect-square w-full rounded-full bg-muted object-cover" /> : <Avatar name={person.name} className="w-full" />}
                <span className="mt-2 block truncate text-[13px] font-medium">{person.name}</span>
                <span className="block truncate text-xs text-muted-foreground">{person.role}</span>
              </a>
            ))}
          </Rail>
        ) : null}

        {rows.map((row) => (
          <Rail
            key={row.id}
            title={row.title}
            count={row.cards?.length ?? 0}
            action={
              row.id === 'collection' &&
              row.cards?.some((card) => cardAction(card, permissions) === 'add') && (
                <Button variant="outline" size="sm" busy={addingAll} disabled={cards.busy !== ''} onClick={() => void addAll(row)}>
                  Add all
                </Button>
              )
            }
          >
            {row.cards?.map(cards.tile)}
          </Rail>
        ))}
        {view && <TMDBAttribution className="border-t border-border pt-6" />}
      </div>

      {library && <div {...tabPanelProps('title', 'library', tab === 'library')}>{library}</div>}

      <DialogShell open={watching !== null} onClose={() => setWatching(null)} title={watching?.name ?? ''} size="lg">
        {watching && <iframe title={watching.name} src={youtube(watching.key, 'autoplay=1&rel=0')} allow="autoplay; encrypted-media; fullscreen; picture-in-picture" allowFullScreen className="aspect-video w-full rounded-lg bg-black" />}
      </DialogShell>
    </article>
  )
}

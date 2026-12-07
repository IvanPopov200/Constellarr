import type { ReactNode } from 'react'
import { InfoIcon, PlayIcon } from 'lucide-react'
import { libraryCard, Rail, RailSkeleton, SeeAll, type Live } from '@/components/home-rails'
import { bestFile, movieStatus } from '@/components/movies-model'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { seriesStates, seriesStateKey } from '@/components/tv-shared'
import { Button } from '@/components/ui/button'
import { ErrorNote } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { thumbnailSrc } from '@/components/ui/poster'
import type { Status } from '@/components/ui/status'
import { discoveryApi, useLive } from '@/lib/discovery-api'
import type { JellyfinItem, JellyfinRows, Movie, Title } from '@/lib/movies-api'
import { itemLink } from '@/lib/navigation'
import type { Series } from '@/lib/tv-api'

// Library cards, the hero, and Jellyfin rows need the movie and TV models, so Home loads this module beside its data instead of before first paint.

const open = (href: string) => {
  window.location.hash = href
}

type Recent = { id: string; kind: 'movie' | 'tv'; title: string; meta: ReactNode; poster: string; addedAt: string; status: Status; owned: boolean }

export function RecentlyAdded({ movies, series, limit = 16 }: { movies: Live<Movie[]>; series: Live<Series[]>; limit?: number }) {
  const recent: Recent[] = [
    ...(movies.data ?? []).map((movie) => ({ id: movie.id, kind: 'movie' as const, title: movie.metadata.title, meta: movie.metadata.year > 0 && <span className="figures">{movie.metadata.year}</span>, poster: movie.metadata.poster, addedAt: movie.addedAt, status: movieStatus(movie), owned: bestFile(movie) !== null })),
    ...(series.data ?? []).map((show) => {
      const key = seriesStateKey(show)
      return { id: show.id, kind: 'tv' as const, title: show.metadata.title, meta: <span className="figures">{show.total ? `${show.downloaded} of ${show.total} episodes` : 'Series'}</span>, poster: show.metadata.poster, addedAt: show.addedAt, status: seriesStates[key], owned: key === 'current' && show.downloaded > 0 }
    }),
  ]
    .sort((left, right) => Date.parse(right.addedAt) - Date.parse(left.addedAt))
    .slice(0, limit)
  const loaded = movies.data !== null && series.data !== null
  const failed = !loaded && (movies.error || series.error)

  if (failed) {
    return (
      <section aria-label="Recently added" className="flex flex-col gap-3">
        <SectionHeader title="Recently added" />
        <ErrorNote onRetry={() => [movies, series].forEach((live) => live.error && live.retry())}>{failed}</ErrorNote>
      </section>
    )
  }
  if (loaded && recent.length === 0) return null
  return (
    <Rail title="Recently added" count={recent.length} action={<SeeAll href={recent.length > 0 && recent.every((item) => item.kind === 'tv') ? '#tv-shows' : '#movies'}>Library</SeeAll>}>
      {!loaded && <RailSkeleton className={libraryCard} />}
      {loaded && recent.map((item) => (
        <PosterCard
          key={`${item.kind}-${item.id}`}
          className={libraryCard}
          title={item.title}
          poster={item.poster}
          kind={item.kind}
          status={item.status}
          owned={item.owned}
          meta={item.meta}
          onOpen={() => open(itemLink(item.kind === 'movie' ? 'movies' : 'tv-shows', item.id))}
        />
      ))}
    </Rail>
  )
}

type Feature = { kind: 'movie' | 'tv'; id: string; metadata: Title; owned: boolean; addedAt: string }

// The newest title ready to watch leads Home; with nothing on disk yet, the newest addition does, with or without artwork.
export function HomeHero({ movies, series }: { movies: Movie[]; series: Series[] }) {
  const candidates: Feature[] = [
    ...movies.map((movie) => ({ kind: 'movie' as const, id: movie.id, metadata: movie.metadata, owned: bestFile(movie) !== null, addedAt: movie.addedAt })),
    ...series.map((show) => ({ kind: 'tv' as const, id: show.id, metadata: show.metadata, owned: show.downloaded > 0, addedAt: show.addedAt })),
  ]
  const feature = candidates.sort((left, right) => Number(right.owned) - Number(left.owned) || Date.parse(right.addedAt) - Date.parse(left.addedAt))[0]
  return feature ? <FeaturedTitle key={`${feature.kind}-${feature.id}`} feature={feature} /> : null
}

// One library title in the title page's hero style; TMDB artwork replaces the blurred poster once it arrives, and a title without artwork stays as text.
function FeaturedTitle({ feature }: { feature: Feature }) {
  const { kind, id, metadata } = feature
  const title = metadata.title || 'Untitled'
  const extras = useLive(`title-${kind}-${metadata.imdbId}`, (signal) => (metadata.imdbId ? discoveryApi.title(kind, metadata.imdbId, signal) : Promise.reject(new Error('No IMDb ID'))))
  const view = extras.stale ? null : extras.data
  const facts = [metadata.year > 0 && String(metadata.year), ...(metadata.genres ?? []).filter(Boolean).slice(0, 2)].filter(Boolean)
  return (
    <section aria-label={`Featured: ${title}`} className="relative isolate -mx-4 overflow-hidden bg-black max-sm:h-[min(56svh,440px)] sm:mx-0 sm:aspect-[2/1] sm:max-h-[60svh] sm:rounded-2xl lg:aspect-[3/1]">
      {view?.backdrop ? (
        <img src={view.backdrop} alt="" className="absolute inset-0 -z-10 size-full object-cover object-top" />
      ) : (
        metadata.poster && <img src={thumbnailSrc(metadata.poster, 48) ?? undefined} alt="" className="absolute inset-0 -z-10 size-full scale-110 object-cover opacity-50 blur-3xl" />
      )}
      <div aria-hidden="true" className="absolute inset-0 -z-10 bg-gradient-to-t from-black via-black/30 to-black/20 sm:bg-gradient-to-r sm:from-black/85 sm:via-black/35 sm:to-transparent" />
      <div aria-hidden="true" className="absolute inset-x-0 bottom-0 -z-10 h-1/3 bg-gradient-to-t from-black/80 to-transparent" />
      <div className="absolute inset-x-0 bottom-0 flex flex-col gap-3 p-4 sm:max-w-[min(40rem,70%)] sm:p-8">
        <p className="eyebrow text-foreground/70">{feature.owned ? 'New in your library' : 'Recently added'}</p>
        <h2 className="font-display text-[28px] leading-tight sm:text-[40px]">
          {view?.logo ? (
            <>
              <img src={view.logo} alt="" className="max-h-20 max-w-[min(22rem,80%)] object-contain object-left drop-shadow-[0_2px_12px_rgb(0_0_0/60%)] sm:max-h-28" />
              <span className="sr-only">{title}</span>
            </>
          ) : (
            title
          )}
        </h2>
        {facts.length > 0 && <p className="figures flex flex-wrap gap-x-3 text-[13.5px] text-foreground/75">{facts.map((fact) => <span key={fact as string}>{fact}</span>)}</p>}
        {metadata.plot && <p className="line-clamp-2 max-w-xl text-[14px] leading-relaxed text-foreground/85 max-sm:hidden">{metadata.plot}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button asChild>
            <a href={itemLink(kind === 'movie' ? 'movies' : 'tv-shows', id)}>
              <InfoIcon data-icon="inline-start" />
              Details
            </a>
          </Button>
          <OpenInJellyfin kind={kind} id={id} />
        </div>
      </div>
    </section>
  )
}

const episodeCode = (item: JellyfinItem) => (item.season !== undefined && item.episode !== undefined ? `S${String(item.season).padStart(2, '0')}E${String(item.episode).padStart(2, '0')}` : '')

// Continue watching and Next up from the person's linked Jellyfin user; matched cards open the library title and show its state.
export function JellyfinHome({ live, movies, series }: { live: Live<JellyfinRows>; movies: Movie[]; series: Series[] }) {
  if (!live.data) return null
  const state = (item: JellyfinItem): { status?: Status; owned: boolean } => {
    const movie = item.mediaType === 'movie' ? movies.find((entry) => entry.id === item.libraryId) : undefined
    const show = item.mediaType === 'tv' ? series.find((entry) => entry.id === item.libraryId) : undefined
    if (movie) return { status: movieStatus(movie), owned: bestFile(movie) !== null }
    if (show) return { status: seriesStates[seriesStateKey(show)], owned: seriesStateKey(show) === 'current' && show.downloaded > 0 }
    return { owned: false }
  }
  // Without a public Jellyfin address an unmatched card has nowhere to open, so it is left out.
  const row = (title: string, all: JellyfinItem[], resume: boolean, items = all.filter((item) => item.libraryId || item.url)) =>
    items.length > 0 && (
      <Rail title={title} count={items.length}>
        {items.map((item) => {
          const left = item.minutesLeft ? `${item.minutesLeft} min left` : ''
          const meta = item.mediaType === 'tv' ? [episodeCode(item), resume ? left : item.episodeTitle].filter(Boolean).join(' · ') : left || (item.year ? String(item.year) : '')
          return (
            <PosterCard
              key={item.id}
              className={libraryCard}
              title={item.title}
              poster={item.image}
              kind={item.mediaType}
              {...state(item)}
              meta={<span className="figures truncate">{meta}</span>}
              progress={resume && item.progress ? { value: item.progress, label: `${item.title}: ${Math.round(item.progress)}% watched` } : undefined}
              footer={
                item.url && (
                  <Button asChild size="xs" variant="outline">
                    <a href={item.url} target="_blank" rel="noreferrer" aria-label={`Play ${[item.title, episodeCode(item)].filter(Boolean).join(' ')} in Jellyfin`}>
                      <PlayIcon data-icon="inline-start" />
                      Play in Jellyfin
                    </a>
                  </Button>
                )
              }
              onOpen={() => (item.libraryId ? open(itemLink(item.mediaType === 'movie' ? 'movies' : 'tv-shows', item.libraryId)) : window.open(item.url, '_blank', 'noopener'))}
            />
          )
        })}
      </Rail>
    )
  return (
    <>
      {live.data.error && <p className="text-[13px] text-muted-foreground">Jellyfin rows are unavailable: {live.data.error}</p>}
      {row('Continue watching', live.data.continueWatching ?? [], true)}
      {row('Next up', live.data.nextUp ?? [], false)}
    </>
  )
}

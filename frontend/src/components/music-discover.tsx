import { useCallback, useEffect, useMemo, useState } from 'react'
import { CheckIcon, Disc3Icon, PlusIcon, RefreshCwIcon, SparklesIcon, XIcon } from 'lucide-react'
import { cn } from 'cn'
import { AlbumTile } from '@/components/music-ui'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { PosterGrid } from '@/components/ui/media'
import { Poster } from '@/components/ui/poster'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  discoveryApi,
  relativeAge,
  type Recommendation,
  type RecommendationCandidate,
  type TailoredView,
} from '@/lib/discovery-api'
import { useEvents } from '@/lib/events'
import { musicApi, type Album } from '@/lib/music-api'

// Music Discover pairs MusicBrainz-verified AI album picks with unmonitored albums already in the catalog of your artists.
export function MusicDiscover({
  albums,
  canWrite,
  canRequest,
  canReadSettings,
  onOpenAlbum,
  onChanged,
}: {
  albums: Album[]
  canWrite: boolean
  canRequest: boolean
  canReadSettings: boolean
  onOpenAlbum: (album: Album) => void
  onChanged: () => void
}) {
  const { user } = useAuth()
  const userId = user?.id ?? ''
  const [tailored, setTailored] = useState<TailoredView | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [tick, setTick] = useState(0)
  const [refreshing, setRefreshing] = useState(false)
  const [acceptingKey, setAcceptingKey] = useState('')
  const [acceptedKeys, setAcceptedKeys] = useState<Record<string, boolean>>({})
  const [monitoringId, setMonitoringId] = useState('')

  const reload = useCallback(() => setTick((value) => value + 1), [])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi.musicRecommendations(controller.signal).then(
      (view) => {
        setTailored(view)
        setLoaded(true)
        setError('')
      },
      (cause) => {
        if (!controller.signal.aborted) {
          setError(errorMessage(cause))
          setLoaded(true)
        }
      },
    )
    return () => controller.abort()
  }, [userId, tick])

  useEffect(() => {
    if (!tailored?.refreshing) return
    const timer = window.setInterval(reload, 4_000)
    return () => window.clearInterval(timer)
  }, [tailored?.refreshing, reload])

  useEvents((topic) => {
    if (topic === 'recommendations' || topic === 'resync') reload()
  })

  const refresh = async () => {
    setRefreshing(true)
    try {
      const view = await discoveryApi.refreshMusicRecommendations()
      setTailored(view)
      setError('')
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setRefreshing(false)
    }
  }

  const accept = async (rec: Recommendation, candidate: RecommendationCandidate, index: number, action: 'add' | 'request') => {
    const key = `${rec.id}-${index}`
    setAcceptingKey(key)
    try {
      const result = await discoveryApi.accept(rec.id, { candidate: index, action, monitored: true })
      setAcceptedKeys((current) => ({ ...current, [key]: true }))
      setTailored((current) => (current ? { ...current, recommendation: result.recommendation } : current))
      toast(action === 'add' ? `Added ${candidate.title} to Music.` : `Requested ${candidate.title}.`, { tone: 'success' })
      onChanged()
    } catch (cause) {
      toast(`${candidate.title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setAcceptingKey('')
    }
  }

  const dismiss = async (rec: Recommendation, index: number) => {
    try {
      const updated = await discoveryApi.dismiss(rec.id, index)
      setTailored((current) => (current ? { ...current, recommendation: updated } : current))
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
  }

  const monitorAlbum = async (album: Album) => {
    setMonitoringId(album.id)
    try {
      await musicApi.monitorAlbum(album.id, true, album.profileId)
      toast(`Monitoring ${album.title}`, { tone: 'success' })
      onChanged()
    } catch (cause) {
      toast(`${album.title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setMonitoringId('')
    }
  }

  // Unmonitored catalog albums by artists already in the library, sorted newest first.
  const missingFromArtists = useMemo(
    () =>
      albums
        .filter((album) => album.size === 0 && !album.monitored && album.status === 'unmonitored')
        .sort((left, right) => right.year - left.year || left.artistName.localeCompare(right.artistName))
        .slice(0, 18),
    [albums],
  )

  const recommendation = tailored?.recommendation ?? null
  const verified = (recommendation?.candidates ?? [])
    .map((candidate, index) => ({ candidate, index }))
    .filter(({ candidate }) => candidate.verified && !candidate.dismissed && candidate.mediaType === 'music')
  const aiConfigured = Boolean(tailored?.aiConfigured)
  const isRefreshing = refreshing || Boolean(tailored?.refreshing)
  const signals = (tailored?.signals ?? []).filter(Boolean)
  const primaryAction: 'add' | 'request' | null = canWrite ? 'add' : canRequest ? 'request' : null
  const basis = signals.length > 0 ? `Based on ${signals.map((s) => s.toLowerCase()).join(', ')}` : 'Verified album suggestions from MusicBrainz'
  const age = recommendation?.createdAt ? relativeAge(recommendation.createdAt) : ''

  return (
    <div className="flex flex-col gap-10">
      <section aria-label="Recommended albums" className="flex flex-col gap-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <p className="inline-flex items-center gap-1.5 text-[12px] font-semibold text-[var(--hue-discover)]">
              <SparklesIcon aria-hidden="true" className="size-3.5" />
              Tailored by AI
            </p>
            <h2 className="mt-0.5 font-display text-[20px] tracking-[-0.02em] text-foreground sm:text-[22px]">
              Recommended albums
            </h2>
            {loaded && aiConfigured && (
              <p className="mt-0.5 text-[13px] text-muted-foreground">
                {isRefreshing && verified.length === 0 ? 'Finding albums tailored to your music library…' : [basis, age].filter(Boolean).join(' · ')}
              </p>
            )}
          </div>
          {aiConfigured && (
            <Button
              size="sm"
              variant="outline"
              disabled={isRefreshing}
              onClick={() => void refresh()}
              className="rounded-full border-white/12 bg-white/[0.03] hover:bg-white/[0.08]"
            >
              <RefreshCwIcon data-icon="inline-start" className={cn(isRefreshing && 'animate-spin')} />
              {isRefreshing ? 'Refreshing' : 'Refresh picks'}
            </Button>
          )}
        </div>

        {error && <ErrorNote onRetry={reload}>{error}</ErrorNote>}

        {!loaded || (isRefreshing && verified.length === 0) ? (
          <div role="status" aria-busy="true" className="grid gap-3.5 md:grid-cols-2 xl:grid-cols-3">
            <span className="sr-only">Loading music recommendations</span>
            {[0, 1, 2].map((item) => (
              <div key={item} className="flex gap-4 rounded-2xl border border-white/[0.08] bg-card p-3.5">
                <div className="relative size-20 shrink-0 overflow-hidden rounded-xl bg-muted">
                  <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.05] to-transparent animate-shimmer" />
                </div>
                <div className="flex-1 space-y-2 py-1">
                  <div className="h-4 w-3/4 rounded bg-muted" />
                  <div className="h-3 w-1/2 rounded bg-muted/70" />
                  <div className="h-3 w-full rounded bg-muted/60" />
                </div>
              </div>
            ))}
          </div>
        ) : !aiConfigured ? (
          <EmptyState
            compact
            title="Connect an AI provider for album picks"
            description="Configure an OpenAI-compatible provider in Connections to get MusicBrainz-verified album recommendations based on your artists and Jellyfin history."
            action={
              canReadSettings && (
                <Button asChild variant="outline">
                  <a href="#connections">Open Connections</a>
                </Button>
              )
            }
          />
        ) : verified.length > 0 && recommendation ? (
          <div className="grid gap-3.5 md:grid-cols-2 xl:grid-cols-3">
            {verified.slice(0, 6).map(({ candidate, index }) => {
              const key = `${recommendation.id}-${index}`
              const done = candidate.accepted || acceptedKeys[key]
              return (
                <article
                  key={key}
                  className="group/rec relative flex gap-4 overflow-hidden rounded-2xl border border-white/[0.08] bg-gradient-to-br from-white/[0.05] via-card to-card p-3.5 transition-all duration-200 hover:border-white/20 hover:bg-white/[0.06]"
                >
                  <div className="relative size-20 shrink-0 overflow-hidden rounded-xl bg-muted ring-1 ring-white/10">
                    <Poster src={candidate.poster} title={candidate.title} kind="music" width={96} className="absolute inset-0" />
                  </div>
                  <div className="flex min-w-0 flex-1 flex-col justify-between gap-2">
                    <div>
                      <div className="flex items-start justify-between gap-2">
                        <h3 className="truncate font-display text-[15.5px] leading-snug text-foreground" title={candidate.title}>
                          {candidate.title}
                        </h3>
                        <button
                          type="button"
                          title="Not for me"
                          aria-label={`Dismiss ${candidate.title}`}
                          onClick={() => void dismiss(recommendation, index)}
                          className="-mt-0.5 -mr-1 grid size-6 shrink-0 cursor-pointer place-items-center rounded-full text-muted-foreground opacity-0 transition-opacity hover:bg-white/10 hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/rec:opacity-100 max-lg:opacity-75"
                        >
                          <XIcon className="size-3.5" />
                        </button>
                      </div>
                      <p className="mt-0.5 truncate text-[12px] font-medium text-muted-foreground">
                        {[candidate.artist, candidate.year > 0 ? String(candidate.year) : ''].filter(Boolean).join(' · ')}
                      </p>
                      {candidate.reason && <p className="mt-1.5 line-clamp-2 text-[12.5px] leading-relaxed text-foreground/75">{candidate.reason}</p>}
                    </div>
                    <div className="flex items-center gap-2">
                      {done ? (
                        <span className="inline-flex items-center gap-1 text-[12px] font-medium text-success">
                          <CheckIcon aria-hidden="true" className="size-3.5" />
                          {primaryAction === 'add' ? 'Added' : 'Requested'}
                        </span>
                      ) : (
                        primaryAction && (
                          <Button
                            size="xs"
                            variant="outline"
                            busy={acceptingKey === key}
                            disabled={acceptingKey !== ''}
                            onClick={() => void accept(recommendation, candidate, index, primaryAction)}
                            className="h-7 rounded-full border-white/15 bg-white/[0.06] px-3 text-foreground hover:bg-white hover:text-black"
                          >
                            <PlusIcon data-icon="inline-start" />
                            {primaryAction === 'add' ? 'Add album' : 'Request'}
                          </Button>
                        )
                      )}
                    </div>
                  </div>
                </article>
              )
            })}
          </div>
        ) : (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/[0.08] bg-white/[0.02] px-5 py-4">
            <p className="text-[13px] text-muted-foreground">Generate album picks verified against MusicBrainz based on your library and listening history.</p>
            <Button size="sm" variant="outline" onClick={() => void refresh()} className="rounded-full">
              <SparklesIcon data-icon="inline-start" className="text-[var(--hue-discover)]" />
              Generate picks
            </Button>
          </div>
        )}
      </section>

      {missingFromArtists.length > 0 && (
        <section aria-label="Albums you are missing" className="flex flex-col gap-4">
          <div>
            <p className="inline-flex items-center gap-1.5 text-[12px] font-semibold text-muted-foreground">
              <Disc3Icon aria-hidden="true" className="size-3.5" />
              From artists in your library
            </p>
            <h2 className="mt-0.5 font-display text-[20px] tracking-[-0.02em] text-foreground sm:text-[22px]">
              Albums you’re missing
            </h2>
          </div>
          <PosterGrid>
            {missingFromArtists.map((album) => (
              <div key={album.id} className="flex flex-col gap-2">
                <AlbumTile
                  album={album}
                  subtitle={[album.artistName, album.year > 0 ? String(album.year) : ''].filter(Boolean).join(' · ')}
                  onOpen={() => onOpenAlbum(album)}
                />
                {canWrite && (
                  <Button
                    size="xs"
                    variant="outline"
                    busy={monitoringId === album.id}
                    disabled={monitoringId !== ''}
                    onClick={() => void monitorAlbum(album)}
                    className="w-full rounded-lg"
                  >
                    <PlusIcon data-icon="inline-start" />
                    Monitor
                  </Button>
                )}
              </div>
            ))}
          </PosterGrid>
        </section>
      )}
    </div>
  )
}

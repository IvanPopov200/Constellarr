import { useEffect, useState, type FormEvent } from 'react'
import { RefreshCwIcon, SparklesIcon, StarIcon } from 'lucide-react'
import { cn } from 'cn'
import { bestFile } from '@/components/movies-model'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { Button } from '@/components/ui/button'
import { ErrorNote } from '@/components/ui/feedback'
import { Poster } from '@/components/ui/poster'
import { errorMessage } from '@/lib/api'
import { discoveryApi, mediaTypeLabel, type WatchTonightInput, type WatchTonightResult } from '@/lib/discovery-api'
import type { Movie } from '@/lib/movies-api'
import { itemLink } from '@/lib/navigation'
import type { Series } from '@/lib/tv-api'

type Preset = { id: string; label: string; input: WatchTonightInput }

const presets: Preset[] = [
  { id: 'surprise', label: 'Surprise me', input: { mood: 'great surprise pick' } },
  { id: 'quick', label: 'Quick (<100m)', input: { mood: 'tight, engaging watch', maxMins: 100 } },
  { id: 'gripping', label: 'Gripping', input: { mood: 'tense, gripping thriller or drama' } },
  { id: 'comfort', label: 'Comfort', input: { mood: 'warm, cozy comfort watch' } },
  { id: 'mind', label: 'Mind-bending', input: { mood: 'smart, mind-bending sci-fi or mystery' } },
  { id: 'comedy', label: 'Comedy', input: { mood: 'funny, light-hearted comedy' } },
]

// Compact on-demand library picker on Home; only renders when an AI provider is configured and files are ready to watch.
export function WatchTonight({ movies, series, jellyfinLinked }: { movies: Movie[]; series: Series[]; jellyfinLinked: boolean }) {
  const hasReady = movies.some((movie) => bestFile(movie) !== null) || series.some((show) => show.downloaded > 0)
  const [configured, setConfigured] = useState(false)
  const [activePreset, setActivePreset] = useState('')
  const [prompt, setPrompt] = useState('')
  const [lastInput, setLastInput] = useState<WatchTonightInput | null>(null)
  const [result, setResult] = useState<WatchTonightResult | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!hasReady) return
    const controller = new AbortController()
    discoveryApi.aiStatus(controller.signal).then(
      (status) => setConfigured(status.configured),
      () => setConfigured(false),
    )
    return () => controller.abort()
  }, [hasReady])

  if (!hasReady || !configured) return null

  const run = async (input: WatchTonightInput, presetId = '') => {
    setActivePreset(presetId)
    setLastInput(input)
    setLoading(true)
    setError('')
    try {
      setResult(await discoveryApi.watchTonight(input))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setLoading(false)
    }
  }

  const submitPrompt = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const trimmed = prompt.trim()
    if (!trimmed) {
      void run(presets[0].input, presets[0].id)
      return
    }
    void run({ prompt: trimmed })
  }

  const picks = result?.picks ?? []

  return (
    <section aria-label="What should I watch tonight" className="flex flex-col gap-4 rounded-2xl border border-white/[0.08] bg-gradient-to-br from-white/[0.04] via-card to-card p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="inline-flex items-center gap-1.5 text-[12px] font-semibold text-[var(--hue-discover)]">
            <SparklesIcon aria-hidden="true" className="size-3.5" />
            Watch tonight
          </p>
          <h2 className="mt-0.5 font-display text-[19px] tracking-[-0.02em] text-foreground sm:text-[21px]">
            What should I watch tonight?
          </h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">
            {result
              ? result.unwatchedOnly
                ? `Picked from ${result.poolSize} unwatched titles in your library`
                : `Picked from ${result.poolSize} available titles in your library`
              : jellyfinLinked
                ? 'Choose a mood to pick from unwatched movies and series ready on your server.'
                : 'Choose a mood to pick from movies and series ready on your server.'}
          </p>
        </div>
        {lastInput && (
          <Button
            size="xs"
            variant="outline"
            disabled={loading}
            onClick={() => void run(lastInput, activePreset)}
            className="rounded-full border-white/12 bg-white/[0.03] hover:bg-white/[0.08]"
          >
            <RefreshCwIcon data-icon="inline-start" className={cn(loading && 'animate-spin')} />
            Pick again
          </Button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {presets.map((preset) => {
          const selected = activePreset === preset.id
          return (
            <button
              key={preset.id}
              type="button"
              disabled={loading}
              aria-pressed={selected}
              onClick={() => void run(preset.input, preset.id)}
              className={cn(
                'h-8 cursor-pointer rounded-full border px-3.5 text-[12.5px] font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50',
                selected
                  ? 'border-white/30 bg-white text-black'
                  : 'border-white/12 bg-white/[0.04] text-foreground/85 hover:border-white/25 hover:bg-white/[0.09] hover:text-white',
              )}
            >
              {preset.label}
            </button>
          )
        })}

        <form onSubmit={submitPrompt} className="flex min-w-[200px] flex-1 items-center gap-1.5 sm:max-w-xs">
          <input
            type="text"
            value={prompt}
            maxLength={200}
            onChange={(event) => setPrompt(event.target.value)}
            placeholder="Or describe a vibe…"
            aria-label="Describe what you feel like watching"
            className="h-8 w-full rounded-full border border-white/12 bg-white/[0.04] px-3.5 text-[12.5px] text-foreground outline-none placeholder:text-muted-foreground hover:border-white/22 focus:border-white/40 focus:bg-white/[0.08]"
          />
          <Button type="submit" size="xs" variant="outline" disabled={loading} className="h-8 shrink-0 rounded-full px-3">
            Pick
          </Button>
        </form>
      </div>

      {error && <ErrorNote onRetry={lastInput ? () => void run(lastInput, activePreset) : undefined}>{error}</ErrorNote>}

      {loading && (
        <div role="status" aria-busy="true" className="grid gap-3.5 md:grid-cols-3">
          <span className="sr-only">Picking something from your library</span>
          {[0, 1, 2].map((item) => (
            <div key={item} className="flex gap-3.5 rounded-xl border border-white/[0.08] bg-background/40 p-3">
              <div className="relative aspect-[2/3] w-16 shrink-0 overflow-hidden rounded-lg bg-muted">
                <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.05] to-transparent animate-shimmer" />
              </div>
              <div className="flex-1 space-y-2 py-1">
                <div className="h-3.5 w-3/4 rounded bg-muted" />
                <div className="h-3 w-1/2 rounded bg-muted/70" />
                <div className="h-3 w-full rounded bg-muted/60" />
              </div>
            </div>
          ))}
        </div>
      )}

      {!loading && result && picks.length === 0 && (
        <p className="text-[13px] text-muted-foreground">No available titles matched those filters. Try another mood or remove the runtime limit.</p>
      )}

      {!loading && picks.length > 0 && (
        <div className="grid gap-3.5 md:grid-cols-3">
          {picks.map((pick) => {
            const href = itemLink(pick.mediaType === 'movie' ? 'movies' : 'tv-shows', pick.libraryId)
            return (
              <article
                key={`${pick.mediaType}-${pick.libraryId}`}
                className="flex gap-3.5 rounded-xl border border-white/[0.08] bg-background/50 p-3 transition-colors hover:border-white/20"
              >
                <a
                  href={href}
                  className="relative aspect-[2/3] w-16 shrink-0 overflow-hidden rounded-lg bg-muted ring-1 ring-white/10 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <Poster src={pick.poster} title={pick.title} kind={pick.mediaType} width={96} className="absolute inset-0" />
                </a>
                <div className="flex min-w-0 flex-1 flex-col justify-between gap-2">
                  <div>
                    <a href={href} className="block truncate font-display text-[15px] leading-snug text-foreground hover:underline">
                      {pick.title}
                    </a>
                    <p className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11.5px] text-muted-foreground">
                      <span>{mediaTypeLabel(pick.mediaType)}</span>
                      {pick.year ? <span className="figures">· {pick.year}</span> : null}
                      {pick.runtime ? <span className="figures">· {pick.runtime}m</span> : null}
                      {pick.rating ? (
                        <span className="figures inline-flex items-center gap-0.5 text-foreground/80">
                          · <StarIcon aria-hidden="true" className="size-3 fill-amber-400 text-amber-400" />
                          {pick.rating.toFixed(1)}
                        </span>
                      ) : null}
                    </p>
                    {pick.reason && <p className="mt-1.5 line-clamp-2 text-[12.5px] leading-relaxed text-foreground/75">{pick.reason}</p>}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <OpenInJellyfin kind={pick.mediaType} id={pick.libraryId} size="xs" />
                    <a href={href} className="text-[12px] text-muted-foreground hover:text-foreground">
                      Details
                    </a>
                  </div>
                </div>
              </article>
            )
          })}
        </div>
      )}
    </section>
  )
}

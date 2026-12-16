import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  ArrowRightIcon,
  CheckIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ClockIcon,
  FilmIcon,
  FlameIcon,
  InfoIcon,
  PlusIcon,
  RefreshCwIcon,
  SparklesIcon,
  StarIcon,
  TvIcon,
  XIcon,
} from 'lucide-react'
import { cn } from 'cn'
import { cardAction, cardKey, cardState } from '@/components/explore-card'
import { libraryHref } from '@/components/requests-media'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Poster, thumbnailSrc } from '@/components/ui/poster'
import { ProgressBar } from '@/components/ui/progress'
import {
  mediaTypeLabel,
  relativeAge,
  requestNoteLine,
  type ExploreCard,
  type ExploreRow,
  type Permissions,
  type Recommendation,
  type RecommendationCandidate,
  type TailoredView,
} from '@/lib/discovery-api'
import { exploreHref } from '@/lib/navigation'

export type AcquireFn = (card: ExploreCard, action: 'add' | 'request', quiet?: boolean) => Promise<boolean>

const openExploreCard = (card: ExploreCard) => {
  window.location.hash = card.libraryId ? libraryHref(card.mediaType, card.libraryId) : exploreHref(card.mediaType, card.tmdbId)
}

// Upgrade TMDB list backdrops from w780 to w1280 for full-bleed hero and cinema banners.
const largeBackdrop = (src?: string) => (src ? src.replace('/api/v1/tmdb-image/w780/', '/api/v1/tmdb-image/w1280/') : '')

const serviceAccents: Record<string, { name: string; dot: string; glow: string }> = {
  netflix: { name: 'Netflix', dot: 'bg-[#e50914]', glow: 'from-[#e50914]/18' },
  'prime-video': { name: 'Prime Video', dot: 'bg-[#00a8e1]', glow: 'from-[#00a8e1]/18' },
  'disney-plus': { name: 'Disney+', dot: 'bg-[#3b82f6]', glow: 'from-[#3b82f6]/18' },
  max: { name: 'HBO Max', dot: 'bg-[#a855f7]', glow: 'from-[#a855f7]/18' },
  'apple-tv': { name: 'Apple TV+', dot: 'bg-[#f5f5f7]', glow: 'from-white/12' },
  hulu: { name: 'Hulu', dot: 'bg-[#1ce783]', glow: 'from-[#1ce783]/16' },
  'paramount-plus': { name: 'Paramount+', dot: 'bg-[#2563eb]', glow: 'from-[#2563eb]/18' },
  peacock: { name: 'Peacock', dot: 'bg-[#facc15]', glow: 'from-[#facc15]/16' },
}

function RatingChip({ rating, className }: { rating?: number; className?: string }) {
  if (!rating || !Number.isFinite(rating) || rating <= 0) return null
  return (
    <span className={cn('figures inline-flex items-center gap-1 rounded-full bg-black/55 px-2 py-0.5 text-[11.5px] font-semibold text-foreground backdrop-blur-md ring-1 ring-white/12', className)}>
      <StarIcon aria-hidden="true" className="size-3 fill-amber-400 text-amber-400" />
      {rating.toFixed(1)}
    </span>
  )
}

function CardStatusPill({ card }: { card: ExploreCard }) {
  const state = cardState(card)
  if (!state) return null
  return (
    <Badge variant={state.variant} className="bg-black/75 backdrop-blur-md ring-1 ring-white/10">
      {state.variant === 'success' && <CheckIcon aria-hidden="true" className="size-3" />}
      {state.label}
    </Badge>
  )
}

// Cinematic auto-advancing hero stage with Ken Burns motion, ambient backdrop bleed, and interactive slide dock.
export function ExploreHero({
  slides,
  eyebrow,
  permissions,
  busy,
  onAcquire,
}: {
  slides: ExploreCard[]
  eyebrow?: string
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
}) {
  const [index, setIndex] = useState(0)
  const [paused, setPaused] = useState(false)
  const active = slides[index % Math.max(slides.length, 1)]
  const count = slides.length
  const current = count > 0 ? index % count : 0

  useEffect(() => {
    if (count <= 1 || paused) return
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    const timer = window.setInterval(() => setIndex((value) => (value + 1) % count), 8500)
    return () => window.clearInterval(timer)
  }, [count, paused])

  // Warm the next slide's large backdrop in the background so switching slides feels instant.
  useEffect(() => {
    if (count <= 1) return
    const next = slides[(current + 1) % count]
    const url = largeBackdrop(next?.backdrop)
    if (!url) return
    const image = new Image()
    image.src = url
  }, [slides, current, count])

  if (!active) return null
  const key = cardKey(active)
  const action = cardAction(active, permissions)
  const state = cardState(active)
  const heroArt = largeBackdrop(active.backdrop)
  const step = (delta: number) => setIndex((value) => (value + delta + count) % count)

  return (
    <section
      aria-label="Featured showcase"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={() => setPaused(false)}
      onKeyDown={(event) => {
        if (event.key === 'ArrowRight') step(1)
        else if (event.key === 'ArrowLeft') step(-1)
      }}
      className="group/hero relative isolate -mx-4 sm:mx-0"
    >
      {/* Ambient artwork halo spilling softly beneath the stage onto the dark canvas. */}
      {(active.backdrop || active.poster) && (
        <div aria-hidden="true" className="pointer-events-none absolute -inset-x-6 -top-8 -bottom-10 -z-20 overflow-hidden opacity-75 blur-3xl">
          <img
            key={`glow-${key}`}
            src={thumbnailSrc(active.backdrop || active.poster, 48) ?? undefined}
            alt=""
            className="size-full object-cover animate-ambient-drift"
          />
          <div className="absolute inset-0 bg-gradient-to-b from-background/40 via-background/70 to-background" />
        </div>
      )}

      <div className="relative isolate overflow-hidden bg-black ring-1 ring-white/10 max-sm:min-h-[460px] sm:aspect-[16/8.6] sm:max-h-[68svh] sm:min-h-[430px] sm:rounded-3xl lg:aspect-[21/9.4]">
        {/* Layered slides crossfade smoothly; only the active slide runs the Ken Burns pan. */}
        {slides.map((slide, slideIndex) => {
          const isCurrent = slideIndex === current
          const art = largeBackdrop(slide.backdrop)
          return (
            <div
              key={cardKey(slide)}
              aria-hidden={!isCurrent}
              className={cn(
                'pointer-events-none absolute inset-0 -z-10 transition-opacity duration-700 ease-out',
                isCurrent ? 'opacity-100' : 'opacity-0',
              )}
            >
              {art ? (
                <img
                  src={art}
                  alt=""
                  loading={slideIndex === 0 ? 'eager' : 'lazy'}
                  fetchPriority={slideIndex === 0 ? 'high' : 'auto'}
                  decoding="async"
                  className={cn('size-full object-cover object-[50%_22%]', isCurrent && 'animate-ken-burns')}
                />
              ) : (
                slide.poster && (
                  <img
                    src={thumbnailSrc(slide.poster, 96) ?? undefined}
                    alt=""
                    className="size-full scale-110 object-cover opacity-55 blur-2xl"
                  />
                )
              )}
            </div>
          )
        })}

        {/* Editorial scrims guarantee high contrast across bright and dark backdrops alike. */}
        <div aria-hidden="true" className="pointer-events-none absolute inset-0 -z-10 bg-gradient-to-r from-[#0a0a0b] via-[#0a0a0b]/70 to-transparent sm:via-[#0a0a0b]/55" />
        <div aria-hidden="true" className="pointer-events-none absolute inset-0 -z-10 bg-gradient-to-t from-[#0a0a0b] via-[#0a0a0b]/25 to-black/30" />

        {/* Subtle edge arrows on desktop hover for rapid browsing. */}
        {count > 1 && (
          <>
            <button
              type="button"
              aria-label="Previous featured title"
              onClick={() => step(-1)}
              className="absolute top-1/2 left-3 z-20 hidden size-10 -translate-y-1/2 place-items-center rounded-full bg-black/45 text-foreground opacity-0 backdrop-blur-md ring-1 ring-white/15 transition-all duration-200 hover:bg-black/75 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/hero:opacity-100 sm:grid"
            >
              <ChevronLeftIcon className="size-5" />
            </button>
            <button
              type="button"
              aria-label="Next featured title"
              onClick={() => step(1)}
              className="absolute top-1/2 right-3 z-20 hidden size-10 -translate-y-1/2 place-items-center rounded-full bg-black/45 text-foreground opacity-0 backdrop-blur-md ring-1 ring-white/15 transition-all duration-200 hover:bg-black/75 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/hero:opacity-100 sm:grid"
            >
              <ChevronRightIcon className="size-5" />
            </button>
          </>
        )}

        <div className={cn('relative z-10 flex h-full flex-col justify-end gap-6 p-5 pt-16 sm:p-8 lg:flex-row lg:items-end lg:justify-between lg:p-11', count > 1 && 'sm:px-16 lg:px-16')}>
          <div key={key} className="flex max-w-xl flex-col gap-3.5 animate-reveal-up">
            <div className="flex flex-wrap items-center gap-2">
              <span className="inline-flex items-center gap-1.5 rounded-full bg-white/12 px-2.5 py-1 text-[11.5px] font-semibold tracking-wide text-foreground backdrop-blur-md ring-1 ring-white/15">
                <FlameIcon aria-hidden="true" className="size-3.5 text-signal" />
                {eyebrow ?? `#${current + 1} Trending This Week`}
              </span>
              <span className="inline-flex items-center gap-1 rounded-full bg-black/45 px-2.5 py-1 text-[11.5px] font-medium text-foreground/85 backdrop-blur-md ring-1 ring-white/10">
                {active.mediaType === 'tv' ? <TvIcon aria-hidden="true" className="size-3 text-info" /> : <FilmIcon aria-hidden="true" className="size-3 text-[var(--hue-movies)]" />}
                {mediaTypeLabel(active.mediaType)}
              </span>
              {state && <CardStatusPill card={active} />}
            </div>

            <h2 className="font-display text-[32px] leading-[1.04] tracking-[-0.03em] text-white drop-shadow-[0_4px_24px_rgb(0_0_0/75%)] sm:text-[46px] lg:text-[54px]">
              <button
                type="button"
                onClick={() => openExploreCard(active)}
                className="cursor-pointer text-left outline-none hover:text-white/90 focus-visible:underline"
              >
                {active.title}
              </button>
            </h2>

            <div className="flex flex-wrap items-center gap-2 text-[13px] text-foreground/85">
              <RatingChip rating={active.rating} />
              {active.year ? <span className="figures font-medium text-foreground/90">{active.year}</span> : null}
              {(active.genres ?? []).slice(0, 3).map((genre) => (
                <span key={genre} className="rounded-full bg-white/[0.08] px-2.5 py-0.5 text-[12px] text-foreground/85 backdrop-blur-sm ring-1 ring-white/10">
                  {genre}
                </span>
              ))}
            </div>

            {active.overview && (
              <p className="line-clamp-3 max-w-xl text-[14px] leading-relaxed text-foreground/80 sm:line-clamp-2 sm:text-[15px]">
                {active.overview}
              </p>
            )}

            <div className="flex flex-wrap items-center gap-2.5 pt-1">
              {action ? (
                <Button
                  size="lg"
                  busy={busy === key}
                  disabled={busy !== ''}
                  onClick={() => void onAcquire(active, action)}
                  className="rounded-full bg-white px-6 text-black shadow-[0_8px_30px_-8px_rgb(255_255_255/55%)] hover:bg-white/90"
                >
                  <PlusIcon data-icon="inline-start" strokeWidth={2.25} />
                  {action === 'add' ? 'Add to Library' : 'Request Title'}
                </Button>
              ) : (
                <Button
                  size="lg"
                  onClick={() => openExploreCard(active)}
                  className="rounded-full bg-white px-6 text-black hover:bg-white/90"
                >
                  {active.libraryId ? 'Open in Library' : 'View Title'}
                  <ArrowRightIcon data-icon="inline-end" />
                </Button>
              )}
              <Button
                size="lg"
                variant="outline"
                onClick={() => openExploreCard(active)}
                className="rounded-full border-white/20 bg-white/10 px-5 text-white backdrop-blur-md hover:border-white/35 hover:bg-white/18"
              >
                <InfoIcon data-icon="inline-start" />
                More Info
              </Button>
            </div>
          </div>

          {/* Interactive chapter thumbnails on wide screens; sleek progress pills on smaller screens. */}
          {count > 1 && (
            <div className="mt-4 flex shrink-0 flex-col items-start gap-2 lg:mt-0 lg:items-end">
              <div className="hidden items-center gap-1.5 xl:flex" role="tablist" aria-label="Featured titles">
                {slides.map((slide, slideIndex) => {
                  const selected = slideIndex === current
                  return (
                    <button
                      key={cardKey(slide)}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      aria-label={`Show ${slide.title}`}
                      onClick={() => setIndex(slideIndex)}
                      className={cn(
                        'group/thumb relative h-12 w-20 cursor-pointer overflow-hidden rounded-lg bg-black/60 text-left transition-all duration-300 outline-none focus-visible:ring-2 focus-visible:ring-ring 2xl:h-14 2xl:w-24',
                        selected ? 'w-24 ring-2 ring-white shadow-[0_12px_30px_-8px_rgb(0_0_0/90%)] 2xl:w-28' : 'opacity-60 ring-1 ring-white/15 hover:opacity-95',
                      )}
                    >
                      {slide.backdrop || slide.poster ? (
                        <img
                          src={thumbnailSrc(slide.backdrop || slide.poster, 120) ?? undefined}
                          alt=""
                          loading="lazy"
                          className="size-full object-cover transition-transform duration-300 group-hover/thumb:scale-105"
                        />
                      ) : (
                        <div className="size-full bg-raised" />
                      )}
                      <div className="absolute inset-0 bg-gradient-to-t from-black/85 via-black/15 to-transparent" />
                      <span className="absolute inset-x-1.5 bottom-1.5 truncate text-[10.5px] font-medium text-white/95">{slide.title}</span>
                      {selected && (
                        <span
                          key={`bar-${current}`}
                          style={{ animationPlayState: paused ? 'paused' : 'running' }}
                          className="absolute inset-x-0 bottom-0 h-0.5 origin-left bg-white animate-hero-progress"
                        />
                      )}
                    </button>
                  )
                })}
              </div>

              <div className="flex items-center gap-1.5 xl:hidden" role="tablist" aria-label="Featured titles">
                {slides.map((slide, slideIndex) => {
                  const selected = slideIndex === current
                  return (
                    <button
                      key={cardKey(slide)}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      aria-label={`Show ${slide.title}`}
                      onClick={() => setIndex(slideIndex)}
                      className={cn(
                        'relative h-1.5 cursor-pointer overflow-hidden rounded-full transition-all duration-300 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                        selected ? 'w-10 bg-white/30' : 'w-2 bg-white/30 hover:bg-white/60',
                      )}
                    >
                      {selected && (
                        <span
                          key={`pill-${current}`}
                          style={{ animationPlayState: paused ? 'paused' : 'running' }}
                          className="absolute inset-0 origin-left rounded-full bg-white animate-hero-progress"
                        />
                      )}
                    </button>
                  )
                })}
              </div>
              {heroArt && <span className="sr-only">Slide {current + 1} of {count}</span>}
            </div>
          )}
        </div>
      </div>
    </section>
  )
}

// Horizontally scrolling shelf with overlaid glass paging buttons and edge fades.
export function ExploreShelf({
  title,
  subtitle,
  eyebrow,
  action,
  count,
  lazy = false,
  children,
}: {
  title: string
  subtitle?: string
  eyebrow?: ReactNode
  action?: ReactNode
  count: number
  lazy?: boolean
  children: ReactNode
}) {
  const scroller = useRef<HTMLDivElement>(null)
  const [edges, setEdges] = useState({ start: false, end: false })

  useEffect(() => {
    const node = scroller.current
    if (!node) return
    const measure = () => setEdges({ start: node.scrollLeft > 8, end: node.scrollLeft + node.clientWidth < node.scrollWidth - 8 })
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    node.addEventListener('scroll', measure, { passive: true })
    return () => {
      observer.disconnect()
      node.removeEventListener('scroll', measure)
    }
  }, [count])

  const page = (direction: number) => {
    const node = scroller.current
    if (!node) return
    const smooth = !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    node.scrollBy({ left: direction * Math.max(320, node.clientWidth * 0.82), behavior: smooth ? 'smooth' : 'auto' })
  }

  return (
    <section aria-label={title} className={cn('group/shelf relative flex flex-col gap-3.5', lazy && 'lazy-section')}>
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          {eyebrow && <div className="mb-1">{eyebrow}</div>}
          <h2 className="font-display text-[19px] leading-tight tracking-[-0.02em] text-foreground sm:text-[22px]">{title}</h2>
          {subtitle && <p className="mt-0.5 text-[13px] text-muted-foreground">{subtitle}</p>}
        </div>
        {action && <div className="flex items-center gap-2">{action}</div>}
      </div>

      <div className="relative">
        <div
          ref={scroller}
          className="scrollbar-none -mx-4 -my-3 flex snap-x snap-mandatory scroll-px-4 gap-3.5 overflow-x-auto px-4 py-3 sm:-mx-2 sm:scroll-px-2 sm:gap-4 sm:px-2"
        >
          {children}
        </div>

        {/* Desktop floating glass arrows overlaid over the rail edges. */}
        {edges.start && (
          <button
            type="button"
            aria-label={`Scroll ${title} back`}
            onClick={() => page(-1)}
            className="absolute top-[42%] left-2 z-30 hidden size-10 -translate-y-1/2 cursor-pointer place-items-center rounded-full bg-black/75 text-white opacity-0 shadow-overlay backdrop-blur-md ring-1 ring-white/15 transition-all duration-200 hover:scale-105 hover:bg-black/90 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/shelf:opacity-100 sm:grid"
          >
            <ChevronLeftIcon className="size-5" />
          </button>
        )}
        {edges.end && (
          <button
            type="button"
            aria-label={`Scroll ${title} forward`}
            onClick={() => page(1)}
            className="absolute top-[42%] right-2 z-30 hidden size-10 -translate-y-1/2 cursor-pointer place-items-center rounded-full bg-black/75 text-white opacity-0 shadow-overlay backdrop-blur-md ring-1 ring-white/15 transition-all duration-200 hover:scale-105 hover:bg-black/90 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/shelf:opacity-100 sm:grid"
          >
            <ChevronRightIcon className="size-5" />
          </button>
        )}
      </div>
    </section>
  )
}

// Signature Top-10 ranked poster card with giant translucent numeral and hover quick-action pill.
export function RankedCard({
  card,
  rank,
  permissions,
  busy,
  onAcquire,
}: {
  card: ExploreCard
  rank: number
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
}) {
  const action = cardAction(card, permissions)
  return (
    <article className="group/rank relative flex shrink-0 snap-start items-end pl-7 sm:pl-9">
      <span
        aria-hidden="true"
        className="explore-rank pointer-events-none absolute bottom-12 -left-1 z-0 select-none font-display text-[92px] leading-[0.82] font-black tracking-[-0.06em] transition-all duration-300 group-hover/rank:scale-105 group-hover/rank:text-white/15 sm:text-[112px]"
      >
        {rank}
      </span>
      <div className="relative z-10 w-[142px] sm:w-[166px]">
        <ExplorePosterSurface card={card} permissions={permissions} busy={busy} onAcquire={onAcquire} action={action} />
      </div>
    </article>
  )
}

// Upgraded vertical poster card with hover elevation, rating pill, and instant one-click action overlay.
export function ExplorePosterCard({
  card,
  permissions,
  busy,
  onAcquire,
  className = 'w-[138px] shrink-0 snap-start sm:w-[162px]',
  delayMs = 0,
}: {
  card: ExploreCard
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
  className?: string
  delayMs?: number
}) {
  const action = cardAction(card, permissions)
  return (
    <article
      style={delayMs > 0 ? { animationDelay: `${delayMs}ms` } : undefined}
      className={cn('group/card relative min-w-0', delayMs > 0 && 'animate-reveal-up', className)}
    >
      <ExplorePosterSurface card={card} permissions={permissions} busy={busy} onAcquire={onAcquire} action={action} />
    </article>
  )
}

function ExplorePosterSurface({
  card,
  busy,
  onAcquire,
  action,
}: {
  card: ExploreCard
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
  action: 'add' | 'request' | null
}) {
  const key = cardKey(card)
  const note = requestNoteLine(card)
  const genre = card.genres?.[0]
  return (
    <>
      <div className="relative aspect-[2/3] overflow-hidden rounded-xl bg-muted ring-1 ring-white/[0.08] transition-[transform,box-shadow,border-color] duration-300 ease-[var(--ease-out-quint)] group-hover/card:-translate-y-1 group-hover/card:scale-[1.02] group-hover/card:shadow-[0_22px_44px_-18px_rgb(0_0_0/95%)] group-hover/card:ring-white/25 group-hover/rank:-translate-y-1 group-hover/rank:scale-[1.02] group-hover/rank:shadow-[0_22px_44px_-18px_rgb(0_0_0/95%)] group-hover/rank:ring-white/25 group-focus-within/card:ring-2 group-focus-within/card:ring-ring motion-reduce:transform-none">
        <Poster src={card.poster} title={card.title} kind={card.mediaType} width={192} className="absolute inset-0" />
        <button
          type="button"
          onClick={() => openExploreCard(card)}
          className="absolute inset-0 z-10 cursor-pointer outline-none"
          aria-label={`Open ${card.title}`}
        />

        {/* Top badges: rating peeks on hover; library/request state stays visible. */}
        <div className="pointer-events-none absolute inset-x-2 top-2 z-20 flex items-start justify-between gap-1">
          <div className="opacity-0 transition-opacity duration-200 group-hover/card:opacity-100 group-hover/rank:opacity-100 group-focus-within/card:opacity-100">
            <RatingChip rating={card.rating} className="px-1.5 py-0.5 text-[11px]" />
          </div>
          <CardStatusPill card={card} />
        </div>

        {/* Bottom quick-action glass strip on hover / focus (and progress bar when downloading). */}
        {card.libraryStatus === 'downloading' ? (
          <div className="absolute inset-x-0 bottom-0 z-20 bg-black/75 px-2.5 py-2 backdrop-blur-sm">
            <ProgressBar value={card.progress ?? null} label={`Downloading ${card.title}`} size="sm" />
          </div>
        ) : (
          action && (
            <div className="pointer-events-none absolute inset-x-0 bottom-0 z-20 flex items-end justify-center bg-gradient-to-t from-black/90 via-black/45 to-transparent p-2.5 pt-8 opacity-0 transition-opacity duration-200 group-hover/card:opacity-100 group-hover/rank:opacity-100 group-focus-within/card:opacity-100 max-lg:opacity-100">
              <Button
                size="xs"
                busy={busy === key}
                disabled={busy !== ''}
                onClick={(event) => {
                  event.stopPropagation()
                  void onAcquire(card, action)
                }}
                aria-label={`${action === 'add' ? 'Add' : 'Request'} ${card.title}`}
                className="pointer-events-auto h-7 w-full rounded-lg bg-white/95 text-[12px] font-semibold text-black shadow-md hover:bg-white"
              >
                <PlusIcon data-icon="inline-start" strokeWidth={2.25} />
                {action === 'add' ? 'Add' : 'Request'}
              </Button>
            </div>
          )
        )}
      </div>

      <div className="mt-2.5 min-w-0 px-0.5">
        <h3 className="truncate text-[13.5px] leading-snug font-semibold text-foreground" title={card.title}>
          {card.title}
        </h3>
        <p className="mt-0.5 flex items-center gap-1.5 truncate text-[12px] text-muted-foreground">
          {note ? (
            <span className="truncate" title={note}>{note}</span>
          ) : (
            <>
              {card.year ? <span className="figures">{card.year}</span> : null}
              <span>{genre || mediaTypeLabel(card.mediaType)}</span>
            </>
          )}
        </p>
      </div>
    </>
  )
}

// Wide 16:9 backdrop-first showcase card that breaks vertical poster monotony.
export function LandscapeCard({
  card,
  permissions,
  busy,
  onAcquire,
  className = 'w-[272px] shrink-0 snap-start sm:w-[324px]',
}: {
  card: ExploreCard
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
  className?: string
}) {
  const key = cardKey(card)
  const action = cardAction(card, permissions)
  return (
    <article className={cn('group/wide relative min-w-0', className)}>
      <div className="relative aspect-[16/9] overflow-hidden rounded-2xl bg-raised ring-1 ring-white/[0.09] transition-[transform,box-shadow,border-color] duration-300 ease-[var(--ease-out-quint)] group-hover/wide:-translate-y-1 group-hover/wide:shadow-[0_24px_48px_-20px_rgb(0_0_0/95%)] group-hover/wide:ring-white/25 group-focus-within/wide:ring-2 group-focus-within/wide:ring-ring motion-reduce:transform-none">
        {card.backdrop ? (
          <img
            src={card.backdrop}
            alt=""
            loading="lazy"
            decoding="async"
            className="absolute inset-0 size-full object-cover transition-transform duration-500 ease-out group-hover/wide:scale-105 motion-reduce:transform-none"
          />
        ) : (
          <Poster src={card.poster} title={card.title} kind={card.mediaType} width={320} className="absolute inset-0" />
        )}
        <div aria-hidden="true" className="absolute inset-0 bg-gradient-to-t from-black/92 via-black/35 to-black/15" />

        <button
          type="button"
          onClick={() => openExploreCard(card)}
          className="absolute inset-0 z-10 cursor-pointer outline-none"
          aria-label={`Open ${card.title}`}
        />

        <div className="pointer-events-none absolute inset-x-3 top-3 z-20 flex items-center justify-between gap-2">
          <RatingChip rating={card.rating} />
          <CardStatusPill card={card} />
        </div>

        <div className="pointer-events-none absolute inset-x-3.5 bottom-3 z-20 flex items-end justify-between gap-3">
          <div className="min-w-0">
            <p className="text-[11px] font-medium text-foreground/75">
              {[mediaTypeLabel(card.mediaType), card.year, card.genres?.[0]].filter(Boolean).join(' · ')}
            </p>
            <h3 className="truncate font-display text-[16px] leading-snug text-white sm:text-[17px]" title={card.title}>
              {card.title}
            </h3>
            {card.overview && <p className="mt-0.5 line-clamp-1 text-[12px] text-foreground/70">{card.overview}</p>}
          </div>
          {action && (
            <Button
              size="icon-sm"
              busy={busy === key}
              disabled={busy !== ''}
              onClick={(event) => {
                event.stopPropagation()
                void onAcquire(card, action)
              }}
              aria-label={`${action === 'add' ? 'Add' : 'Request'} ${card.title}`}
              className="pointer-events-auto shrink-0 rounded-full bg-white text-black shadow-lg hover:bg-white/90"
            >
              <PlusIcon strokeWidth={2.25} />
            </Button>
          )}
        </div>
        {card.libraryStatus === 'downloading' && (
          <div className="absolute inset-x-0 bottom-0 z-20 px-3.5 pb-1">
            <ProgressBar value={card.progress ?? null} label={`Downloading ${card.title}`} size="sm" />
          </div>
        )}
      </div>
    </article>
  )
}

// Side-by-side 2-up editorial feature banners highlighting a standout movie and a standout series.
export function DualFeatureBanners({
  items,
  permissions,
  busy,
  onAcquire,
}: {
  items: { card: ExploreCard; tag: string; accent: string }[]
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
}) {
  if (items.length === 0) return null
  return (
    <section aria-label="Editor spotlights" className="lazy-section grid gap-4 lg:grid-cols-2">
      {items.map(({ card, tag, accent }) => {
        const key = cardKey(card)
        const action = cardAction(card, permissions)
        return (
          <article
            key={key}
            className="group/duo relative isolate flex min-h-[260px] flex-col justify-end overflow-hidden rounded-2xl bg-card p-5 ring-1 ring-white/10 transition-[transform,border-color] duration-300 hover:ring-white/25 sm:min-h-[290px] sm:p-7"
          >
            {card.backdrop ? (
              <img
                src={card.backdrop}
                alt=""
                loading="lazy"
                decoding="async"
                className="absolute inset-0 -z-20 size-full object-cover object-[50%_20%] transition-transform duration-700 ease-out group-hover/duo:scale-105 motion-reduce:transform-none"
              />
            ) : (
              card.poster && <img src={thumbnailSrc(card.poster, 96) ?? undefined} alt="" className="absolute inset-0 -z-20 size-full scale-110 object-cover opacity-50 blur-2xl" />
            )}
            <div aria-hidden="true" className="absolute inset-0 -z-10 bg-gradient-to-t from-[#0a0a0b] via-[#0a0a0b]/60 to-black/15" />
            <div aria-hidden="true" className={cn('absolute inset-0 -z-10 bg-gradient-to-tr via-transparent to-transparent opacity-60', accent)} />

            <div className="relative z-10 flex flex-col gap-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="rounded-full bg-white/12 px-2.5 py-0.5 text-[11px] font-semibold tracking-wide text-white backdrop-blur-md ring-1 ring-white/15">
                  {tag}
                </span>
                <RatingChip rating={card.rating} />
                <CardStatusPill card={card} />
              </div>
              <h3 className="font-display text-[24px] leading-tight text-white sm:text-[28px]">
                <button type="button" onClick={() => openExploreCard(card)} className="cursor-pointer text-left outline-none hover:underline focus-visible:underline">
                  {card.title}
                </button>
              </h3>
              <p className="text-[12.5px] text-foreground/75">
                {[card.year, ...(card.genres ?? []).slice(0, 2)].filter(Boolean).join(' · ')}
              </p>
              {card.overview && <p className="line-clamp-2 max-w-lg text-[13.5px] leading-relaxed text-foreground/80">{card.overview}</p>}
              <div className="mt-1 flex flex-wrap items-center gap-2">
                {action && (
                  <Button
                    size="sm"
                    busy={busy === key}
                    disabled={busy !== ''}
                    onClick={() => void onAcquire(card, action)}
                    className="rounded-full bg-white px-4 text-black hover:bg-white/90"
                  >
                    <PlusIcon data-icon="inline-start" strokeWidth={2.25} />
                    {action === 'add' ? 'Add' : 'Request'}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => openExploreCard(card)}
                  className="rounded-full border-white/20 bg-black/40 text-white backdrop-blur-md hover:bg-white/15"
                >
                  Details
                </Button>
              </div>
            </div>
          </article>
        )
      })}
    </section>
  )
}

// Mid-page full-width asymmetric cinema feature banner for an upcoming or search-match spotlight.
export function CinemaFeatureBanner({
  card,
  eyebrow,
  variant = 'upcoming',
  permissions,
  busy,
  onAcquire,
}: {
  card: ExploreCard
  eyebrow: string
  variant?: 'upcoming' | 'match'
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
}) {
  const key = cardKey(card)
  const action = cardAction(card, permissions)
  const Icon = variant === 'match' ? SparklesIcon : ClockIcon
  const addLabel = variant === 'match' ? 'Add to Library' : 'Add & Monitor'
  return (
    <section
      aria-label={`${eyebrow}: ${card.title}`}
      className="group/cinema lazy-section relative isolate overflow-hidden rounded-3xl bg-card ring-1 ring-white/10"
    >
      <div className="grid items-stretch lg:grid-cols-[minmax(0,1.05fr)_minmax(0,1.25fr)]">
        <div className="relative z-10 flex flex-col justify-center gap-3.5 p-6 sm:p-9 lg:p-11">
          <div className="flex flex-wrap items-center gap-2">
            <span className={cn(
              'inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-[11.5px] font-semibold ring-1',
              variant === 'match' ? 'bg-white/10 text-white ring-white/15' : 'bg-signal/15 text-signal ring-signal/25',
            )}>
              <Icon aria-hidden="true" className="size-3.5" />
              {eyebrow}
            </span>
            <RatingChip rating={card.rating} />
            <CardStatusPill card={card} />
          </div>

          <h2 className="font-display text-[28px] leading-[1.08] tracking-[-0.025em] text-white sm:text-[38px]">
            <button type="button" onClick={() => openExploreCard(card)} className="cursor-pointer text-left outline-none hover:text-white/90 focus-visible:underline">
              {card.title}
            </button>
          </h2>

          <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted-foreground">
            {card.year ? <span className="figures font-medium text-foreground/90">{card.year}</span> : null}
            <span>{mediaTypeLabel(card.mediaType)}</span>
            {(card.genres ?? []).slice(0, 3).map((genre) => (
              <span key={genre} className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-0.5 text-[12px] text-foreground/80">
                {genre}
              </span>
            ))}
          </div>

          {card.overview && <p className="line-clamp-3 max-w-xl text-[14px] leading-relaxed text-foreground/78">{card.overview}</p>}

          <div className="mt-1 flex flex-wrap items-center gap-2.5">
            {action && (
              <Button
                busy={busy === key}
                disabled={busy !== ''}
                onClick={() => void onAcquire(card, action)}
                className="rounded-full bg-white px-5 text-black hover:bg-white/90"
              >
                <PlusIcon data-icon="inline-start" strokeWidth={2.25} />
                {action === 'add' ? addLabel : 'Request'}
              </Button>
            )}
            <Button variant="outline" onClick={() => openExploreCard(card)} className="rounded-full border-white/15 bg-white/[0.04] hover:bg-white/[0.1]">
              Explore Title
              <ArrowRightIcon data-icon="inline-end" />
            </Button>
          </div>
        </div>

        <div className="relative min-h-[220px] overflow-hidden lg:min-h-[320px]">
          {card.backdrop ? (
            <img
              src={largeBackdrop(card.backdrop)}
              alt=""
              loading="lazy"
              decoding="async"
              className="absolute inset-0 size-full object-cover object-center transition-transform duration-700 ease-out group-hover/cinema:scale-105 motion-reduce:transform-none"
            />
          ) : (
            <Poster src={card.poster} title={card.title} kind={card.mediaType} width={384} className="absolute inset-0" />
          )}
          <div aria-hidden="true" className="absolute inset-0 bg-gradient-to-t from-card via-transparent to-transparent lg:bg-gradient-to-r lg:from-card lg:via-card/30 lg:to-transparent" />
        </div>
      </div>
    </section>
  )
}

// Interactive streaming platform dock: branded pills swap an editorial lead card + rail with zero vertical bloat.
export function StreamingHub({
  rows,
  permissions,
  busy,
  onAcquire,
}: {
  rows: ExploreRow[]
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
}) {
  const [selectedId, setSelectedId] = useState('')
  const [showAll, setShowAll] = useState(false)
  if (rows.length === 0) return null

  const active = rows.find((row) => row.id === selectedId) ?? rows[0]
  const accent = serviceAccents[active.id] ?? { name: active.title.replace(/^Top on /, ''), dot: 'bg-foreground', glow: 'from-white/10' }
  const cards = active.cards ?? []
  const lead = cards[0]
  const rest = cards.slice(1)
  const leadAction = lead ? cardAction(lead, permissions) : null
  const leadKey = lead ? cardKey(lead) : ''

  return (
    <section aria-label="Top on streaming platforms" className="lazy-section flex flex-col gap-5 rounded-3xl border border-white/[0.08] bg-gradient-to-b from-white/[0.03] to-transparent p-5 sm:p-7">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="eyebrow">Streaming Pulse</p>
          <h2 className="mt-0.5 font-display text-[20px] tracking-[-0.02em] text-foreground sm:text-[24px]">
            Top across streaming services
          </h2>
        </div>
        <Button size="xs" variant="ghost" onClick={() => setShowAll((value) => !value)} className="rounded-full text-muted-foreground hover:text-foreground">
          {showAll ? 'Compact switcher' : `View all ${rows.length} services`}
        </Button>
      </div>

      {/* Branded dark-glass service switcher pills. */}
      {!showAll && (
        <div role="tablist" aria-label="Streaming services" className="scrollbar-none -mx-1 flex gap-2 overflow-x-auto px-1 pb-1">
          {rows.map((row) => {
            const info = serviceAccents[row.id]
            const isSelected = row.id === active.id
            return (
              <button
                key={row.id}
                type="button"
                role="tab"
                aria-selected={isSelected}
                onClick={() => setSelectedId(row.id)}
                className={cn(
                  'inline-flex h-9 shrink-0 cursor-pointer items-center gap-2 rounded-full border px-3.5 text-[13px] font-medium transition-all duration-200 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                  isSelected
                    ? 'border-white/30 bg-white text-black shadow-[0_6px_20px_-6px_rgb(255_255_255/50%)]'
                    : 'border-white/10 bg-white/[0.04] text-foreground/80 hover:border-white/20 hover:bg-white/[0.08] hover:text-white',
                )}
              >
                <span aria-hidden="true" className={cn('size-2 rounded-full', info?.dot ?? 'bg-foreground', isSelected && 'ring-2 ring-black/20')} />
                {info?.name ?? row.title.replace(/^Top on /, '')}
              </button>
            )
          })}
        </div>
      )}

      {showAll ? (
        <div className="flex flex-col gap-8">
          {rows.map((row) => (
            <ExploreShelf key={row.id} title={row.title} count={row.cards?.length ?? 0}>
              {(row.cards ?? []).map((card) => (
                <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={busy} onAcquire={onAcquire} />
              ))}
            </ExploreShelf>
          ))}
        </div>
      ) : (
        <div key={active.id} className="grid gap-5 animate-reveal-up xl:grid-cols-[360px_minmax(0,1fr)] xl:items-stretch">
          {lead && (
            <article className="group/lead relative isolate flex min-h-[250px] flex-col justify-end overflow-hidden rounded-2xl bg-black p-5 ring-1 ring-white/12">
              {lead.backdrop ? (
                <img
                  src={lead.backdrop}
                  alt=""
                  loading="lazy"
                  decoding="async"
                  className="absolute inset-0 -z-20 size-full object-cover transition-transform duration-700 ease-out group-hover/lead:scale-105 motion-reduce:transform-none"
                />
              ) : (
                <Poster src={lead.poster} title={lead.title} kind={lead.mediaType} width={360} className="absolute inset-0 -z-20" />
              )}
              <div aria-hidden="true" className="absolute inset-0 -z-10 bg-gradient-to-t from-black via-black/55 to-black/15" />
              <div aria-hidden="true" className={cn('absolute inset-0 -z-10 bg-gradient-to-tr via-transparent to-transparent', accent.glow)} />

              <div className="relative z-10 flex flex-col gap-2">
                <div className="flex items-center gap-2">
                  <span className="inline-flex items-center gap-1.5 rounded-full bg-black/60 px-2.5 py-0.5 text-[11px] font-semibold text-white backdrop-blur-md ring-1 ring-white/15">
                    <span aria-hidden="true" className={cn('size-1.5 rounded-full', accent.dot)} />
                    #1 on {accent.name}
                  </span>
                  <RatingChip rating={lead.rating} />
                </div>
                <h3 className="font-display text-[22px] leading-tight text-white">
                  <button type="button" onClick={() => openExploreCard(lead)} className="cursor-pointer text-left outline-none hover:underline focus-visible:underline">
                    {lead.title}
                  </button>
                </h3>
                {lead.overview && <p className="line-clamp-2 text-[12.5px] leading-relaxed text-foreground/75">{lead.overview}</p>}
                <div className="mt-1 flex items-center gap-2">
                  {leadAction && (
                    <Button
                      size="xs"
                      busy={busy === leadKey}
                      disabled={busy !== ''}
                      onClick={() => void onAcquire(lead, leadAction)}
                      className="h-8 rounded-full bg-white px-3.5 text-black hover:bg-white/90"
                    >
                      <PlusIcon data-icon="inline-start" strokeWidth={2.25} />
                      {leadAction === 'add' ? 'Add' : 'Request'}
                    </Button>
                  )}
                  <Button
                    size="xs"
                    variant="outline"
                    onClick={() => openExploreCard(lead)}
                    className="h-8 rounded-full border-white/20 bg-black/45 px-3 text-white hover:bg-white/15"
                  >
                    Details
                  </Button>
                </div>
              </div>
            </article>
          )}

          <div className="min-w-0 self-center">
            <ExploreShelf title={`More on ${accent.name}`} count={rest.length}>
              {rest.map((card, i) => (
                <ExplorePosterCard
                  key={cardKey(card)}
                  card={card}
                  permissions={permissions}
                  busy={busy}
                  onAcquire={onAcquire}
                  delayMs={Math.min(i, 6) * 35}
                />
              ))}
            </ExploreShelf>
          </div>
        </div>
      )}
    </section>
  )
}

// Integrates personalized, self-updating AI recommendations alongside curated high-rated gems right inside Explore.
export function RecommendationsShowcase({
  tailored,
  refreshing,
  onRefresh,
  onDismissCandidate,
  gems,
  permissions,
  busy,
  onAcquire,
  onAcceptCandidate,
  acceptingKey,
  acceptedKeys,
}: {
  tailored: TailoredView | null
  refreshing: boolean
  onRefresh: () => void
  onDismissCandidate: (recommendation: Recommendation, index: number) => void
  gems: ExploreCard[]
  permissions: Permissions
  busy: string
  onAcquire: AcquireFn
  onAcceptCandidate: (recommendation: Recommendation, candidate: RecommendationCandidate, index: number, action: 'add' | 'request') => void
  acceptingKey: string
  acceptedKeys: Record<string, boolean>
}) {
  const recommendation = tailored?.recommendation ?? null
  const verified = (recommendation?.candidates ?? [])
    .map((candidate, index) => ({ candidate, index }))
    .filter(({ candidate }) => candidate.verified && !candidate.dismissed && candidate.mediaType !== 'music')

  const aiConfigured = Boolean(tailored?.aiConfigured)
  const signals = (tailored?.signals ?? []).filter(Boolean)
  const primaryAction: 'add' | 'request' | null = permissions.libraryWrite ? 'add' : permissions.requestsWrite ? 'request' : null

  const showAI = aiConfigured || verified.length > 0
  if (!showAI && gems.length === 0) return null

  const basis = signals.length > 0 ? `Based on ${signals.map((s) => s.toLowerCase()).join(', ')}` : 'Personalized picks for your library'
  const age = recommendation?.createdAt ? relativeAge(recommendation.createdAt) : ''

  return (
    <section aria-label="Recommended and acclaimed" className="lazy-section flex flex-col gap-7">
      {showAI && (
        <div aria-label="Recommended for you" className="flex flex-col gap-4">
          <div className="flex flex-wrap items-end justify-between gap-3">
            <div>
              <p className="inline-flex items-center gap-1.5 text-[12px] font-semibold text-[var(--hue-discover)]">
                <SparklesIcon aria-hidden="true" className="size-3.5" />
                Tailored by AI
              </p>
              <h2 className="mt-0.5 font-display text-[20px] tracking-[-0.02em] text-foreground sm:text-[24px]">
                Recommended for you
              </h2>
              <p className="mt-0.5 text-[13px] text-muted-foreground">
                {refreshing && verified.length === 0 ? 'Personalizing picks from your watch history and library…' : [basis, age].filter(Boolean).join(' · ')}
              </p>
            </div>
            {aiConfigured && (
              <Button
                size="sm"
                variant="outline"
                disabled={refreshing}
                onClick={onRefresh}
                className="rounded-full border-white/12 bg-white/[0.03] hover:bg-white/[0.08]"
              >
                <RefreshCwIcon data-icon="inline-start" className={cn(refreshing && 'animate-spin')} />
                {refreshing ? 'Refreshing' : 'Refresh picks'}
              </Button>
            )}
          </div>

          {verified.length > 0 && recommendation ? (
            <div className="grid gap-3.5 md:grid-cols-2 xl:grid-cols-3">
              {verified.slice(0, 6).map(({ candidate, index }) => {
                const key = `${recommendation.id}-${index}`
                const done = candidate.accepted || acceptedKeys[key]
                const poster = candidate.poster || (candidate.provider === 'omdb' ? `/api/v1/movie-poster?imdbId=${encodeURIComponent(candidate.providerId)}` : '')
                const href = candidate.mediaType === 'movie' || candidate.mediaType === 'tv' ? exploreHref(candidate.mediaType, candidate.tmdbId || candidate.providerId) : ''
                return (
                  <article
                    key={key}
                    className="group/rec relative flex gap-4 overflow-hidden rounded-2xl border border-white/[0.08] bg-gradient-to-br from-white/[0.05] via-card to-card p-3.5 transition-all duration-200 hover:border-white/20 hover:bg-white/[0.06]"
                  >
                    <a
                      href={href || '#explore'}
                      className="relative aspect-[2/3] w-20 shrink-0 overflow-hidden rounded-xl bg-muted ring-1 ring-white/10 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <Poster src={poster} title={candidate.title} kind={candidate.mediaType} width={96} className="absolute inset-0" />
                    </a>
                    <div className="flex min-w-0 flex-1 flex-col justify-between gap-2">
                      <div>
                        <div className="flex items-start justify-between gap-2">
                          <a href={href || '#explore'} className="truncate font-display text-[15.5px] leading-snug text-foreground hover:underline">
                            {candidate.title}
                          </a>
                          <button
                            type="button"
                            title="Not for me"
                            aria-label={`Dismiss ${candidate.title}`}
                            onClick={() => onDismissCandidate(recommendation, index)}
                            className="-mt-0.5 -mr-1 grid size-6 shrink-0 cursor-pointer place-items-center rounded-full text-muted-foreground opacity-0 transition-opacity hover:bg-white/10 hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/rec:opacity-100 max-lg:opacity-75"
                          >
                            <XIcon className="size-3.5" />
                          </button>
                        </div>
                        <p className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11.5px] font-medium text-muted-foreground">
                          <span>{mediaTypeLabel(candidate.mediaType)}</span>
                          {candidate.year > 0 && <span className="figures">· {candidate.year}</span>}
                          {candidate.rating ? (
                            <span className="figures inline-flex items-center gap-0.5 text-foreground/80">
                              · <StarIcon aria-hidden="true" className="size-3 fill-amber-400 text-amber-400" />
                              {candidate.rating.toFixed(1)}
                            </span>
                          ) : null}
                          {candidate.genres?.[0] && <span>· {candidate.genres[0]}</span>}
                        </p>
                        {candidate.reason && <p className="mt-1.5 line-clamp-2 text-[12.5px] leading-relaxed text-foreground/75">{candidate.reason}</p>}
                      </div>
                      <div className="flex items-center gap-2">
                        {done ? (
                          <span className="inline-flex items-center gap-1 text-[12px] font-medium text-success">
                            <CheckIcon aria-hidden="true" className="size-3.5" />
                            Added
                          </span>
                        ) : (
                          primaryAction && (
                            <Button
                              size="xs"
                              variant="outline"
                              busy={acceptingKey === key}
                              disabled={acceptingKey !== ''}
                              onClick={() => onAcceptCandidate(recommendation, candidate, index, primaryAction)}
                              className="h-7 rounded-full border-white/15 bg-white/[0.06] px-3 text-foreground hover:bg-white hover:text-black"
                            >
                              <PlusIcon data-icon="inline-start" />
                              {primaryAction === 'add' ? 'Add' : 'Request'}
                            </Button>
                          )
                        )}
                        {href && (
                          <a href={href} className="text-[12px] text-muted-foreground hover:text-foreground">
                            Details
                          </a>
                        )}
                      </div>
                    </div>
                  </article>
                )
              })}
            </div>
          ) : refreshing ? (
            <div role="status" aria-busy="true" className="grid gap-3.5 md:grid-cols-2 xl:grid-cols-3">
              {[0, 1, 2].map((item) => (
                <div key={item} className="flex gap-4 rounded-2xl border border-white/[0.08] bg-card p-3.5">
                  <div className="relative aspect-[2/3] w-20 shrink-0 overflow-hidden rounded-xl bg-muted">
                    <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.05] to-transparent animate-shimmer" />
                  </div>
                  <div className="flex-1 space-y-2 py-1">
                    <div className="h-4 w-3/4 rounded bg-muted" />
                    <div className="h-3 w-1/3 rounded bg-muted/70" />
                    <div className="h-3 w-full rounded bg-muted/60" />
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/[0.08] bg-white/[0.02] px-5 py-4">
              <p className="text-[13px] text-muted-foreground">No active picks left. Generate a fresh batch tailored to your taste.</p>
              <Button size="sm" variant="outline" onClick={onRefresh} className="rounded-full">
                <SparklesIcon data-icon="inline-start" className="text-[var(--hue-discover)]" />
                Generate picks
              </Button>
            </div>
          )}
        </div>
      )}

      {gems.length > 0 && (
        <ExploreShelf
          title="Critically Acclaimed"
          subtitle="Highest-rated titles making waves right now"
          count={gems.length}
        >
          {gems.map((card) => (
            <ExplorePosterCard key={cardKey(card)} card={card} permissions={permissions} busy={busy} onAcquire={onAcquire} />
          ))}
        </ExploreShelf>
      )}
    </section>
  )
}

// Glossy cinema skeleton for cold visits before cached data exists.
export function ExploreSkeleton() {
  return (
    <div role="status" aria-busy="true" className="flex flex-col gap-8">
      <span className="sr-only">Loading Explore</span>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex gap-2">
          {[72, 84, 72, 92, 80].map((width, index) => (
            <div key={index} style={{ width }} className="relative h-9 overflow-hidden rounded-full bg-muted">
              <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.06] to-transparent animate-shimmer" />
            </div>
          ))}
        </div>
        <div className="relative h-9 w-full overflow-hidden rounded-full bg-muted sm:w-72">
          <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.06] to-transparent animate-shimmer" />
        </div>
      </div>

      <div className="relative -mx-4 h-[440px] overflow-hidden bg-card sm:mx-0 sm:aspect-[21/9.4] sm:h-auto sm:max-h-[68svh] sm:rounded-3xl">
        <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.04] to-transparent animate-shimmer" />
        <div className="absolute inset-x-0 bottom-0 flex max-w-xl flex-col gap-3 p-6 sm:p-11">
          <div className="h-6 w-40 rounded-full bg-white/[0.08]" />
          <div className="h-11 w-3/4 rounded-xl bg-white/[0.09]" />
          <div className="h-4 w-full rounded bg-white/[0.06]" />
          <div className="mt-2 flex gap-2.5">
            <div className="h-11 w-36 rounded-full bg-white/[0.12]" />
            <div className="h-11 w-28 rounded-full bg-white/[0.07]" />
          </div>
        </div>
      </div>

      <div className="flex flex-col gap-3.5">
        <div className="h-6 w-44 rounded bg-muted" />
        <div className="flex gap-4 overflow-hidden">
          {Array.from({ length: 8 }, (_, index) => (
            <div key={index} className="w-[142px] shrink-0 sm:w-[166px]">
              <div className="relative aspect-[2/3] overflow-hidden rounded-xl bg-muted">
                <div className="absolute inset-0 bg-gradient-to-r from-transparent via-white/[0.05] to-transparent animate-shimmer" />
              </div>
              <div className="mt-2.5 h-3.5 w-3/4 rounded bg-muted" />
              <div className="mt-1.5 h-3 w-1/2 rounded bg-muted/70" />
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

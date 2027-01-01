import { useEffect, useState } from 'react'
import { CheckIcon, RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { releaseProtocolOptions, releaseSourceFacts, useReleaseProtocol } from '@/lib/release-protocol'
import { formatAge, formatBytes } from '@/lib/format'
import { ReleaseName } from '@/components/download-row'
import { rejectedSummary } from '@/components/movies-model'
import { sentence } from '@/components/torrents-shared'
import { availableFiles, formatEpisodeCode, queueHref, strings } from '@/components/tv-shared'
import { tvApi, type Episode, type Target, type TvRelease } from '@/lib/tv-api'
import { cn } from 'cn'

function targetLabel(target: Target) {
  if (target.season < 0) return 'Whole series'
  if (target.episode > 0) return formatEpisodeCode(target.season, target.episode)
  return target.season === 0 ? 'Specials' : `Season ${target.season}`
}

function ReleaseSkeleton() {
  return (
    <div role="status" aria-busy="true" className="divide-y divide-border">
      <span className="sr-only">Searching indexers</span>
      {Array.from({ length: 5 }, (_, index) => (
        <div key={index} className="flex items-center gap-4 py-3.5">
          <div className="flex-1 space-y-2">
            <Skeleton className="h-3.5 w-4/5" />
            <Skeleton className="h-3 w-2/5" />
          </div>
          <Skeleton className="h-8 w-24 rounded-lg" />
        </div>
      ))}
    </div>
  )
}

export function ReleaseDialog({
  open = true,
  active,
  seriesId,
  seriesTitle,
  target: initial,
  seasons,
  episodes,
  onClose,
  onGrabbed,
}: {
  open?: boolean
  active: boolean
  seriesId: string
  seriesTitle: string
  target: Target
  // Requested seasons the picker switches between.
  seasons?: number[]
  // The series' current episodes, so an import of a grabbed release refreshes the list.
  episodes?: Episode[] | null
  onClose: () => void
  onGrabbed?: (seriesId: string) => void
}) {
  const [target, setTarget] = useState(initial)
  const [releases, setReleases] = useState<TvRelease[] | null>(null)
  const [searching, setSearching] = useState(true)
  const [error, setError] = useState('')
  const [grabbing, setGrabbing] = useState('')
  const [grabbed, setGrabbed] = useState<Set<string>>(new Set())
  const [rowError, setRowError] = useState<{ id: string; message: string } | null>(null)
  const [show, setShow] = useState<'allowed' | 'all'>('allowed')
  const [attempt, setAttempt] = useState(0)
  const { season, episode } = target
  const files = (episodes ?? [])
    .filter((item) => season < 0 || (item.season === season && (episode <= 0 || item.number === episode)))
    .flatMap((item) => availableFiles(item).map((file) => file.path))
    .join('|')
  const { can } = useAuth()
  // The queue pages need downloads.read; without it the link would only redirect to the overview.
  const canReadQueue = can(accessPermissions.downloadsRead)

  const search = () => {
    setSearching(true)
    setError('')
    setRowError(null)
    setAttempt((value) => value + 1)
  }

  // Every entry point is an explicit "search releases", so the query starts on open.
  useEffect(() => {
    const controller = new AbortController()
    tvApi
      .search(seriesId, { season, episode }, controller.signal)
      .then((found) => {
        if (controller.signal.aborted) return
        setReleases(found)
        setGrabbed(new Set())
      })
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
      .finally(() => !controller.signal.aborted && setSearching(false))
    return () => controller.abort()
  }, [seriesId, season, episode, attempt, files])

  const grab = async (release: TvRelease) => {
    setGrabbing(release.id)
    setRowError(null)
    try {
      // The backend decision is the only source of overrides; rejected releases are confirmed first.
      await tvApi.grab(seriesId, { ...target, releaseId: release.id, override: !release.decision.allowed })
      setGrabbed((previous) => new Set(previous).add(release.id))
      onGrabbed?.(seriesId)
      const quality = release.decision.details.quality
      toast(`Queued ${[seriesTitle, target.season >= 0 && targetLabel(target)].filter(Boolean).join(' ')}${quality ? ` · ${quality}` : ''}`, {
        tone: 'success',
        action: canReadQueue ? { label: 'View', run: () => (window.location.hash = queueHref(release.protocol)) } : undefined,
      })
    } catch (cause) {
      setRowError({ id: release.id, message: errorMessage(cause) })
      throw cause
    } finally {
      setGrabbing('')
    }
  }

  const { filtered: all, mixed, protocol, setProtocol } = useReleaseProtocol(releases)
  const allowedCount = all.filter((release) => release.decision.allowed).length
  const shown = show === 'allowed' && allowedCount > 0 ? all.filter((release) => release.decision.allowed) : all

  return (
    <DialogShell
      open={active && open}
      size="lg"
      title={`${seriesTitle || 'Series'} · ${targetLabel(target)}`}
      onClose={onClose}
      bodyClassName="py-2"
      footer={
        <>
          {all.length > 0 && allowedCount > 0 && allowedCount < all.length && (
            <Segmented
              size="sm"
              label="Show releases"
              value={show}
              onChange={setShow}
              className="mr-auto"
              options={[
                { value: 'allowed', label: 'Allowed', count: allowedCount },
                { value: 'all', label: 'All', count: all.length },
              ]}
            />
          )}
          <Button variant="outline" size="sm" disabled={searching} onClick={search}>
            {searching ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
            Search again
          </Button>
        </>
      }
    >
      {seasons && seasons.length > 1 && (
        <Segmented
          size="sm"
          label="Requested season"
          value={String(season)}
          onChange={(value) => {
            // Choosing the season already shown would clear its releases without searching again.
            if (Number(value) === season) return
            setTarget({ season: Number(value), episode: 0 })
            setReleases(null)
            setSearching(true)
            setError('')
          }}
          options={seasons.map((number) => ({ value: String(number), label: `Season ${number}` }))}
          className="my-2"
        />
      )}
      {error ? (
        <ErrorNote onRetry={search} className="my-3">{error}</ErrorNote>
      ) : releases === null ? (
        <ReleaseSkeleton />
      ) : all.length === 0 ? (
        <EmptyState compact title="No releases found" description="Your indexers returned nothing for this search. Try again later." />
      ) : (
        <>
        {mixed && <Segmented size="sm" label="Release protocol" value={protocol} onChange={setProtocol} options={releaseProtocolOptions} className="my-2" />}
        {allowedCount === 0 && <p className="pt-3 pb-1 text-[13px] text-muted-foreground">{rejectedSummary(all)}</p>}
        <ul className={cn('divide-y divide-border transition-opacity duration-200', searching && 'opacity-50')} aria-busy={searching}>
          {shown.map((release, index) => {
            const decision = release.decision
            const reasons = strings(decision.reasons)
            const covers = (release.episodeIds ?? []).length
            const done = grabbed.has(release.id)
            const facts = [
              decision.details.quality,
              formatBytes(release.size),
              formatAge(release.published),
              ...releaseSourceFacts(release),
              release.pack ? `Season pack${covers > 1 ? ` · ${covers} episodes` : ''}` : '',
              decision.details.hdr,
              decision.details.proper ? 'Proper' : '',
            ].filter(Boolean)
            const unavailable = !decision.allowed && !release.overridable
            const label = done ? 'Queued' : unavailable ? 'Unavailable' : decision.allowed ? 'Download' : 'Download anyway'
            const button = (
              <Button
                size="sm"
                variant={done ? 'ghost' : decision.allowed && index === 0 ? 'default' : 'outline'}
                disabled={grabbing !== '' || done || unavailable}
                aria-label={`${label} ${release.title}`}
                onClick={decision.allowed ? () => void grab(release).catch(() => {}) : undefined}
                className="min-w-28"
              >
                {grabbing === release.id ? <Spinner className="text-current" /> : done ? <CheckIcon data-icon="inline-start" /> : null}
                {label}
              </Button>
            )
            return (
              <li key={release.id} className="flex flex-col gap-2.5 py-3 sm:flex-row sm:items-center sm:gap-4">
                <div className="min-w-0 flex-1">
                  <p className="text-[13px] leading-snug font-medium [overflow-wrap:anywhere]" title={release.title}>
                    <ReleaseName text={release.title} />
                  </p>
                  <p className="figures mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-muted-foreground sm:gap-x-2 sm:[&>*+*]:before:mr-2 sm:[&>*+*]:before:text-faint-foreground sm:[&>*+*]:before:content-['·']">
                    {facts.map((fact) => (
                      <span key={fact}>{fact}</span>
                    ))}
                    {decision.upgrade && <span className="text-info">Upgrade</span>}
                  </p>
                  {reasons.length > 0 && <p className="mt-1 text-xs text-muted-foreground first-letter:uppercase">{reasons.join(' · ')}</p>}
                  {rowError?.id === release.id && (
                    <p role="alert" className="mt-1 text-xs text-destructive">
                      {rowError.message}
                    </p>
                  )}
                </div>
                <div className="shrink-0 max-sm:self-end">
                  {decision.allowed || done || unavailable ? (
                    button
                  ) : (
                    <ConfirmDialog
                      trigger={button}
                      tone="default"
                      title="Download this release anyway?"
                      description={`${reasons.map(sentence).join('. ') || 'It is not allowed by the quality profile'}.${files ? ' Once imported, it replaces any file these episodes already have, which is permanently deleted.' : ''}`}
                      confirmLabel="Download anyway"
                      onConfirm={() => grab(release)}
                    />
                  )}
                </div>
              </li>
            )
          })}
        </ul>
        </>
      )}
    </DialogShell>
  )
}

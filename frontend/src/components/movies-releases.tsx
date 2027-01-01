import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { CheckIcon, DownloadIcon, RefreshCwIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { bestFile, formatDateTime, pluralize, rejectedSummary, strings, useLoad } from '@/components/movies-model'
import { sentence } from '@/components/torrents-shared'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes, timestamp } from '@/lib/format'
import { releaseProtocolOptions, releaseSourceFacts, useReleaseProtocol } from '@/lib/release-protocol'
import { moviesApi, type Movie, type MovieRelease } from '@/lib/movies-api'

// One release: the raw name, a line of facts, an optional note, and its action.
export function ReleaseRow({ title, facts, note, action }: { title: string; facts: ReactNode[]; note?: ReactNode; action: ReactNode }) {
  return (
    <li className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
      <div className="min-w-0 flex-1 basis-64">
        <p className="text-[13.5px] leading-snug font-medium [overflow-wrap:anywhere]">{title}</p>
        <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12.5px] text-muted-foreground">
          {facts.filter(Boolean).map((fact, index) => (
            <span key={index} className="inline-flex items-center gap-2">
              {index > 0 && <span aria-hidden="true" className="text-faint-foreground">·</span>}
              {fact}
            </span>
          ))}
        </p>
        {note && <p className="mt-1 text-[12.5px] leading-relaxed text-muted-foreground">{note}</p>}
      </div>
      <div className="shrink-0">{action}</div>
    </li>
  )
}

export function ReleaseAge({ published }: { published: string }) {
  if (timestamp(published) === null) return 'unknown age'
  return (
    <time dateTime={published} title={formatDateTime(published)}>
      {formatAge(published)}
    </time>
  )
}

// The icon becomes a spinner while busy; once queued the button gives way to plain text so it cannot grab twice.
export function DownloadButton({ state, label = 'Download', disabled, ...props }: { state: 'idle' | 'busy' | 'done'; label?: string } & React.ComponentProps<typeof Button>) {
  if (state === 'done')
    return (
      <span className="inline-flex h-8 items-center gap-1.5 text-[13px] text-muted-foreground">
        <CheckIcon aria-hidden="true" className="size-[15px] text-success" />
        Queued
      </span>
    )
  return (
    <Button variant="outline" size="sm" {...props} disabled={disabled || state === 'busy'}>
      {state === 'busy' ? <Spinner className="text-current" /> : <DownloadIcon data-icon="inline-start" />}
      {label}
    </Button>
  )
}

type Order = 'best' | 'size' | 'newest'

export function MovieReleases({ movie, onGrabbed }: { movie: Movie; onGrabbed: (id: string) => void }) {
  const { data: releases, error, loading: searching, reload } = useLoad((signal) => moviesApi.searchReleases(movie.id, signal), movie.id)
  const [order, setOrder] = useState<Order>('best')
  const { filtered, mixed, protocol, setProtocol } = useReleaseProtocol(releases)
  const [showRejected, setShowRejected] = useState(false)
  const [grabbing, setGrabbing] = useState('')
  const [queued, setQueued] = useState<Set<string>>(new Set())

  const sorted = useMemo(() => {
    const list = [...filtered]
    if (order === 'size') list.sort((a, b) => b.size - a.size)
    if (order === 'newest') list.sort((a, b) => (timestamp(b.published) ?? -Infinity) - (timestamp(a.published) ?? -Infinity))
    return list
  }, [filtered, order])
  const allowed = sorted.filter((release) => release.decision.allowed)
  const rejected = sorted.filter((release) => !release.decision.allowed)
  const current = bestFile(movie)

  const grab = async (release: MovieRelease) => {
    setGrabbing(release.id)
    try {
      await moviesApi.grab(movie.id, release.id, !release.decision.allowed)
      setQueued((previous) => new Set(previous).add(release.id))
      onGrabbed(movie.id)
      const href = release.protocol === 'torrent' ? '#torrents' : '#usenet'
      toast('Download queued', { tone: 'success', action: { label: 'View', run: () => (window.location.hash = href) } })
    } catch (cause) {
      toast(`Could not queue the release. ${errorMessage(cause)}`, { tone: 'error' })
      throw cause
    } finally {
      setGrabbing('')
    }
  }

  const row = (release: MovieRelease) => {
    const decision = release.decision
    const details = decision.details
    const state = queued.has(release.id) ? 'done' : grabbing === release.id ? 'busy' : 'idle'
    const reasons = strings(decision.reasons)
    return (
      <ReleaseRow
        key={release.id}
        title={release.title}
        facts={[
          details.quality && <span className="font-medium text-foreground/90">{details.quality}</span>,
          decision.upgrade && <span className="text-info">Upgrade</span>,
          formatBytes(release.size),
          <ReleaseAge published={release.published} />,
          ...releaseSourceFacts(release),
          decision.score !== 0 && `Score ${decision.score}`,
        ]}
        note={reasons.length > 0 && reasons.map(sentence).join('. ')}
        action={
          decision.allowed || state !== 'idle' ? (
            <DownloadButton state={state} disabled={grabbing !== ''} aria-label={`Download ${release.title}`} onClick={() => void grab(release).catch(() => undefined)} />
          ) : !release.overridable ? (
            <Button variant="ghost" size="sm" className="max-sm:-ml-3 sm:-mr-3" disabled aria-label={`Unavailable ${release.title}`}>Unavailable</Button>
          ) : (
            <ConfirmDialog
              tone="default"
              title="Download this release anyway?"
              description={`${reasons.map(sentence).join('. ') || 'It is not allowed by the quality profile'}.${current ? ' Once imported, it replaces the current file, which is permanently deleted.' : ''}`}
              confirmLabel="Download anyway"
              onConfirm={() => grab(release)}
              trigger={<Button variant="ghost" size="sm" className="max-sm:-ml-3 sm:-mr-3" disabled={grabbing !== ''} aria-label={`Download ${release.title} anyway`}>Download anyway</Button>}
            />
          )
        }
      />
    )
  }

  return (
    <div className="space-y-3" aria-busy={searching}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <p className="figures mr-auto text-[13px] text-muted-foreground">
          {current ? <>Current file <span className="text-foreground/90">{current.quality || 'unknown quality'}</span> · {formatBytes(current.size)}</> : releases && !searching ? pluralize(sorted.length, 'release') : 'Searching indexers…'}
        </p>
        {releases && releases.length > 1 && (
          <Segmented size="sm" label="Order" value={order} onChange={setOrder} options={[{ value: 'best', label: 'Best' }, { value: 'size', label: 'Largest' }, { value: 'newest', label: 'Newest' }]} />
        )}
        <Button variant="ghost" size="sm" disabled={searching} onClick={reload} aria-label="Search again" className="max-sm:px-2">
          {searching ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
          <span className="max-sm:hidden">Search again</span>
        </Button>
      </div>

      {mixed && (
        <Segmented size="sm" label="Release protocol" value={protocol} onChange={setProtocol} options={releaseProtocolOptions} />
      )}

      {error && !searching ? (
        <ErrorNote onRetry={reload}>{error}</ErrorNote>
      ) : searching ? (
        <ul role="status" aria-label="Searching indexers" className="divide-y divide-border border-t border-border">
          {[0, 1, 2, 3, 4].map((item) => (
            <li key={item} className="flex items-start gap-4 py-3">
              <div className="flex-1 space-y-2 pt-0.5">
                <Skeleton className={cn('h-3.5', item % 2 ? 'w-2/3' : 'w-5/6')} />
                <Skeleton className="h-3 w-2/5" />
              </div>
              <Skeleton className="h-8 w-[108px] rounded-lg" />
            </li>
          ))}
        </ul>
      ) : sorted.length === 0 ? (
        <EmptyState compact title="No releases found" description="No indexer returned a release for this movie. Search again later." />
      ) : (
        <>
          {allowed.length > 0 ? (
            <ul className="divide-y divide-border border-t border-border">{allowed.map(row)}</ul>
          ) : (
            <p className="border-t border-border pt-3 text-[13px] text-muted-foreground">
              {rejectedSummary(rejected)}
            </p>
          )}
          {rejected.length > 0 && (
            <div>
              <Button variant="ghost" size="sm" className="-ml-2" aria-expanded={showRejected || allowed.length === 0} onClick={() => setShowRejected(!showRejected)} hidden={allowed.length === 0}>
                {showRejected ? 'Hide' : 'Show'} {pluralize(rejected.length, 'rejected release')}
              </Button>
              {(showRejected || allowed.length === 0) && <ul className="divide-y divide-border border-t border-border opacity-90">{rejected.map(row)}</ul>}
            </div>
          )}
        </>
      )}
    </div>
  )
}

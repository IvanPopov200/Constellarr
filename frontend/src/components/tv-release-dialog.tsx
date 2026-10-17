import { useEffect, useRef, useState } from 'react'
import { DownloadIcon, SearchIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton, Spinner } from '@/components/ui/feedback'
import { ListCard } from '@/components/tv-ui'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { formatEpisodeCode, queueHref, queueLabel, strings } from '@/components/tv-shared'
import { tvApi, type Target, type TvRelease } from '@/lib/tv-api'

function targetLabel(target: Target) {
  if (target.season < 0) return 'Whole series'
  if (target.episode > 0) return formatEpisodeCode(target.season, target.episode)
  return `Season ${target.season} pack`
}

export function ReleaseDialog({
  active,
  seriesId,
  seriesTitle,
  target,
  onClose,
  onGrabbed,
}: {
  active: boolean
  seriesId: string
  seriesTitle: string
  target: Target
  onClose: () => void
  onGrabbed?: (seriesId: string) => void
}) {
  const [releases, setReleases] = useState<TvRelease[] | null>(null)
  const [searching, setSearching] = useState(false)
  const [grabbing, setGrabbing] = useState('')
  const [confirmId, setConfirmId] = useState('')
  const [error, setError] = useState('')
  const [queued, setQueued] = useState<{ title: string; protocol: string } | null>(null)
  const controller = useRef<AbortController | null>(null)
  const { can } = useAuth()
  // The queue pages need downloads.read; without it the link would only redirect to the overview.
  const canReadQueue = can(accessPermissions.downloadsRead)

  useEffect(() => () => controller.current?.abort(), [])

  // Opening the dialog never queries indexers; only an explicit search does.
  const search = () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setSearching(true)
    setReleases(null)
    setError('')
    setQueued(null)
    setConfirmId('')
    tvApi
      .search(seriesId, target, request.signal)
      .then((found) => {
        if (!request.signal.aborted) setReleases(found)
      })
      .catch((cause) => {
        if (!request.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!request.signal.aborted) setSearching(false)
      })
  }

  const grab = async (release: TvRelease) => {
    // The backend decision is the only source of overrides; rejected releases need an extra confirmation.
    const override = !release.decision.allowed
    setGrabbing(release.id)
    setError('')
    setQueued(null)
    try {
      await tvApi.grab(seriesId, { ...target, releaseId: release.id, override })
      setConfirmId('')
      setQueued({ title: release.title, protocol: release.protocol ?? '' })
      onGrabbed?.(seriesId)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setGrabbing('')
    }
  }

  const allowed = (releases ?? []).filter((release) => release.decision.allowed).length

  return (
    <DialogShell
      open={active}
      size="lg"
      title="Search releases"
      description={
        <>
          {seriesTitle || 'Series'} · <span className="font-mono text-xs">{targetLabel(target)}</span>
        </>
      }
      onClose={onClose}
      footer={
        <>
          <p role="status" className="mr-auto text-[13px] text-muted-foreground tabular-nums">
            {releases !== null && releases.length > 0 && `${releases.length} releases, ${allowed} allowed by the profile`}
          </p>
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
          <Button
            variant={releases === null ? 'default' : 'outline'}
            disabled={searching}
            aria-label={`Search releases for ${seriesTitle || 'series'} ${targetLabel(target)}`}
            onClick={search}
          >
            {searching ? <Spinner className="text-current" /> : <SearchIcon data-icon="inline-start" />}
            {searching ? 'Searching…' : releases === null ? 'Search indexers' : 'Search again'}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {queued && (
          <Callout
            tone="success"
            title="Download queued"
            action={
              canReadQueue && (
                <Button asChild size="sm" variant="outline">
                  <a href={queueHref(queued.protocol)} aria-label={`View the queued download in ${queueLabel(queued.protocol)}`}>
                    View download
                  </a>
                </Button>
              )
            }
          >
            <span className="break-words">{queued.title}</span>
          </Callout>
        )}
        {error && <ErrorNote onRetry={search}>{error}</ErrorNote>}
        {searching && releases === null && !error && (
          <div aria-busy="true" className="space-y-3">
            <LoadingState>Searching indexers…</LoadingState>
            <Skeleton className="h-24 w-full rounded-xl" />
            <Skeleton className="h-24 w-full rounded-xl" />
          </div>
        )}
        {!searching && releases === null && !error && (
          <EmptyState
            icon={SearchIcon}
            title="Ready to search"
            description="Nothing is searched until you choose Search indexers. Results show size, age, and whether your quality profile allows each release. Nothing downloads until you pick one."
          />
        )}
        {releases !== null && releases.length === 0 && !searching && (
          <EmptyState
            icon={SearchIcon}
            title="No releases matched"
            description="Try again later, or search a different season or episode."
          />
        )}
        {releases !== null && releases.length > 0 && (
          <ListCard>
            {releases.map((release) => {
              const decision = release.decision
              const details = [
                decision.details.resolution ? `${decision.details.resolution}p` : '',
                decision.details.source,
                decision.details.codec,
                decision.details.audio,
                decision.details.hdr,
                decision.details.group,
                decision.details.edition,
                decision.details.proper ? 'Proper' : '',
                decision.details.language,
              ].filter(Boolean)
              const reasons = strings(decision.reasons)
              const matched = (release.episodeIds ?? []).length
              const busy = grabbing === release.id
              return (
                <li key={release.id} className="grid gap-x-4 gap-y-3 px-4 py-3.5 sm:grid-cols-[minmax(0,1fr)_auto]">
                  <div className="min-w-0 space-y-2">
                    <p className="text-[13px] leading-snug font-semibold break-words">{release.title}</p>
                    <div className="flex flex-wrap items-center gap-1.5">
                      {decision.details.quality && <Badge variant="info">{decision.details.quality}</Badge>}
                      <Badge variant={decision.allowed ? 'success' : 'destructive'}>{decision.allowed ? 'Allowed' : 'Rejected'}</Badge>
                      {decision.upgrade && <Badge variant="default">Upgrade</Badge>}
                      {release.pack && <Badge variant="neutral">Season pack</Badge>}
                      <Badge variant="outline">{release.protocol === 'torrent' ? 'Torrent' : 'Usenet'}</Badge>
                      {details.map((detail) => (
                        <Badge key={detail} variant="neutral">
                          {detail}
                        </Badge>
                      ))}
                    </div>
                    <p className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
                      <span className="font-mono text-foreground/85 tabular-nums">{formatBytes(release.size)}</span>
                      <time dateTime={release.published} title={new Date(release.published).toLocaleString()}>
                        {formatAge(release.published)}
                      </time>
                      {release.source && <span>{release.source}</span>}
                      {release.protocol === 'torrent' && release.seeders !== undefined && <span className="tabular-nums">{release.seeders} seeders</span>}
                      {matched > 1 && <span className="tabular-nums">Covers {matched} episodes</span>}
                      <span className="tabular-nums">Score {decision.score}</span>
                    </p>
                    {reasons.length > 0 && (
                      <ul className="space-y-0.5 text-xs text-warning">
                        {reasons.map((reason, index) => (
                          <li key={`${reason}-${index}`}>{reason}</li>
                        ))}
                      </ul>
                    )}
                  </div>
                  {confirmId !== release.id && (
                    <div>
                      <Button
                        size="sm"
                        variant={decision.allowed ? 'default' : 'outline'}
                        disabled={busy}
                        aria-label={decision.allowed ? `Download release ${release.title}` : `Download rejected release ${release.title} anyway`}
                        onClick={() => (decision.allowed ? void grab(release) : setConfirmId(release.id))}
                      >
                        {busy ? <Spinner className="text-current" /> : <DownloadIcon data-icon="inline-start" />}
                        {decision.allowed ? 'Download' : 'Download anyway'}
                      </Button>
                    </div>
                  )}
                  {confirmId === release.id && (
                    <Callout
                      tone="warning"
                      title="Override the quality profile?"
                      className="sm:col-span-2"
                      action={
                        <>
                          <Button
                            size="sm"
                            variant="destructive"
                            disabled={busy}
                            aria-label={`Confirm downloading rejected release ${release.title}`}
                            onClick={() => void grab(release)}
                          >
                            {busy ? <Spinner className="text-current" /> : <DownloadIcon data-icon="inline-start" />}
                            Confirm override
                          </Button>
                          <Button size="sm" variant="ghost" onClick={() => setConfirmId('')}>
                            Cancel
                          </Button>
                        </>
                      }
                    >
                      This release was rejected. Download it anyway?
                    </Callout>
                  )}
                </li>
              )
            })}
          </ListCard>
        )}
      </div>
    </DialogShell>
  )
}

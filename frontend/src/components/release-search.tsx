import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { SearchInput } from '@/components/ui/search-input'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { pluralize } from '@/components/movies-model'
import { DownloadButton, ReleaseAge, ReleaseRow } from '@/components/movies-releases'
import { api, errorMessage, type Job, type Release } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatBytes } from '@/lib/format'
import { releaseProtocolOptions, releaseSourceFacts, useReleaseProtocol } from '@/lib/release-protocol'
import type { TorrentJob } from '@/lib/torrents-api'

type SearchState = { status: 'idle' } | { status: 'loading'; query: string } | { status: 'error'; message: string; query: string } | { status: 'ready'; query: string; releases: Release[] }

const jobLabels: Partial<Record<Job['status'] | TorrentJob['status'], string>> = { completed: 'Downloaded', seeding: 'Seeding', failed: 'Failed', cancelled: 'Cancelled' }

export function ReleaseSearch({ jobs, torrents, onDownload }: { jobs: Job[]; torrents: TorrentJob[]; onDownload: (release: Release) => Promise<void> }) {
  const [query, setQuery] = useState('')
  const [state, setState] = useState<SearchState>({ status: 'idle' })
  const [pendingId, setPendingId] = useState<string | null>(null)
  const [queued, setQueued] = useState<Set<string>>(new Set())
  const { filtered, mixed, protocol, setProtocol } = useReleaseProtocol(state.status === 'ready' ? state.releases : null)
  const { can } = useAuth()
  const canDownload = can(accessPermissions.downloadsWrite)
  const controller = useRef<AbortController | null>(null)
  const jobStatus = useMemo(() => {
    const status = new Map<string, Job['status'] | TorrentJob['status']>(jobs.map((job) => [job.releaseId, job.status]))
    for (const torrent of torrents) {
      if (torrent.sourceId && torrent.releaseId) status.set(`torrent_${torrent.sourceId}_${torrent.releaseId}`, torrent.status)
    }
    return status
  }, [jobs, torrents])

  useEffect(() => () => controller.current?.abort(), [])

  const runSearch = async (term: string) => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setState({ status: 'loading', query: term })
    try {
      const releases = await api.searchReleases(term, request.signal)
      if (!request.signal.aborted) setState({ status: 'ready', query: term, releases })
    } catch (cause) {
      if (!request.signal.aborted) setState({ status: 'error', message: errorMessage(cause), query: term })
    }
  }

  const download = async (release: Release) => {
    setPendingId(release.id)
    try {
      await onDownload(release)
      setQueued((current) => new Set(current).add(release.id))
      const href = release.protocol === 'torrent' ? '#torrents' : '#usenet'
      toast('Download queued', { tone: 'success', action: { label: 'View', run: () => (window.location.hash = href) } })
    } catch (cause) {
      toast(`Could not queue the release. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setPendingId(null)
    }
  }

  if (!can(accessPermissions.downloadsRead)) return <p className="text-[13px] text-muted-foreground">Release search needs permission to read downloads.</p>

  const loading = state.status === 'loading'

  return (
    <div className="space-y-3" aria-busy={loading}>
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          if (query.trim()) void runSearch(query.trim())
        }}
      >
        <SearchInput aria-label="Release name" value={query} onValueChange={setQuery} placeholder="Release name or keywords" autoComplete="off" spellCheck={false} maxLength={256} className="min-w-0 flex-1" />
        <Button type="submit" variant="outline" className="w-[92px]" disabled={!query.trim() || loading} busy={loading}>
          Search
        </Button>
      </form>

      {state.status === 'loading' && (
        <ul role="status" aria-label="Searching" className="divide-y divide-border border-t border-border">
          {[0, 1, 2].map((item) => (
            <li key={item} className="flex items-start gap-4 py-3">
              <div className="flex-1 space-y-2 pt-0.5">
                <Skeleton className="h-3.5 w-3/4" />
                <Skeleton className="h-3 w-1/3" />
              </div>
              <Skeleton className="h-8 w-[108px] rounded-lg" />
            </li>
          ))}
        </ul>
      )}
      {state.status === 'error' && <ErrorNote onRetry={() => void runSearch(state.query)}>{state.message}</ErrorNote>}
      {state.status === 'ready' &&
        (state.releases.length === 0 ? (
          <p className="text-[13px] text-muted-foreground">Nothing matched “{state.query}”. Try fewer keywords.</p>
        ) : (
          <div>
            <div className="flex flex-wrap items-center justify-between gap-2 pb-1">
              <p role="status" className="figures text-[13px] text-muted-foreground">{pluralize(filtered.length, 'release')}</p>
              {mixed && <Segmented size="sm" label="Release protocol" value={protocol} onChange={setProtocol} options={releaseProtocolOptions} />}
            </div>
            <ul className="divide-y divide-border border-t border-border">
              {filtered.map((release) => {
                const status = jobStatus.get(release.id)
                return (
                  <ReleaseRow
                    key={release.id}
                    title={release.title}
                    facts={[formatBytes(release.size), <ReleaseAge published={release.published} />, ...releaseSourceFacts(release)]}
                    action={
                      canDownload &&
                      (status && jobLabels[status] ? (
                        <span className="inline-flex h-8 items-center text-[13px] text-muted-foreground">{jobLabels[status]}</span>
                      ) : (
                        <DownloadButton state={status || queued.has(release.id) ? 'done' : pendingId === release.id ? 'busy' : 'idle'} disabled={pendingId !== null} aria-label={`Download ${release.title}`} onClick={() => void download(release)} />
                      ))
                    }
                  />
                )
              })}
            </ul>
          </div>
        ))}
    </div>
  )
}

import { useEffect, useMemo, useRef, useState } from 'react'
import { SearchIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { toast } from '@/components/ui/toast'
import { pluralize } from '@/components/movies-model'
import { DownloadButton, ReleaseAge, ReleaseRow } from '@/components/movies-releases'
import { api, errorMessage, type Job, type Release } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatBytes } from '@/lib/format'

type SearchState = { status: 'idle' } | { status: 'loading'; query: string } | { status: 'error'; message: string; query: string } | { status: 'ready'; query: string; releases: Release[] }

const jobLabels: Partial<Record<Job['status'], string>> = { completed: 'Downloaded', failed: 'Failed', cancelled: 'Cancelled' }

export function ReleaseSearch({ jobs, onDownload }: { jobs: Job[]; onDownload: (release: Release) => Promise<void> }) {
  const [query, setQuery] = useState('')
  const [state, setState] = useState<SearchState>({ status: 'idle' })
  const [pendingId, setPendingId] = useState<string | null>(null)
  const { can } = useAuth()
  const canDownload = can(accessPermissions.downloadsWrite)
  const controller = useRef<AbortController | null>(null)
  const jobStatus = useMemo(() => new Map(jobs.map((job) => [job.releaseId, job.status])), [jobs])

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
        <div className="relative min-w-0 flex-1">
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
          <Input type="search" aria-label="Release name" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Release name or keywords" autoComplete="off" spellCheck={false} maxLength={256} className="pl-9" />
        </div>
        <Button type="submit" variant="outline" className="w-[92px]" disabled={!query.trim() || loading}>
          {loading && <Spinner className="text-current" />}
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
            <p role="status" className="figures pb-1 text-[13px] text-muted-foreground">{pluralize(state.releases.length, 'release')}</p>
            <ul className="divide-y divide-border border-t border-border">
              {state.releases.map((release) => {
                const status = jobStatus.get(release.id)
                return (
                  <ReleaseRow
                    key={release.id}
                    title={release.title}
                    facts={[formatBytes(release.size), <ReleaseAge published={release.published} />, release.source || (release.protocol === 'torrent' ? 'Torrent' : 'Usenet'), release.protocol === 'torrent' && release.seeders !== undefined && pluralize(release.seeders, 'seeder')]}
                    action={
                      canDownload &&
                      (status && jobLabels[status] ? (
                        <span className="inline-flex h-8 items-center text-[13px] text-muted-foreground">{jobLabels[status]}</span>
                      ) : (
                        <DownloadButton state={status ? 'done' : pendingId === release.id ? 'busy' : 'idle'} disabled={pendingId !== null} aria-label={`Download ${release.title}`} onClick={() => void download(release)} />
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

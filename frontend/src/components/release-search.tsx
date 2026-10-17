import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { DownloadIcon, LoaderCircleIcon, SearchIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { api, errorMessage, type Job, type Release } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'

type SearchState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'error'; message: string; query: string }
  | { status: 'ready'; query: string; releases: Release[] }

function jobActionLabel(status: Job['status'] | undefined) {
  if (!status) return null
  if (status === 'failed') return 'Failed, retry in queue'
  if (status === 'completed') return 'Completed'
  return 'In queue'
}

export function ReleaseSearch({
  jobs,
  onDownload,
}: {
  jobs: Job[]
  onDownload: (release: Release) => Promise<void>
}) {
  const [query, setQuery] = useState('')
  const [state, setState] = useState<SearchState>({ status: 'idle' })
  const [pendingId, setPendingId] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const { can } = useAuth()
  const canSearch = can(accessPermissions.downloadsRead)
  const canDownload = can(accessPermissions.downloadsWrite)
  const requestId = useRef(0)
  const controller = useRef<AbortController | null>(null)
  const jobStatus = useMemo(() => new Map(jobs.map((job) => [job.releaseId, job.status])), [jobs])

  useEffect(() => () => controller.current?.abort(), [])

  const runSearch = async (term: string) => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    const id = requestId.current + 1
    requestId.current = id
    setState({ status: 'loading' })
    setActionError(null)

    try {
      const releases = await api.searchReleases(term, request.signal)
      if (requestId.current !== id) return
      setState({ status: 'ready', query: term, releases })
    } catch (cause) {
      if (requestId.current !== id || request.signal.aborted) return
      setState({ status: 'error', message: errorMessage(cause), query: term })
    }
  }

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const term = query.trim()
    if (term) void runSearch(term)
  }

  const download = async (release: Release) => {
    setPendingId(release.id)
    setActionError(null)
    try {
      await onDownload(release)
    } catch (cause) {
      setActionError(errorMessage(cause))
    } finally {
      setPendingId(null)
    }
  }

  if (!canSearch) return <Callout tone="info">Release search requires the downloads read permission.</Callout>

  const loading = state.status === 'loading'

  return (
    <div className="space-y-4" aria-busy={loading}>
      <form className="flex flex-col gap-2 sm:flex-row" onSubmit={submit}>
        <label className="sr-only" htmlFor="release-search">
          Search releases
        </label>
        <div className="relative flex-1">
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            id="release-search"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Movie title, year, or keywords"
            autoComplete="off"
            spellCheck={false}
            maxLength={256}
            className="pl-9"
          />
        </div>
        <Button type="submit" disabled={!query.trim() || loading}>
          {loading ? (
            <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" />
          ) : (
            <SearchIcon data-icon="inline-start" />
          )}
          {loading ? 'Searching…' : 'Search'}
        </Button>
      </form>

      {state.status === 'idle' && <p className="text-[13px] text-muted-foreground">Search the configured indexer by name. Nothing is added to your library.</p>}
      {loading && (
        <div className="space-y-3">
          <LoadingState>Searching…</LoadingState>
          <Card className="gap-0 py-0">
            <div className="divide-y divide-border">
              {[0, 1].map((item) => (
                <div key={item} className="space-y-2 px-4 py-3.5">
                  <Skeleton className="h-4 w-3/4" />
                  <Skeleton className="h-3 w-1/3" />
                </div>
              ))}
            </div>
          </Card>
        </div>
      )}
      {state.status === 'error' && <ErrorNote onRetry={() => void runSearch(state.query)}>{state.message}</ErrorNote>}
      {actionError && <Callout tone="danger">{actionError}</Callout>}

      {state.status === 'ready' &&
        (state.releases.length === 0 ? (
          <EmptyState compact icon={SearchIcon} title="No releases found" description={`Nothing matched “${state.query}”. Try fewer keywords.`} />
        ) : (
          <div className="space-y-2">
            <p role="status" className="text-[13px] text-muted-foreground tabular-nums">
              {state.releases.length} {state.releases.length === 1 ? 'release' : 'releases'} for “{state.query}”.
            </p>
            <Card className="gap-0 py-0">
              <ul className="divide-y divide-border">
                {state.releases.map((release) => {
                  const status = jobStatus.get(release.id)
                  const label = pendingId === release.id ? 'Adding…' : (jobActionLabel(status) ?? 'Download')
                  return (
                    <li key={release.id} className="grid gap-x-5 gap-y-3 px-4 py-3.5 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center">
                      <div className="min-w-0 space-y-1.5">
                        <p className="text-sm leading-snug font-semibold break-words">{release.title}</p>
                        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground tabular-nums">
                          <Badge variant="neutral">{release.protocol === 'torrent' ? 'Torrent' : 'Usenet'}</Badge>
                          <span className="font-mono">{formatBytes(release.size)}</span>
                          <time dateTime={release.published} title={new Date(release.published).toLocaleString()}>
                            {formatAge(release.published)}
                          </time>
                          {release.source && <span>{release.source}</span>}
                        </p>
                      </div>
                      {canDownload && (
                        <Button
                          variant={status === undefined ? 'default' : 'outline'}
                          className="max-sm:w-full"
                          disabled={status !== undefined || pendingId !== null}
                          aria-label={`${label}: ${release.title}`}
                          onClick={() => void download(release)}
                        >
                          {!label.startsWith('Adding') && !status && <DownloadIcon data-icon="inline-start" />}
                          {label}
                        </Button>
                      )}
                    </li>
                  )
                })}
              </ul>
            </Card>
          </div>
        ))}
    </div>
  )
}

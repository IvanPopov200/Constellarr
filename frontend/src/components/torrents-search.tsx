import { useState } from 'react'
import type { FormEvent } from 'react'
import { CheckIcon, PlusIcon, SearchIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Callout, EmptyState, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { QueueSkeleton, ReleaseName } from '@/components/download-row'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentJob, type TorrentSearchResponse, type TorrentSearchResult, type TorrentSource } from '@/lib/torrents-api'
import { torrentName } from '@/components/torrents-shared'

type Props = {
  sources: TorrentSource[] | null
  canAdd: boolean
  canReadSources: boolean
  onAdded: (job: TorrentJob) => void
  onConfigure?: () => void
}

type Sort = 'seeders' | 'size' | 'newest'

const sorts: { value: Sort; label: string }[] = [
  { value: 'seeders', label: 'Seeders' },
  { value: 'size', label: 'Size' },
  { value: 'newest', label: 'Newest' },
]

const compare: Record<Sort, (a: TorrentSearchResult, b: TorrentSearchResult) => number> = {
  seeders: (a, b) => b.seeders - a.seeders,
  size: (a, b) => b.size - a.size,
  newest: (a, b) => Date.parse(b.published ?? '') - Date.parse(a.published ?? '') || 0,
}

function ResultRow({ result, canAdd, onAdded }: { result: TorrentSearchResult; canAdd: boolean; onAdded: (job: TorrentJob) => void }) {
  const [state, setState] = useState<'idle' | 'adding' | 'added'>('idle')
  const add = async () => {
    setState('adding')
    try {
      const job = await torrentsApi.add({ sourceId: result.sourceId, resultId: result.id })
      setState('added')
      onAdded(job)
      toast(`Added ${torrentName(job)}`, { tone: 'success' })
    } catch (cause) {
      setState('idle')
      toast(errorMessage(cause), { tone: 'error' })
    }
  }
  return (
    <li className="flex items-start gap-4 py-3">
      <div className="min-w-0 flex-1">
        <p className="line-clamp-2 text-[14px] leading-snug font-medium [overflow-wrap:anywhere]">
          <ReleaseName text={result.title} />
        </p>
        <p className="figures mt-1 truncate text-[12.5px] text-muted-foreground">
          {[result.source, result.category, result.published && formatAge(result.published)].filter(Boolean).join(' · ')}
        </p>
      </div>
      <div className="figures flex shrink-0 flex-col items-end gap-0.5 text-right text-[12.5px] sm:w-40 sm:flex-row sm:items-baseline sm:justify-end sm:gap-4 sm:pt-0.5">
        <span className="text-foreground/90">{formatBytes(result.size)}</span>
        <span className={cn(result.seeders === 0 ? 'text-destructive' : 'text-muted-foreground')}>
          {result.seeders >= 0 ? `${result.seeders.toLocaleString()} seeders` : 'seeders unknown'}
        </span>
      </div>
      {canAdd && (
        <Button size="sm" variant="outline" className="w-[74px] shrink-0" disabled={state !== 'idle'} onClick={() => void add()} aria-label={state === 'added' ? `Added ${result.title}` : `Add ${result.title}`}>
          {state === 'adding' ? <Spinner className="text-current" /> : state === 'added' ? <CheckIcon data-icon="inline-start" aria-hidden="true" /> : <PlusIcon data-icon="inline-start" aria-hidden="true" />}
          {state === 'added' ? 'Added' : 'Add'}
        </Button>
      )}
    </li>
  )
}

export function TorrentSearch({ sources, canAdd, canReadSources, onAdded, onConfigure }: Props) {
  const [query, setQuery] = useState('')
  const [sourceId, setSourceId] = useState('')
  const [sort, setSort] = useState<Sort>('seeders')
  const [response, setResponse] = useState<TorrentSearchResponse | null>(null)
  const [searched, setSearched] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const enabled = (sources ?? []).filter((source) => source.enabled)
  const noSources = canReadSources && sources !== null && enabled.length === 0

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    const term = query.trim()
    if (!term) return
    setBusy(true)
    setError(null)
    try {
      setResponse(await torrentsApi.search(term, sourceId))
      setSearched(term)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  if (noSources) {
    return (
      <EmptyState
        title="No indexers to search"
        description="Add a Torznab source, such as Prowlarr or Jackett, to search trackers."
        action={
          onConfigure && (
            <Button size="sm" variant="outline" onClick={onConfigure}>
              Add a source
            </Button>
          )
        }
      />
    )
  }

  const results = response && [...response.results].sort(compare[sort])

  return (
    <div className="flex flex-col gap-5">
      <form className="flex flex-wrap gap-2" onSubmit={submit} role="search">
        <div className="relative min-w-0 flex-1 basis-60">
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
          <Input aria-label="Search term" type="search" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Movie, series or release name" className="pl-9" />
        </div>
        {enabled.length > 1 && (
          <Select aria-label="Source" className="w-full sm:w-48" value={sourceId} onChange={(event) => setSourceId(event.target.value)}>
            <option value="">All sources</option>
            {enabled.map((source) => (
              <option key={source.id} value={source.id}>
                {source.name}
              </option>
            ))}
          </Select>
        )}
        <Button type="submit" disabled={busy || !query.trim()} className="w-[92px]">
          {busy && <Spinner className="text-current" />}
          Search
        </Button>
      </form>

      {error && <ErrorNote>{error}</ErrorNote>}
      {response?.errors?.length ? <Callout tone="warning">{response.errors.map((entry) => `${entry.source}: ${entry.error}`).join(' · ')}</Callout> : null}

      {busy && !results && <QueueSkeleton />}
      {results &&
        (results.length === 0 ? (
          <EmptyState compact title={`Nothing found for “${searched}”`} description="Try fewer words, or search a different source." />
        ) : (
          <section aria-busy={busy} className={cn('transition-opacity duration-200', busy && 'opacity-50')}>
            <div className="flex min-h-10 flex-wrap items-center justify-between gap-3 border-b border-border-strong pb-1">
              <h2 className="text-[13.5px] font-semibold">
                Results <span className="figures ml-1 font-normal text-faint-foreground">{results.length.toLocaleString()}</span>
              </h2>
              <Segmented size="sm" label="Sort results" options={sorts} value={sort} onChange={setSort} />
            </div>
            <ul className="divide-y divide-border">
              {results.map((result) => (
                <ResultRow key={`${searched}-${result.sourceId}-${result.id}`} result={result} canAdd={canAdd} onAdded={onAdded} />
              ))}
            </ul>
          </section>
        ))}
    </div>
  )
}

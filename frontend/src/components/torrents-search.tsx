import { useState } from 'react'
import type { FormEvent } from 'react'
import { PlusIcon, SearchIcon, SearchXIcon } from 'lucide-react'
import { cn } from 'cn'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Callout, EmptyState, ErrorNote, LoadingState } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { QueueHeader, ReleaseName } from '@/components/download-row'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { torrentsApi, type TorrentSearchResult, type TorrentSource } from '@/lib/torrents-api'

type Props = {
  sources: TorrentSource[] | null
  canAdd: boolean
  canReadSources: boolean
  onAdded: () => void
  onConfigure?: () => void
}

type Notice = { tone: 'success' | 'warning'; text: string }

function seederTone(seeders: number) {
  if (seeders > 0) return 'text-success'
  return seeders === 0 ? 'text-destructive' : 'text-muted-foreground'
}

export function TorrentSearch({ sources, canAdd, canReadSources, onAdded, onConfigure }: Props) {
  const [query, setQuery] = useState('')
  const [sourceId, setSourceId] = useState('')
  const [results, setResults] = useState<TorrentSearchResult[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<Notice | null>(null)
  const [busy, setBusy] = useState(false)

  const enabled = (sources ?? []).filter((source) => source.enabled)
  const noSources = canReadSources && sources !== null && enabled.length === 0

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!query.trim()) {
      setError('Enter a search term.')
      return
    }
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      const response = await torrentsApi.search(query.trim(), sourceId)
      setResults(response.results)
      if (response.errors?.length) {
        setNotice({ tone: 'warning', text: response.errors.map((entry) => `${entry.source}: ${entry.error}`).join(' · ') })
      }
    } catch (cause) {
      setError(errorMessage(cause))
      setResults(null)
    } finally {
      setBusy(false)
    }
  }

  const add = async (result: TorrentSearchResult) => {
    setBusy(true)
    setError(null)
    try {
      await torrentsApi.add({ sourceId: result.sourceId, resultId: result.id })
      setNotice({ tone: 'success', text: `Added ${result.title}.` })
      onAdded()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card className="gap-0 py-0">
      <QueueHeader title="Search indexers" description="Search your Torznab sources and add a result to the queue." />

      <form className="flex flex-wrap items-end gap-3 border-b border-border px-5 py-4" onSubmit={submit}>
        <Field label="Search term" className="flex-1 basis-56">
          <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Movie, series or release name" />
        </Field>
        <Field label="Source" className="w-full sm:w-56">
          <Select className="w-full" value={sourceId} onChange={(event) => setSourceId(event.target.value)}>
            <option value="">All enabled sources</option>
            {enabled.map((source) => (
              <option key={source.id} value={source.id}>
                {source.name}
              </option>
            ))}
          </Select>
        </Field>
        <Button type="submit" disabled={busy}>
          <SearchIcon data-icon="inline-start" aria-hidden="true" />
          Search
        </Button>
      </form>

      {(error || notice) && (
        <div className="space-y-2 border-b border-border px-5 py-3">
          {error && <ErrorNote>{error}</ErrorNote>}
          {notice && <Callout tone={notice.tone}>{notice.text}</Callout>}
        </div>
      )}

      {busy && !results && <LoadingState className="px-5 py-4">Searching your indexers…</LoadingState>}

      {noSources && !results && (
        <div className="p-4">
          <EmptyState
            compact
            icon={SearchXIcon}
            title="No indexers to search"
            description="Add a Torznab source, such as Prowlarr or Jackett, to search public and private trackers."
            action={
              onConfigure && (
                <Button size="sm" variant="outline" onClick={onConfigure}>
                  Add a source
                </Button>
              )
            }
          />
        </div>
      )}

      {results &&
        (results.length === 0 ? (
          <div className="p-4">
            <EmptyState compact icon={SearchXIcon} title="No releases matched" description="Try fewer words, or search a different source." />
          </div>
        ) : (
          <>
            <p className="border-b border-border px-5 py-2 text-xs text-muted-foreground tabular-nums">
              {results.length.toLocaleString()} {results.length === 1 ? 'release' : 'releases'}
            </p>
            <ul className="divide-y divide-border">
              {results.map((result) => (
                <li key={result.id} className="flex flex-wrap items-center gap-x-5 gap-y-2.5 px-5 py-3">
                  <div className="min-w-0 flex-1 basis-72">
                    <p className="text-sm leading-snug font-medium [overflow-wrap:anywhere]"><ReleaseName text={result.title} /></p>
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                      <Badge variant="outline">{result.source}</Badge>
                      {result.category && <Badge variant="neutral">{result.category}</Badge>}
                      {result.published && <span>{formatAge(result.published)}</span>}
                    </div>
                  </div>
                  <div className="flex items-center gap-4 text-xs text-muted-foreground tabular-nums">
                    <span className="w-16 text-right text-[13px] text-foreground/85">{formatBytes(result.size)}</span>
                    <span title="Seeders">
                      <span className={cn('text-[13px] font-semibold', seederTone(result.seeders))}>{result.seeders >= 0 ? result.seeders.toLocaleString() : '—'}</span> seeders
                    </span>
                    {result.leechers >= 0 && <span>{result.leechers.toLocaleString()} leechers</span>}
                  </div>
                  {canAdd && (
                    <Button size="sm" variant="outline" disabled={busy} onClick={() => void add(result)} aria-label={`Add ${result.title}`}>
                      <PlusIcon data-icon="inline-start" aria-hidden="true" />
                      Add
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </>
        ))}
    </Card>
  )
}

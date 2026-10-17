import { useState, type FormEvent } from 'react'
import { Search, SearchX, Send } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { ErrorNote, EmptyState, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { Poster } from '@/components/ui/poster'
import { Segmented } from '@/components/ui/tabs'
import { MediaBadge } from '@/components/requests-shared'
import { mediaStyles, posterAspect } from '@/components/requests-media'
import { cn } from 'cn'
import { errorMessage } from '@/lib/api'
import {
  discoveryApi,
  mediaTypeLabel,
  type DiscoverResult,
  type MediaRequest,
  type MediaType,
} from '@/lib/discovery-api'

type Props = {
  types: MediaType[]
  initialType?: MediaType
  onClose: () => void
  onCreated: (request: MediaRequest) => void
}

export function NewRequestDialog({ types, initialType, onClose, onCreated }: Props) {
  const available = types.length > 0 ? types : (['movie', 'tv'] as MediaType[])
  const [mediaType, setMediaType] = useState<MediaType>(initialType ?? available[0])
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<DiscoverResult[] | null>(null)
  const [selected, setSelected] = useState<DiscoverResult | null>(null)
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState<'search' | 'submit' | null>(null)
  const [error, setError] = useState('')

  async function search(event: FormEvent) {
    event.preventDefault()
    const trimmed = query.trim()
    if (!trimmed) {
      setError('Enter a title to search.')
      return
    }
    setBusy('search')
    setError('')
    setSelected(null)
    try {
      const found = await discoveryApi.discover(mediaType, trimmed)
      setResults(found.results ?? [])
    } catch (cause) {
      setResults(null)
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!selected) return
    setBusy('submit')
    setError('')
    try {
      const request = await discoveryApi.createRequest({
        mediaType,
        providerId: selected.providerId,
        title: selected.title,
        year: selected.year,
        poster: selected.poster,
        message: message.trim(),
      })
      onCreated(request)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  return (
    <DialogShell
      open
      onClose={onClose}
      title="New request"
      description="Search the metadata provider, then submit the title for review."
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form="new-request" disabled={!selected || busy !== null}>
            {busy === 'submit' ? <Spinner className="text-current" /> : <Send data-icon="inline-start" />}
            Submit request
          </Button>
        </>
      }
    >
      <div className="space-y-5">
        <div className="space-y-3">
          {available.length > 1 && (
            <Segmented
              label="Media type"
              value={mediaType}
              options={available.map((type) => ({ value: type, label: mediaTypeLabel(type), icon: mediaStyles[type].icon }))}
              onChange={(type) => {
                setMediaType(type)
                setResults(null)
                setSelected(null)
              }}
            />
          )}
          <form className="flex gap-2" onSubmit={search}>
            <div className="relative flex-1">
              <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={mediaType === 'music' ? 'Search albums or artists' : 'Search titles'}
                aria-label="Search titles"
                className="pl-9"
                autoFocus
              />
            </div>
            <Button type="submit" variant="outline" disabled={busy !== null}>
              {busy === 'search' ? <Spinner className="text-current" /> : <Search data-icon="inline-start" />}
              Search
            </Button>
          </form>
        </div>

        {busy === 'search' && (
          <div role="status" aria-label="Searching the metadata provider" className="grid grid-cols-3 gap-3 sm:grid-cols-4">
            {[0, 1, 2, 3].map((tile) => (
              <div key={tile} className="space-y-2">
                <Skeleton className={cn('w-full rounded-lg', posterAspect(mediaType))} />
                <Skeleton className="h-3 w-4/5" />
              </div>
            ))}
          </div>
        )}
        {results === null && busy !== 'search' && !selected && (
          <p className="text-[13px] text-muted-foreground">Search for the {mediaTypeLabel(mediaType).toLowerCase()} you want, then pick it from the results.</p>
        )}
        {results !== null && results.length === 0 && busy !== 'search' && (
          <EmptyState compact icon={SearchX} title="No titles matched" description="Try a different spelling or release year." />
        )}
        {results !== null && results.length > 0 && busy !== 'search' && !selected && (
          <ul className="grid grid-cols-3 gap-x-3 gap-y-4 sm:grid-cols-4">
            {results.map((result) => (
              <li key={`${result.mediaType}-${result.providerId}`}>
                <button
                  type="button"
                  onClick={() => setSelected(result)}
                  title={`Metadata ID ${result.providerId}`}
                  className="group/result block w-full rounded-lg text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <Poster
                    src={result.poster}
                    title={result.title}
                    kind={result.mediaType}
                    className={cn('w-full rounded-lg ring-1 ring-white/[0.08] transition-[transform,box-shadow] duration-200 group-hover/result:-translate-y-0.5 group-hover/result:ring-primary/50', posterAspect(result.mediaType))}
                  />
                  <span className="mt-2 block text-[13px] leading-snug font-semibold line-clamp-2">{result.title}</span>
                  <span className="block text-xs text-muted-foreground tabular-nums">{result.year > 0 ? result.year : 'Year unknown'}</span>
                </button>
              </li>
            ))}
          </ul>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}

        {selected && (
          <form id="new-request" className="space-y-4" onSubmit={submit}>
            <div className="well flex items-center gap-3.5 p-3">
              <Poster
                src={selected.poster}
                title={selected.title}
                kind={selected.mediaType}
                className={cn('w-14 shrink-0 rounded-md ring-1 ring-white/[0.08]', posterAspect(selected.mediaType))}
              />
              <div className="min-w-0 flex-1">
                <p className="text-sm font-semibold">{selected.title}</p>
                <p className="mt-0.5 flex items-center gap-2 text-xs text-muted-foreground">
                  <MediaBadge type={selected.mediaType} />
                  {selected.year > 0 && <span className="tabular-nums">{selected.year}</span>}
                </p>
              </div>
              <Button type="button" variant="ghost" size="sm" onClick={() => setSelected(null)}>
                Change
              </Button>
            </div>
            <Field label="Message for the approver" hint="Optional, plain text. Up to 1000 characters.">
              <Textarea
                value={message}
                onChange={(event) => setMessage(event.target.value)}
                rows={3}
                maxLength={1000}
                placeholder="Anything the approver should know?"
              />
            </Field>
            <p className="text-xs text-muted-foreground">
              The request tracks the download and import automatically, and you can follow up with comments.
            </p>
          </form>
        )}
      </div>
    </DialogShell>
  )
}

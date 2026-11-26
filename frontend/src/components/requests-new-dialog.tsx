import { useEffect, useState } from 'react'
import { Search } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { Poster } from '@/components/ui/poster'
import { Segmented } from '@/components/ui/tabs'
import { BusyLabel, MediaKind, Thumb } from '@/components/requests-shared'
import { posterAspect } from '@/components/requests-media'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, mediaTypeLabel, useLive, type DiscoverResult, type MediaRequest, type MediaType } from '@/lib/discovery-api'

type Props = {
  types: MediaType[]
  requests: MediaRequest[]
  onClose: () => void
  onCreated: (request: MediaRequest, existing: boolean) => void
  onOpenExisting: (id: string) => void
}

const closed = new Set(['rejected', 'cancelled'])

export function NewRequestDialog({ types, requests, onClose, onCreated, onOpenExisting }: Props) {
  const { can } = useAuth()
  const [mediaType, setMediaType] = useState<MediaType>(types[0] ?? 'movie')
  const [query, setQuery] = useState('')
  const [term, setTerm] = useState('')
  const [selected, setSelected] = useState<DiscoverResult | null>(null)
  const [message, setMessage] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const search = useLive(`${mediaType}:${term}`, (signal) =>
    term ? discoveryApi.discover(mediaType, term, 1, signal).then((found) => found.results ?? []) : Promise.resolve(null as DiscoverResult[] | null),
  )
  // Results from another media type or before a failed search never stay clickable under the new one.
  const results = search.error || search.data?.some((result) => result.mediaType !== mediaType) ? null : search.data
  const searching = Boolean(term) && (search.loading || search.stale)

  // Search as people type, but not on every keystroke.
  useEffect(() => {
    const timer = window.setTimeout(() => setTerm(query.trim()), 300)
    return () => window.clearTimeout(timer)
  }, [query])

  const existing = (result: DiscoverResult) =>
    requests.find((request) => request.mediaType === result.mediaType && request.providerId === result.providerId && !closed.has(request.status))

  async function submit() {
    if (!selected) return
    setSubmitting(true)
    setSubmitError('')
    try {
      const request = await discoveryApi.createRequest({
        mediaType: selected.mediaType,
        providerId: selected.providerId,
        title: selected.title,
        year: selected.year,
        poster: selected.poster,
        message: message.trim(),
      })
      // The server returns the open request instead of creating a duplicate.
      onCreated(request, requests.some((item) => item.id === request.id) || request.status !== 'pending')
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    } finally {
      setSubmitting(false)
    }
  }

  const notConfigured = /not configured/i.test(search.error)

  return (
    <DialogShell
      open
      onClose={onClose}
      title="New request"
      footer={
        selected && (
          <>
            {submitError && <p role="alert" className="mr-auto min-w-0 flex-1 basis-full text-[13px] text-destructive sm:basis-0">{submitError}</p>}
            <Button variant="ghost" disabled={submitting} onClick={() => setSelected(null)}>
              Back
            </Button>
            <Button type="submit" form="new-request" disabled={submitting}>
              <BusyLabel busy={submitting}>Request {mediaTypeLabel(selected.mediaType).toLowerCase()}</BusyLabel>
            </Button>
          </>
        )
      }
    >
      {selected ? (
        <form
          id="new-request"
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <div className="flex items-center gap-4">
            <Thumb src={selected.poster} title={selected.title} kind={selected.mediaType} className="w-16 rounded-md text-[22px]" />
            <div className="min-w-0">
              <p className="text-[17px] leading-snug font-semibold tracking-[-0.01em]">{selected.title}</p>
              <p className="mt-1 flex items-center gap-1.5 text-[13px] text-muted-foreground">
                <MediaKind type={selected.mediaType} />
                {selected.year > 0 && <span className="figures">· {selected.year}</span>}
              </p>
            </div>
          </div>
          <Field label="Note for the approver">
            <Textarea
              value={message}
              onChange={(event) => setMessage(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) event.currentTarget.form?.requestSubmit()
              }}
              rows={3}
              maxLength={1000}
              placeholder="Optional"
              autoFocus
            />
          </Field>
        </form>
      ) : (
        <div className="space-y-5">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
            {types.length > 1 && (
              <Segmented
                label="Media type"
                value={mediaType}
                options={types.map((type) => ({ value: type, label: mediaTypeLabel(type) }))}
                onChange={setMediaType}
              />
            )}
            <form
              role="search"
              className="relative min-w-0 flex-1"
              onSubmit={(event) => {
                event.preventDefault()
                setTerm(query.trim())
              }}
            >
              <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
              <Input
                enterKeyHint="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={mediaType === 'music' ? 'Album or artist' : 'Title'}
                aria-label={`Search ${mediaTypeLabel(mediaType).toLowerCase()} titles`}
                className="pr-9 pl-9 pointer-coarse:h-11"
                autoFocus
              />
              {searching && <Spinner className="absolute top-1/2 right-3 -translate-y-1/2" />}
            </form>
          </div>

          {search.error && notConfigured && (
            <EmptyState
              compact
              title={`${mediaTypeLabel(mediaType)} search is not set up`}
              description="Add a metadata provider in Connections to search titles."
              action={can('settings.read') && (
                <Button asChild size="sm" variant="outline">
                  <a href="#connections">Open Connections</a>
                </Button>
              )}
            />
          )}
          {search.error && !notConfigured && <ErrorNote onRetry={search.reload}>{search.error}</ErrorNote>}
          {!term && !search.error && <p className="text-[13px] text-muted-foreground">Results appear as you type.</p>}
          {term && !search.error && (!results || (results.length === 0 && searching)) && <ResultsSkeleton square={mediaType === 'music'} />}
          {results && results.length === 0 && !searching && <EmptyState compact title={`Nothing found for “${term}”`} description="Check the spelling or try the original title." />}
          {results && results.length > 0 && (
            <ul aria-busy={searching} className={cn('grid grid-cols-3 gap-x-3 gap-y-5 transition-opacity duration-200 sm:grid-cols-4', searching && 'opacity-50')}>
              {results.map((result) => {
                const match = existing(result)
                return (
                  <li key={`${result.mediaType}-${result.providerId}`}>
                    <button
                      type="button"
                      onClick={() => (match ? onOpenExisting(match.id) : setSelected(result))}
                      className="group/result block w-full rounded-lg text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-popover"
                    >
                      <span className="relative block">
                        <Poster
                          src={result.poster}
                          title={result.title}
                          kind={result.mediaType}
                          className={cn('w-full rounded-lg ring-1 ring-foreground/[0.06] transition-transform duration-200 ease-out group-hover/result:scale-[1.03] group-active/result:scale-[0.99] motion-reduce:transform-none', posterAspect(result.mediaType))}
                        />
                        {match && (
                          <span className="absolute inset-x-1.5 bottom-1.5 rounded-md bg-black/80 px-1.5 py-1 text-center text-[11.5px] font-medium">
                            {match.status === 'available' ? 'In the library' : 'Requested'}
                          </span>
                        )}
                      </span>
                      <span className="mt-2 line-clamp-2 block text-[13px] leading-snug font-medium">{result.title}</span>
                      {result.year > 0 && <span className="figures block text-xs text-muted-foreground">{result.year}</span>}
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
    </DialogShell>
  )
}

function ResultsSkeleton({ square }: { square: boolean }) {
  return (
    <div role="status" aria-busy="true" className="grid grid-cols-3 gap-x-3 gap-y-5 sm:grid-cols-4">
      <span className="sr-only">Searching</span>
      {[0, 1, 2, 3].map((tile) => (
        <div key={tile}>
          <Skeleton className={cn('w-full rounded-lg', square ? 'aspect-square' : 'aspect-[2/3]')} />
          <Skeleton className="mt-2 h-3 w-4/5" />
          <Skeleton className="mt-1.5 h-2.5 w-1/3" />
        </div>
      ))}
    </div>
  )
}

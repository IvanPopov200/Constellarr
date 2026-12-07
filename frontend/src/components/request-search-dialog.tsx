import { useEffect, useState } from 'react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { SearchInput } from '@/components/ui/search-input'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Textarea } from '@/components/ui/input'
import { Poster } from '@/components/ui/poster'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { Thumb } from '@/components/requests-shared'
import { errorMessage } from '@/lib/api'
import { discoveryApi, mediaTypeLabel, useLive, type DiscoverResult, type MediaType } from '@/lib/discovery-api'

const nouns: Record<MediaType, string> = { movie: 'a movie', tv: 'a TV show', music: 'an album' }
const placeholders: Record<MediaType, string> = { movie: 'Movie title', tv: 'Show title', music: 'Album or artist' }

// Lets someone who cannot add a title ask for one by name; an administrator approves it from Requests.
export function RequestSearchDialog({ types, onClose }: { types: MediaType[]; onClose: () => void }) {
  const [mediaType, setMediaType] = useState<MediaType>(types[0] ?? 'movie')
  const [query, setQuery] = useState('')
  const [term, setTerm] = useState('')
  const [selected, setSelected] = useState<DiscoverResult | null>(null)
  const [message, setMessage] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const search = useLive(`request:${mediaType}:${term}`, (signal) =>
    term ? discoveryApi.discover(mediaType, term, signal).then((found) => found.results ?? []) : Promise.resolve(null as DiscoverResult[] | null),
  )
  // Results from another media type never stay clickable under the new one.
  const results = search.error || search.data?.some((result) => result.mediaType !== mediaType) ? null : search.data
  const square = mediaType === 'music'
  const searching = Boolean(term) && (search.loading || search.stale)

  // Search as people type, but not on every keystroke.
  useEffect(() => {
    const timer = window.setTimeout(() => setTerm(query.trim()), 300)
    return () => window.clearTimeout(timer)
  }, [query])

  async function submit() {
    if (!selected) return
    setSubmitting(true)
    setSubmitError('')
    try {
      const request = await discoveryApi.createRequest({ mediaType, providerId: selected.providerId, title: selected.title, year: selected.year, poster: selected.poster, message: message.trim() })
      toast(request.status === 'available' ? `${request.title} is already in the library.` : `Requested ${request.title}. Follow it on Home.`, { tone: 'success' })
      onClose()
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <DialogShell
      open
      onClose={onClose}
      title={`Request ${nouns[mediaType]}`}
      description={selected ? undefined : 'An administrator reviews the request before anything downloads.'}
      footer={
        selected && (
          <>
            {submitError && <p role="alert" className="mr-auto min-w-0 flex-1 basis-full text-[13px] text-destructive sm:basis-0">{submitError}</p>}
            <Button variant="ghost" disabled={submitting} onClick={() => setSelected(null)}>Back</Button>
            <Button type="submit" form="title-request" busy={submitting}>Send request</Button>
          </>
        )
      }
    >
      {selected ? (
        <form
          id="title-request"
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <div className="flex items-center gap-4">
            <Thumb src={selected.poster} title={selected.title} kind={mediaType} className="w-16 rounded-md text-[22px]" />
            <div className="min-w-0">
              <p className="text-[17px] leading-snug font-semibold tracking-[-0.01em]">{selected.title}</p>
              {selected.year > 0 && <p className="figures mt-1 text-[13px] text-muted-foreground">{selected.year}</p>}
            </div>
          </div>
          <Field label="Note for the approver">
            <Textarea value={message} onChange={(event) => setMessage(event.target.value)} rows={3} maxLength={1000} placeholder="Optional" autoFocus />
          </Field>
        </form>
      ) : (
        <div className="space-y-5">
          {types.length > 1 && <Segmented label="Kind" value={mediaType} onChange={setMediaType} options={types.map((type) => ({ value: type, label: mediaTypeLabel(type) }))} />}
          <form
            role="search"
            onSubmit={(event) => {
              event.preventDefault()
              setTerm(query.trim())
            }}
          >
            <SearchInput enterKeyHint="search" value={query} onValueChange={setQuery} busy={searching} placeholder={placeholders[mediaType]} aria-label={`Search ${mediaTypeLabel(mediaType).toLowerCase()}`} autoFocus />
          </form>
          {search.error && <ErrorNote onRetry={search.reload}>{search.error}</ErrorNote>}
          {!term && !search.error && <p className="text-[13px] text-muted-foreground">Results appear as you type.</p>}
          {term && !search.error && (!results || (results.length === 0 && searching)) && (
            <div role="status" aria-busy="true" className="grid grid-cols-3 gap-x-3 gap-y-5 sm:grid-cols-4">
              <span className="sr-only">Searching</span>
              {[0, 1, 2, 3].map((tile) => <Skeleton key={tile} className={cn('w-full rounded-lg', square ? 'aspect-square' : 'aspect-[2/3]')} />)}
            </div>
          )}
          {results && results.length === 0 && !searching && <EmptyState compact title={`Nothing found for “${term}”`} description="Check the spelling or try another name." />}
          {results && results.length > 0 && (
            <ul aria-busy={searching} className={cn('grid grid-cols-3 gap-x-3 gap-y-5 transition-opacity duration-200 sm:grid-cols-4', searching && 'opacity-50')}>
              {results.map((result) => (
                <li key={result.providerId}>
                  <button
                    type="button"
                    // Results stay inert until they answer the text in the box, so a stale match is never requested.
                    disabled={searching || term !== query.trim()}
                    onClick={() => {
                      setSelected(result)
                      setMessage('')
                      setSubmitError('')
                    }}
                    className="group/result block w-full rounded-lg text-left outline-none disabled:pointer-events-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-popover">
                    <Poster src={result.poster} title={result.title} kind={mediaType} width={160} className={cn('w-full rounded-lg ring-1 ring-foreground/[0.06] transition-transform duration-200 ease-out group-hover/result:scale-[1.03] motion-reduce:transform-none', square ? 'aspect-square' : 'aspect-[2/3]')} />
                    <span className="mt-2 line-clamp-2 block text-[13px] leading-snug font-medium">{result.title}</span>
                    {result.year > 0 && <span className="figures block text-xs text-muted-foreground">{result.year}</span>}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </DialogShell>
  )
}

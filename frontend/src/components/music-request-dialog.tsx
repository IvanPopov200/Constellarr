import { useEffect, useState } from 'react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { SearchInput } from '@/components/ui/search-input'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Textarea } from '@/components/ui/input'
import { Poster } from '@/components/ui/poster'
import { toast } from '@/components/ui/toast'
import { Thumb } from '@/components/requests-shared'
import { errorMessage } from '@/lib/api'
import { discoveryApi, useLive, type DiscoverResult } from '@/lib/discovery-api'

// Lets someone who cannot add music ask for an album; an administrator approves it from Requests.
export function MusicRequestDialog({ onClose }: { onClose: () => void }) {
  const [query, setQuery] = useState('')
  const [term, setTerm] = useState('')
  const [selected, setSelected] = useState<DiscoverResult | null>(null)
  const [message, setMessage] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const search = useLive(`music-request:${term}`, (signal) =>
    term ? discoveryApi.discover('music', term, signal).then((found) => found.results ?? []) : Promise.resolve(null as DiscoverResult[] | null),
  )
  const results = search.error ? null : search.data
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
      const request = await discoveryApi.createRequest({ mediaType: 'music', providerId: selected.providerId, title: selected.title, year: selected.year, poster: selected.poster, message: message.trim() })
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
      title="Request an album"
      description={selected ? undefined : 'An administrator reviews the request before anything downloads.'}
      footer={
        selected && (
          <>
            {submitError && <p role="alert" className="mr-auto min-w-0 flex-1 basis-full text-[13px] text-destructive sm:basis-0">{submitError}</p>}
            <Button variant="ghost" disabled={submitting} onClick={() => setSelected(null)}>Back</Button>
            <Button type="submit" form="music-request" busy={submitting}>Request album</Button>
          </>
        )
      }
    >
      {selected ? (
        <form
          id="music-request"
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <div className="flex items-center gap-4">
            <Thumb src={selected.poster} title={selected.title} kind="music" className="w-16 rounded-md text-[22px]" />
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
          <form
            role="search"
            onSubmit={(event) => {
              event.preventDefault()
              setTerm(query.trim())
            }}
          >
            <SearchInput enterKeyHint="search" value={query} onValueChange={setQuery} busy={searching} placeholder="Album or artist" aria-label="Search albums" autoFocus />
          </form>
          {search.error && <ErrorNote onRetry={search.reload}>{search.error}</ErrorNote>}
          {!term && !search.error && <p className="text-[13px] text-muted-foreground">Results appear as you type.</p>}
          {term && !search.error && (!results || (results.length === 0 && searching)) && (
            <div role="status" aria-busy="true" className="grid grid-cols-3 gap-x-3 gap-y-5 sm:grid-cols-4">
              <span className="sr-only">Searching</span>
              {[0, 1, 2, 3].map((tile) => <Skeleton key={tile} className="aspect-square w-full rounded-lg" />)}
            </div>
          )}
          {results && results.length === 0 && !searching && <EmptyState compact title={`Nothing found for “${term}”`} description="Check the spelling or try the artist’s name." />}
          {results && results.length > 0 && (
            <ul aria-busy={searching} className={cn('grid grid-cols-3 gap-x-3 gap-y-5 transition-opacity duration-200 sm:grid-cols-4', searching && 'opacity-50')}>
              {results.map((result) => (
                <li key={result.providerId}>
                  <button type="button" onClick={() => setSelected(result)} className="group/result block w-full rounded-lg text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-popover">
                    <Poster src={result.poster} title={result.title} kind="music" width={160} className="aspect-square w-full rounded-lg ring-1 ring-foreground/[0.06] transition-transform duration-200 ease-out group-hover/result:scale-[1.03] motion-reduce:transform-none" />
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

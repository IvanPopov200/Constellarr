import { useEffect, useRef, useState } from 'react'
import { cn } from 'cn'
import { CheckIcon, ChevronDownIcon, PlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { SearchInput } from '@/components/ui/search-input'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { Rating } from '@/components/ui/media'
import { toast } from '@/components/ui/toast'
import { imdbPattern, readStored, splitList, strings, writeStored } from '@/components/movies-model'
import { MovieDialog, PosterThumb, ProfileSelect, RootSelect } from '@/components/movies-shared'
import { SubtitleProfileSelect } from '@/components/subtitle-languages'
import { noSubtitles, useSubtitleProfiles } from '@/lib/subtitles-api'
import { errorMessage } from '@/lib/api'
import { moviesApi, type AddMovieInput, type Movie, type MovieProfile, type RootFolder, type Title } from '@/lib/movies-api'

const pageSize = 10
// Versioned so the Monitored default reaches viewers who stored the earlier one.
const optionsKey = 'constellarr.movies.add.v2'

const manualKeys = ['title', 'year', 'imdbId', 'released', 'runtime', 'certification', 'genres', 'directors', 'cast', 'poster', 'plot'] as const
type ManualFields = Record<(typeof manualKeys)[number], string>

function manualTitle(fields: ManualFields): Title {
  return {
    imdbId: fields.imdbId.trim(),
    title: fields.title.trim(),
    year: Number(fields.year) || 0,
    type: 'movie',
    released: fields.released.trim(),
    rating: null,
    votes: 0,
    runtime: Number(fields.runtime) || 0,
    directors: splitList(fields.directors),
    cast: splitList(fields.cast),
    genres: splitList(fields.genres),
    languages: [],
    countries: [],
    certification: fields.certification.trim(),
    poster: fields.poster.trim(),
    plot: fields.plot.trim(),
  }
}

const normalized = (value: string) => value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '')

// Duplicate evidence: the same IMDb identity, or the same title within a year.
function catalogMatch(movies: Movie[], candidate: Title) {
  const imdbId = candidate.imdbId.trim().toLowerCase()
  const title = normalized(candidate.title)
  return (
    movies.find((movie) => imdbId && movie.metadata.imdbId.trim().toLowerCase() === imdbId) ??
    movies.find((movie) => title && candidate.year > 0 && normalized(movie.metadata.title) === title && Math.abs(movie.metadata.year - candidate.year) <= 1)
  )
}

type Results = { query: string; page: number; items: Title[]; more: boolean }

export function AddMovieDialog({
  movies,
  profiles,
  roots,
  canReadSettings,
  onClose,
  onAdded,
  onOpenMovie,
}: {
  movies: Movie[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  canReadSettings: boolean
  onClose: () => void
  onAdded: (input: AddMovieInput) => Promise<Movie>
  onOpenMovie: (id: string) => void
}) {
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<Results | null>(null)
  const [searching, setSearching] = useState<'new' | 'more' | null>(null)
  const [searchError, setSearchError] = useState('')
  const [adding, setAdding] = useState('')
  const [addError, setAddError] = useState<{ key: string; message: string } | null>(null)
  const [addedKeys, setAddedKeys] = useState<Set<string>>(new Set())
  const [options, setOptions] = useState(() => readStored(optionsKey, { monitored: true, autoDownload: false, profileId: '', subtitleProfileId: '', rootId: '' }))
  const subtitleProfiles = useSubtitleProfiles(canReadSettings)
  // A remembered profile deleted since falls back to the default instead of failing the add.
  const subtitleProfileId = options.subtitleProfileId === noSubtitles || subtitleProfiles.some((profile) => profile.id === options.subtitleProfileId) ? options.subtitleProfileId : ''
  const [extra, setExtra] = useState({ tags: '', collection: '' })
  const [moreOpen, setMoreOpen] = useState(false)
  const [fields, setFields] = useState<ManualFields>(() => Object.fromEntries(manualKeys.map((key) => [key, ''])) as ManualFields)
  const controller = useRef<AbortController | null>(null)
  const timer = useRef<number | undefined>(undefined)

  useEffect(
    () => () => {
      controller.current?.abort()
      window.clearTimeout(timer.current)
    },
    [],
  )

  const setOption = (patch: Partial<typeof options>) => {
    const next = { ...options, ...patch }
    setOptions(next)
    writeStored(optionsKey, next)
  }

  const search = async (term: string, page = 1) => {
    window.clearTimeout(timer.current)
    if (!term) return
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setSearching(page === 1 ? 'new' : 'more')
    setSearchError('')
    try {
      const found = await moviesApi.discover(term, page, request.signal)
      if (request.signal.aborted) return
      setResults((previous) => ({ query: term, page, items: page === 1 || !previous ? found : [...previous.items, ...found], more: found.length >= pageSize }))
    } catch (cause) {
      if (!request.signal.aborted) setSearchError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setSearching(null)
    }
  }

  const add = async (key: string, input: Omit<AddMovieInput, 'monitored' | 'autoDownload' | 'profileId' | 'subtitleProfileId' | 'rootId'>) => {
    setAdding(key)
    setAddError(null)
    try {
      const movie = await onAdded({ ...input, monitored: options.monitored, autoDownload: options.monitored && options.autoDownload, profileId: options.profileId, subtitleProfileId, rootId: options.rootId, tags: splitList(extra.tags), collection: extra.collection.trim() })
      setAddedKeys((previous) => new Set(previous).add(key))
      toast(`Added ${movie.metadata.title || 'movie'}`, { tone: 'success', action: { label: 'Open', run: () => (onClose(), onOpenMovie(movie.id)) } })
      return true
    } catch (cause) {
      setAddError({ key, message: errorMessage(cause) })
      return false
    } finally {
      setAdding('')
    }
  }

  const term = query.trim()
  const imdbQuery = imdbPattern.test(term) && !results?.items.some((item) => item.imdbId.toLowerCase() === term.toLowerCase())
  const imdbMatch = imdbQuery ? movies.find((movie) => movie.metadata.imdbId.toLowerCase() === term.toLowerCase()) : undefined

  // Typing an IMDb ID or clearing the field drops results that belong to the previous query.
  const changeQuery = (next: string) => {
    setQuery(next)
    window.clearTimeout(timer.current)
    const value = next.trim()
    if (!value || imdbPattern.test(value)) {
      controller.current?.abort()
      setResults(null)
      setSearching(null)
      setSearchError('')
    } else if (value.length >= 2) timer.current = window.setTimeout(() => void search(value), 400)
  }

  const row = (key: string, title: string, subtitle: React.ReactNode, poster: string | undefined, input: Omit<AddMovieInput, 'monitored' | 'autoDownload' | 'profileId' | 'subtitleProfileId' | 'rootId'>, match?: Movie, plot?: string) => (
    <li key={key} className="flex items-center gap-3 py-2.5">
      <PosterThumb src={poster} title={title} className="w-11" />
      <div className="min-w-0 flex-1">
        <p className="truncate text-[14px] font-medium">{title}</p>
        <p className="figures mt-0.5 flex min-w-0 items-center gap-1.5 truncate text-[12.5px] text-muted-foreground">{subtitle}</p>
        {plot && <p className="mt-1 line-clamp-2 text-[12.5px] leading-snug text-muted-foreground max-sm:hidden">{plot}</p>}
        {addError?.key === key && <p role="alert" className="mt-1 text-[12.5px] text-destructive">{addError.message}</p>}
      </div>
      {match ? (
        <Button variant="ghost" size="sm" className="w-[92px] shrink-0" aria-label={`${addedKeys.has(key) ? 'Added' : 'In library'}: open ${title}`} onClick={() => (onClose(), onOpenMovie(match.id))}>
          {addedKeys.has(key) ? <><CheckIcon data-icon="inline-start" className="text-success" />Added</> : 'In library'}
        </Button>
      ) : (
        <Button variant="outline" size="sm" className="w-[92px] shrink-0" aria-label={`Add ${title}`} disabled={adding !== ''} onClick={() => void add(key, input)}>
          {adding === key ? <Spinner className="text-current" /> : <PlusIcon data-icon="inline-start" />}
          Add
        </Button>
      )}
    </li>
  )

  return (
    <MovieDialog title="Add movie" onClose={onClose} size="md">
      <form
        className="sticky -top-5 z-10 -mx-5 -mt-5 space-y-3 border-b border-border bg-popover px-5 pt-5 pb-4"
        onSubmit={(event) => {
          event.preventDefault()
          // An IMDb ID is added directly; the title search cannot find it.
          if (!imdbPattern.test(term)) void search(term)
        }}
      >
        <SearchInput
          size="lg"
          value={query}
          onValueChange={changeQuery}
          busy={searching === 'new'}
          placeholder="Title or IMDb ID"
          aria-label="Search for a movie by title or IMDb ID"
          autoFocus
        />
        <div className="flex flex-wrap items-center gap-2 sm:flex-nowrap sm:gap-3">
          {canReadSettings && <ProfileSelect aria-label="Quality profile" value={options.profileId} profiles={profiles} onChange={(profileId) => setOption({ profileId })} className="min-w-0 flex-1 basis-36" />}
          {canReadSettings && <SubtitleProfileSelect aria-label="Subtitles" value={subtitleProfileId} profiles={subtitleProfiles} onChange={(value) => setOption({ subtitleProfileId: value })} className="min-w-0 flex-1 basis-36" />}
          {canReadSettings && <RootSelect aria-label="Root folder" value={options.rootId} roots={roots} onChange={(rootId) => setOption({ rootId })} className="min-w-0 flex-1 basis-36" />}
          <div className="flex w-full items-center justify-between gap-3 sm:w-auto sm:shrink-0">
            <Switch id="add-monitored" label="Monitor" checked={options.monitored} onChange={(monitored) => setOption({ monitored })} className="items-center sm:pl-1" />
            <Button type="button" variant="ghost" size="sm" aria-expanded={moreOpen} aria-controls="add-more" onClick={() => setMoreOpen(!moreOpen)}>
              {(extra.tags.trim() || extra.collection.trim()) && <span aria-hidden="true" className="size-1.5 rounded-full bg-signal" />}
              More<span className="sr-only"> options{(extra.tags.trim() || extra.collection.trim()) && ', tags or collection set'}</span>
              <ChevronDownIcon data-icon="inline-end" className={cn('transition-transform duration-200 motion-reduce:transition-none', moreOpen && 'rotate-180')} />
            </Button>
          </div>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <p className="min-w-0 flex-1 basis-56 text-[12.5px] text-muted-foreground">
            {!options.monitored
              ? 'Not listed in Wanted. Choose a release whenever you like.'
              : options.autoDownload
                ? 'Waits in Wanted while Constellarr searches and downloads the best release.'
                : 'Waits in Wanted until you choose a release or turn on automatic downloads.'}
          </p>
          <Switch id="add-auto" label="Download automatically" checked={options.monitored && options.autoDownload} disabled={!options.monitored} onChange={(autoDownload) => setOption({ autoDownload })} className="items-center" />
        </div>
        {moreOpen && (
          <div id="add-more" className="grid grid-cols-2 gap-2 sm:gap-3">
            <Input aria-label="Tags, comma separated" value={extra.tags} placeholder="Tags" onChange={(event) => setExtra({ ...extra, tags: event.target.value })} />
            <Input aria-label="Collection" value={extra.collection} placeholder="Collection" onChange={(event) => setExtra({ ...extra, collection: event.target.value })} />
          </div>
        )}
      </form>

      <div className="space-y-4 pt-2">
        {searchError && (
          <ErrorNote onRetry={() => void search(term, 1)}>
            Search failed. {searchError} You can still add the movie with your own details below.
          </ErrorNote>
        )}

        {(imdbQuery || results) && (
          <ul className="divide-y divide-border" aria-busy={searching === 'new'}>
            {imdbQuery &&
              (imdbMatch
                ? row(`imdb:${term.toLowerCase()}`, imdbMatch.metadata.title || term, [imdbMatch.metadata.year > 0 ? imdbMatch.metadata.year : null, term].filter(Boolean).join(' · '), imdbMatch.metadata.poster, { imdbId: term }, imdbMatch)
                : row(`imdb:${term.toLowerCase()}`, term, 'Add by IMDb ID; details come from the metadata provider', undefined, { imdbId: term }))}
            {results?.items.map((candidate) => {
              const key = `${candidate.imdbId}-${candidate.title}-${candidate.year}`
              return row(
                key,
                candidate.title || 'Untitled',
                <>
                  {[candidate.year > 0 ? candidate.year : null, strings(candidate.genres).slice(0, 2).join(', ')].filter(Boolean).join(' · ')}
                  {candidate.rating !== null && candidate.rating > 0 && <><span aria-hidden="true" className="text-faint-foreground">·</span><Rating value={candidate.rating} /></>}
                </>,
                candidate.poster,
                candidate.imdbId ? { imdbId: candidate.imdbId } : { metadata: candidate },
                catalogMatch(movies, candidate),
                candidate.plot,
              )
            })}
          </ul>
        )}
        {searching === 'new' && !results && (
          <div role="status" aria-label="Searching" className="divide-y divide-border">
            {[0, 1, 2, 3].map((item) => (
              <div key={item} className="flex items-center gap-3 py-2.5">
                <Skeleton className="aspect-[2/3] w-11 rounded-[5px]" />
                <div className="flex-1 space-y-2">
                  <Skeleton className="h-3.5 w-2/5" />
                  <Skeleton className="h-3 w-1/4" />
                </div>
              </div>
            ))}
          </div>
        )}
        {results && results.items.length === 0 && !searching && <p className="text-[13px] text-muted-foreground">No matches for “{results.query}”. Check the spelling or add it with your own details below.</p>}
        {results?.more && (
          <Button variant="ghost" size="sm" className="w-full" disabled={searching !== null} onClick={() => void search(results.query, results.page + 1)} busy={searching === 'more'}>
            Show more results
          </Button>
        )}

        <div>
          <Disclosure title="Add with your own details" defaultOpen={Boolean(searchError)} className="border-b">
            <form
              className="grid gap-4 sm:grid-cols-2"
              onSubmit={(event) => {
                event.preventDefault()
                void add('manual', { metadata: manualTitle(fields) }).then((ok) => ok && setFields(Object.fromEntries(manualKeys.map((key) => [key, ''])) as ManualFields))
              }}
            >
              {manualKeys.filter((key) => key !== 'plot').map((key) => (
                <Field key={key} label={{ title: 'Title', year: 'Year', imdbId: 'IMDb ID', released: 'Release date', runtime: 'Runtime (minutes)', certification: 'Certification', genres: 'Genres', directors: 'Directors', cast: 'Cast', poster: 'Poster URL', plot: 'Plot' }[key]} htmlFor={`manual-${key}`}>
                  <Input
                    id={`manual-${key}`}
                    value={fields[key]}
                    required={key === 'title'}
                    type={key === 'released' ? 'date' : key === 'poster' ? 'url' : 'text'}
                    inputMode={key === 'year' || key === 'runtime' ? 'numeric' : undefined}
                    placeholder={key === 'genres' ? 'Drama, Sci-Fi' : key === 'imdbId' ? 'tt0111161' : undefined}
                    onChange={(event) => setFields({ ...fields, [key]: event.target.value })}
                  />
                </Field>
              ))}
              <Field label="Plot" htmlFor="manual-plot" className="sm:col-span-2">
                <Textarea id="manual-plot" rows={3} value={fields.plot} onChange={(event) => setFields({ ...fields, plot: event.target.value })} />
              </Field>
              {addError?.key === 'manual' && <p role="alert" className="text-[13px] text-destructive sm:col-span-2">{addError.message}</p>}
              <div className="sm:col-span-2">
                <Button type="submit" variant="outline" disabled={adding !== ''}>
                  {adding === 'manual' ? <Spinner className="text-current" /> : <PlusIcon data-icon="inline-start" />}
                  Add movie
                </Button>
              </div>
            </form>
          </Disclosure>
        </div>
      </div>
    </MovieDialog>
  )
}

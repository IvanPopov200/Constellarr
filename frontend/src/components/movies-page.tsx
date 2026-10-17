import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import {
  ArrowDownIcon,
  ArrowUpIcon,
  CalendarIcon,
  CaptionsIcon,
  CheckIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CircleDashedIcon,
  DownloadIcon,
  FileDownIcon,
  FilmIcon,
  FolderSearchIcon,
  HistoryIcon,
  LayoutGridIcon,
  ListChecksIcon,
  ListFilterIcon,
  ListIcon,
  LoaderCircleIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  SaveIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  TriangleAlertIcon,
  XIcon,
  type LucideIcon,
} from 'lucide-react'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox, CheckboxInput, Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { MediaHero, PosterCard, PosterGrid, Rating } from '@/components/ui/media'
import { MetaRow, PageHeader, SectionHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { SaveBar } from '@/components/ui/save-bar'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import {
  moviesApi,
  type AddMovieInput,
  type BulkEditInput,
  type HistoryEntry,
  type Movie,
  type MovieConfig,
  type MovieFile,
  type MovieProfile,
  type MovieRelease,
  type QualityRule,
  type RenameResult,
  type RootFolder,
  type ScanCandidate,
  type SyncResult,
  type Title,
  type Watchlist,
} from '@/lib/movies-api'
import { clearRouteQuery, readRouteQuery, routeOf } from '@/lib/navigation'
import { cn } from 'cn'

const activeStatuses = new Set(['searching', 'downloading', 'importing'])
const watchedIntervalMs = 5000

const statusLabels: Record<string, string> = {
  available: 'Downloaded',
  downloaded: 'Downloaded',
  importing: 'Importing',
  missing: 'Missing',
  wanted: 'Wanted',
  searching: 'Searching',
  downloading: 'Downloading',
  paused: 'Paused',
  cancelled: 'Cancelled',
  upgrading: 'Upgrading',
  'cutoff-unmet': 'Cutoff unmet',
  failed: 'Failed',
  unmonitored: 'Manual selection',
}

type BadgeVariant = NonNullable<ComponentProps<typeof Badge>['variant']>

const statusTones: Record<string, BadgeVariant> = {
  available: 'success',
  downloaded: 'success',
  importing: 'info',
  searching: 'info',
  downloading: 'info',
  upgrading: 'info',
  missing: 'warning',
  wanted: 'warning',
  'cutoff-unmet': 'warning',
  failed: 'destructive',
}

function notifyMoviesChanged() {
  window.dispatchEvent(new Event('movies-changed'))
}

function moviesRouteActive() {
  const route = routeOf(window.location.hash)
  return !route || route === 'movies' || route === 'search'
}

function subscribeToRoute(onChange: () => void) {
  window.addEventListener('hashchange', onChange)
  window.addEventListener('popstate', onChange)
  return () => {
    window.removeEventListener('hashchange', onChange)
    window.removeEventListener('popstate', onChange)
  }
}

// Radix portals escape the hidden route wrapper, so dialogs open only on the movies route.
function MovieDialog(props: Omit<ComponentProps<typeof DialogShell>, 'open'>) {
  const routeActive = useSyncExternalStore(subscribeToRoute, moviesRouteActive, () => true)
  return <DialogShell {...props} open={routeActive} />
}

function strings(value: string[] | null | undefined) {
  return (value ?? []).filter((item) => item.trim().length > 0)
}

function first(value: string[] | null | undefined) {
  return strings(value)[0] ?? null
}

function splitList(value: string) {
  return value
    .split(/[,\n]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function stateKey(movie: Movie) {
  return movieState(movie).trim().toLowerCase().replace(/_/g, '-')
}

function movieState(movie: Movie) {
  if (movie.status) return movie.status
  if (availableFiles(movie).length > 0) return 'available'
  return movie.monitored ? 'missing' : 'unmonitored'
}

function movieFiles(movie: Movie): MovieFile[] {
  return movie.files ?? []
}

function availableFiles(movie: Movie): MovieFile[] {
  return movieFiles(movie).filter((file) => !file.missing)
}

function bestFile(movie: Movie): MovieFile | null {
  const files = availableFiles(movie)
  if (files.length === 0) return null
  return files.reduce((best, file) => (file.score >= best.score ? file : best))
}

// Wanted means no usable file yet, whether releases are picked manually or automatically.
function needsFile(movie: Movie) {
  return availableFiles(movie).length === 0 && !activeStatuses.has(stateKey(movie))
}

function downloadModeLabel(monitored: boolean) {
  return monitored ? 'Automatic downloads' : 'Manual selection'
}

function DownloadModeBadge({ monitored }: { monitored: boolean }) {
  return <Badge variant="outline">{downloadModeLabel(monitored)}</Badge>
}

function tagsOf(movie: Movie) {
  return strings(movie.tags)
}

function normalizedTitle(value: string) {
  return value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '')
}

// Duplicate evidence: the same IMDb identity, or the same title within a year.
function catalogMatch(movies: Movie[], candidate: Title): Movie | null {
  const imdbId = candidate.imdbId.trim().toLowerCase()
  if (imdbId) {
    const match = movies.find((movie) => movie.metadata.imdbId.trim().toLowerCase() === imdbId)
    if (match) return match
  }
  const title = normalizedTitle(candidate.title)
  if (!title || candidate.year <= 0) return null
  return (
    movies.find(
      (movie) =>
        normalizedTitle(movie.metadata.title) === title && Math.abs(movie.metadata.year - candidate.year) <= 1,
    ) ?? null
  )
}

// Local midnight of the release date; date-only values are read as written, not as UTC.
function releasedTimestamp(movie: Movie) {
  const value = (movie.metadata.released ?? '').trim()
  const match = value.match(/^(\d{4})-(\d{2})-(\d{2})/)
  const date = match
    ? new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
    : new Date(value)
  if (Number.isNaN(date.getTime())) return null
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

function parseDateBound(value: string) {
  if (!value) return null
  const parts = value.split('-').map(Number)
  if (parts.length !== 3 || parts.some((part) => !Number.isFinite(part))) return null
  const date = new Date(parts[0], parts[1] - 1, parts[2])
  return Number.isNaN(date.getTime()) ? null : date.getTime()
}

function parseRatingBound(value: string) {
  if (value.trim() === '') return null
  const rating = Number(value)
  return Number.isFinite(rating) ? rating : null
}

function formatDate(value: string | number | null) {
  if (value === null) return 'Unknown'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'Unknown'
  return date.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
}

function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? 'Unknown time' : date.toLocaleString()
}

// Unknown stays unknown: only a real positive rating counts.
function ratingValue(movie: Movie) {
  const rating = movie.metadata.rating
  return typeof rating === 'number' && rating > 0 ? rating : null
}

function runtimeText(movie: Movie) {
  const runtime = movie.metadata.runtime
  if (!runtime || runtime <= 0) return null
  const hours = Math.floor(runtime / 60)
  const minutes = runtime % 60
  return hours > 0 ? `${hours}h ${minutes}m` : `${minutes}m`
}

type SortField =
  | 'title'
  | 'date'
  | 'released'
  | 'rating'
  | 'votes'
  | 'year'
  | 'runtime'
  | 'directors'
  | 'cast'
  | 'genres'
  | 'languages'
  | 'certification'
  | 'countries'
  | 'tags'
  | 'monitored'
  | 'profile'
  | 'quality'
  | 'status'

const sortFields: { value: SortField; label: string }[] = [
  { value: 'title', label: 'Title' },
  { value: 'date', label: 'Date added' },
  { value: 'released', label: 'Release date' },
  { value: 'rating', label: 'IMDb rating' },
  { value: 'votes', label: 'IMDb votes' },
  { value: 'year', label: 'Year' },
  { value: 'runtime', label: 'Runtime' },
  { value: 'directors', label: 'Director' },
  { value: 'cast', label: 'Cast' },
  { value: 'genres', label: 'Genre' },
  { value: 'languages', label: 'Language' },
  { value: 'certification', label: 'Certification' },
  { value: 'countries', label: 'Country' },
  { value: 'tags', label: 'Tags' },
  { value: 'monitored', label: 'Downloads' },
  { value: 'profile', label: 'Profile' },
  { value: 'quality', label: 'Quality' },
  { value: 'status', label: 'Status' },
]

function sortValue(movie: Movie, field: SortField): string | number | null {
  const metadata = movie.metadata
  switch (field) {
    case 'title':
      return metadata.title || null
    case 'date': {
      const value = Date.parse(movie.addedAt)
      return Number.isFinite(value) ? value : null
    }
    case 'released':
      return releasedTimestamp(movie)
    case 'rating':
      return ratingValue(movie)
    case 'votes':
      return metadata.votes > 0 ? metadata.votes : null
    case 'year':
      return metadata.year > 0 ? metadata.year : null
    case 'runtime':
      return metadata.runtime > 0 ? metadata.runtime : null
    case 'directors':
      return first(metadata.directors)
    case 'cast':
      return first(metadata.cast)
    case 'genres':
      return first(metadata.genres)
    case 'languages':
      return first(metadata.languages)
    case 'certification':
      return metadata.certification || null
    case 'countries':
      return first(metadata.countries)
    case 'tags':
      return tagsOf(movie).join(', ') || null
    case 'monitored':
      return movie.monitored ? 1 : 0
    case 'profile':
      return movie.profileId || null
    case 'quality':
      return bestFile(movie)?.quality || null
    case 'status':
      return movieState(movie) || null
  }
}

// Unknown values stay last in both directions.
function compareMovies(a: Movie, b: Movie, field: SortField, ascending: boolean) {
  const left = sortValue(a, field)
  const right = sortValue(b, field)
  if (left === null && right === null) return 0
  if (left === null) return 1
  if (right === null) return -1
  const result =
    typeof left === 'number' && typeof right === 'number'
      ? left - right
      : String(left).localeCompare(String(right), undefined, { sensitivity: 'base', numeric: true })
  return ascending ? result : -result
}

function matchesSearch(movie: Movie, term: string) {
  const metadata = movie.metadata
  return [
    metadata.title,
    metadata.imdbId,
    metadata.year > 0 ? String(metadata.year) : '',
    metadata.certification,
    metadata.plot,
    movie.collection,
    ...strings(metadata.genres),
    ...strings(metadata.directors),
    ...strings(metadata.cast),
    ...strings(metadata.languages),
    ...strings(metadata.countries),
    ...tagsOf(movie),
  ]
    .join(' ')
    .toLowerCase()
    .includes(term)
}

type MetadataFilterKey =
  | 'genre'
  | 'director'
  | 'cast'
  | 'language'
  | 'country'
  | 'certification'
  | 'tag'
  | 'collection'

type MetadataFilter = {
  key: MetadataFilterKey
  label: string
  values: (movie: Movie) => string[]
}

const metadataFilters: MetadataFilter[] = [
  { key: 'genre', label: 'Genre', values: (movie) => strings(movie.metadata.genres) },
  { key: 'director', label: 'Director', values: (movie) => strings(movie.metadata.directors) },
  { key: 'cast', label: 'Cast', values: (movie) => strings(movie.metadata.cast) },
  { key: 'language', label: 'Language', values: (movie) => strings(movie.metadata.languages) },
  { key: 'country', label: 'Country', values: (movie) => strings(movie.metadata.countries) },
  {
    key: 'certification',
    label: 'Certification',
    values: (movie) => (movie.metadata.certification ? [movie.metadata.certification] : []),
  },
  { key: 'tag', label: 'Tag', values: tagsOf },
  { key: 'collection', label: 'Collection', values: (movie) => (movie.collection ? [movie.collection] : []) },
]

function emptyMetadataFilters(): Record<MetadataFilterKey, string> {
  return {
    genre: 'all',
    director: 'all',
    cast: 'all',
    language: 'all',
    country: 'all',
    certification: 'all',
    tag: 'all',
    collection: 'all',
  }
}

function profileName(profiles: MovieProfile[], id: string) {
  return profiles.find((profile) => profile.id === id)?.name || id || 'Default'
}

function yearText(year: number) {
  return year > 0 ? String(year) : 'Year unknown'
}

function pluralize(count: number, singular: string, plural = `${singular}s`) {
  return `${count} ${count === 1 ? singular : plural}`
}

// The overlay variant stays legible over bright artwork.
function StatusBadge({ movie, overlay = false }: { movie: Movie; overlay?: boolean }) {
  const key = stateKey(movie)
  const label = statusLabels[key] ?? (movie.status ? movie.status.replace(/[-_]/g, ' ') : 'Unknown')
  return (
    <Badge variant={statusTones[key] ?? 'neutral'} className={cn(overlay && 'bg-black/70 ring-1 ring-white/10')}>
      {label}
    </Badge>
  )
}

// Joins the present items with a middle dot.
function dotted(items: ReactNode[]) {
  return items
    .filter(Boolean)
    .map((item, index) => (
      <Fragment key={index}>
        {index > 0 && <span aria-hidden="true" className="text-faint-foreground">·</span>}
        {item}
      </Fragment>
    ))
}

function ButtonIcon({ busy = false, icon: Icon }: { busy?: boolean; icon: LucideIcon }) {
  return busy ? (
    <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" />
  ) : (
    <Icon data-icon="inline-start" />
  )
}

// One card of rows separated by hairlines.
function RowList({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <Card className={cn('gap-0 py-0', className)}>
      <ul className="divide-y divide-border">{children}</ul>
    </Card>
  )
}

// Small artwork shows only the icon when the poster is missing, because the title would not fit.
const thumbClass = 'shrink-0 rounded-md [&>div]:items-center [&>div]:justify-center [&>div]:p-0 [&_span]:hidden'

const rowClass = 'flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3'

function MovieLine({ movie, subtitle, onOpen, children }: { movie: Movie; subtitle: ReactNode; onOpen: () => void; children?: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-1 basis-60 items-center gap-3">
      <Poster title={movie.metadata.title} src={movie.metadata.poster} kind="movie" className={cn(thumbClass, 'h-14 w-10')} />
      <div className="min-w-0">
        <button
          type="button"
          onClick={onOpen}
          className="block max-w-full rounded-sm text-left text-sm font-semibold break-words outline-none hover:text-section focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          {movie.metadata.title || 'Untitled'}
        </button>
        <p className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">{subtitle}</p>
        {children}
      </div>
    </div>
  )
}

function OpenButton({ title, onOpen }: { title: string; onOpen: () => void }) {
  return (
    <Button variant="ghost" size="icon-sm" aria-label={`Open ${title}`} onClick={onOpen}>
      <ChevronRightIcon />
    </Button>
  )
}

const eventTones: Record<string, BadgeVariant> = {
  imported: 'success',
  grabbed: 'info',
  'download-failed': 'destructive',
  'import-failed': 'destructive',
}

function EventBadge({ type }: { type: string }) {
  const label = (type || 'event').replace(/[-_]/g, ' ')
  return (
    <Badge variant={eventTones[type] ?? 'neutral'} className="sm:w-28">
      {label.charAt(0).toUpperCase() + label.slice(1)}
    </Badge>
  )
}

const showNearest = (node: HTMLElement | null) => node?.scrollIntoView({ block: 'nearest' })

// Keeps a message visible when it appears inside a scrolled panel.
function Nearest({ children }: { children: ReactNode }) {
  return <div ref={showNearest} className="space-y-3 empty:hidden">{children}</div>
}

const emptyBulk = {
  monitored: 'keep',
  profileId: 'keep',
  rootId: 'keep',
  tags: '',
  clearTags: false,
  collection: '',
  clearCollection: false,
}

function LibraryView({
  movies,
  profiles,
  roots,
  canWrite,
  canReadSettings,
  onOpenMovie,
  onScan,
  onAdd,
  onBulkEdit,
}: {
  movies: Movie[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  canWrite: boolean
  canReadSettings: boolean
  onOpenMovie: (id: string) => void
  onScan: () => void
  onAdd: () => void
  onBulkEdit: (input: BulkEditInput) => Promise<void>
}) {
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState('all')
  const [monitor, setMonitor] = useState('all')
  const [quality, setQuality] = useState('all')
  const [profile, setProfile] = useState('all')
  const [sort, setSort] = useState<SortField>('date')
  const [ascending, setAscending] = useState(false)
  const [view, setView] = useState<'grid' | 'table'>('grid')
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [bulk, setBulk] = useState(emptyBulk)
  const [bulkOpen, setBulkOpen] = useState(false)
  const [bulkBusy, setBulkBusy] = useState(false)
  const [bulkError, setBulkError] = useState('')
  const [bulkNotice, setBulkNotice] = useState('')
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [metaFilters, setMetaFilters] = useState<Record<MetadataFilterKey, string>>(emptyMetadataFilters)
  const [releasedFrom, setReleasedFrom] = useState('')
  const [releasedTo, setReleasedTo] = useState('')
  const [ratingMin, setRatingMin] = useState('')
  const [ratingMax, setRatingMax] = useState('')

  const qualityOptions = useMemo(() => {
    const values = new Set<string>()
    for (const movie of movies) {
      const file = bestFile(movie)
      if (file?.quality) values.add(file.quality)
    }
    return [...values].sort((a, b) => a.localeCompare(b))
  }, [movies])

  const statusOptions = useMemo(() => {
    const values = new Set<string>()
    for (const movie of movies) values.add(stateKey(movie))
    return [...values].sort()
  }, [movies])

  const metadataOptions = useMemo(() => {
    const options = new Map<MetadataFilterKey, string[]>()
    for (const filter of metadataFilters) {
      const values = new Set<string>()
      for (const movie of movies) for (const value of filter.values(movie)) values.add(value)
      options.set(filter.key, [...values].sort((a, b) => a.localeCompare(b)))
    }
    return options
  }, [movies])

  const activeFilterCount =
    [monitor, quality, profile].filter((value) => value !== 'all').length +
    metadataFilters.filter((filter) => metaFilters[filter.key] !== 'all').length +
    [releasedFrom, releasedTo, ratingMin.trim(), ratingMax.trim()].filter(Boolean).length

  const clearFilters = () => {
    setMonitor('all')
    setQuality('all')
    setProfile('all')
    setMetaFilters(emptyMetadataFilters())
    setReleasedFrom('')
    setReleasedTo('')
    setRatingMin('')
    setRatingMax('')
  }

  const resetAll = () => {
    clearFilters()
    setQuery('')
    setStatus('all')
  }

  const visible = useMemo(() => {
    const term = query.trim().toLowerCase()
    const from = parseDateBound(releasedFrom)
    const to = parseDateBound(releasedTo)
    const minRating = parseRatingBound(ratingMin)
    const maxRating = parseRatingBound(ratingMax)
    return movies
      .filter((movie) => {
        const released = releasedTimestamp(movie)
        const rating = ratingValue(movie)
        return (
          (status === 'all' || stateKey(movie) === status) &&
          (monitor === 'all' || (monitor === 'monitored') === movie.monitored) &&
          (quality === 'all' || bestFile(movie)?.quality === quality) &&
          (profile === 'all' || movie.profileId === profile) &&
          (from === null || (released !== null && released >= from)) &&
          (to === null || (released !== null && released <= to)) &&
          (minRating === null || (rating !== null && rating >= minRating)) &&
          (maxRating === null || (rating !== null && rating <= maxRating)) &&
          metadataFilters.every((filter) => {
            const selected = metaFilters[filter.key]
            return selected === 'all' || filter.values(movie).includes(selected)
          }) &&
          (!term || matchesSearch(movie, term))
        )
      })
      .sort((a, b) => compareMovies(a, b, sort, ascending))
  }, [
    movies,
    query,
    status,
    monitor,
    quality,
    profile,
    metaFilters,
    releasedFrom,
    releasedTo,
    ratingMin,
    ratingMax,
    sort,
    ascending,
  ])

  const selected = useMemo(() => {
    const ids = new Set(movies.map((movie) => movie.id))
    return new Set([...selectedIds].filter((id) => ids.has(id)))
  }, [selectedIds, movies])

  const toggle = (id: string) => {
    setBulkNotice('')
    setSelectedIds((previous) => {
      const next = new Set(previous)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const allSelected = visible.length > 0 && visible.every((movie) => selected.has(movie.id))

  const toggleAll = () => {
    setBulkNotice('')
    setSelectedIds(allSelected ? new Set() : new Set(visible.map((movie) => movie.id)))
  }

  const runBulk = async (changes: Omit<BulkEditInput, 'ids'>) => {
    setBulkBusy(true)
    setBulkError('')
    setBulkNotice('')
    try {
      await onBulkEdit({ ids: [...selected], ...changes })
      setBulkNotice(`Updated ${pluralize(selected.size, 'movie')}.`)
      setSelectedIds(new Set())
      setBulk(emptyBulk)
      setBulkOpen(false)
    } catch (cause) {
      setBulkError(errorMessage(cause))
    } finally {
      setBulkBusy(false)
    }
  }

  const applyBulk = () => {
    const changes: Omit<BulkEditInput, 'ids'> = {}
    if (bulk.monitored !== 'keep') changes.monitored = bulk.monitored === 'monitored'
    if (bulk.profileId !== 'keep') changes.profileId = bulk.profileId
    if (bulk.rootId !== 'keep') changes.rootId = bulk.rootId
    if (bulk.clearTags) changes.tags = []
    else if (bulk.tags.trim()) changes.tags = splitList(bulk.tags)
    if (bulk.clearCollection) changes.collection = ''
    else if (bulk.collection.trim()) changes.collection = bulk.collection.trim()
    if (Object.keys(changes).length === 0) {
      setBulkError('Choose at least one change to apply.')
      return
    }
    void runBulk(changes)
  }

  const filterSelect = (id: string, label: string, value: string, onChange: (value: string) => void, options: { value: string; label: string }[]) => (
    <Field key={id} label={label} htmlFor={id}>
      <Select id={id} className="w-full" value={value} onChange={(event) => onChange(event.target.value)}>
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </Select>
    </Field>
  )

  return (
    <div className="flex flex-col gap-5">
      <Toolbar>
        <div className="relative w-full sm:w-72">
          <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Search title, cast, genre, tag…"
            aria-label="Search movies"
            className="pl-9"
          />
        </div>
        <Select aria-label="Filter by status" className="min-w-0 flex-1 sm:w-44 sm:flex-none" value={status} onChange={(event) => setStatus(event.target.value)}>
          <option value="all">All statuses</option>
          {statusOptions.map((value) => (
            <option key={value} value={value}>
              {statusLabels[value] ?? value}
            </option>
          ))}
        </Select>
        <Button
          variant={filtersOpen ? 'secondary' : 'outline'}
          aria-expanded={filtersOpen}
          aria-controls="library-filters"
          onClick={() => setFiltersOpen((open) => !open)}
        >
          <ListFilterIcon data-icon="inline-start" />
          Filters
          {activeFilterCount > 0 && (
            <span className="rounded-full bg-section/16 px-1.5 text-[11px] leading-[18px] font-semibold text-section tabular-nums">{activeFilterCount}</span>
          )}
        </Button>
        <div className="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
          <Select aria-label="Sort movies by" className="min-w-0 flex-1 sm:w-40 sm:flex-none" value={sort} onChange={(event) => setSort(event.target.value as SortField)}>
            {sortFields.map((field) => (
              <option key={field.value} value={field.value}>
                {field.label}
              </option>
            ))}
          </Select>
          <Button
            variant="outline"
            size="icon"
            aria-label={ascending ? 'Sort descending' : 'Sort ascending'}
            title={ascending ? 'Ascending' : 'Descending'}
            aria-pressed={ascending}
            onClick={() => setAscending((current) => !current)}
          >
            {ascending ? <ArrowUpIcon /> : <ArrowDownIcon />}
          </Button>
          <Segmented
            label="Library view"
            value={view}
            onChange={setView}
            options={[
              { value: 'grid', label: 'Poster grid', icon: LayoutGridIcon, iconOnly: true },
              { value: 'table', label: 'List view', icon: ListIcon, iconOnly: true },
            ]}
          />
          {canWrite && canReadSettings && (
            <Button variant="outline" onClick={onScan} aria-label="Scan library">
              <FolderSearchIcon data-icon="inline-start" />
              <span className="max-sm:sr-only">Scan library</span>
            </Button>
          )}
        </div>
      </Toolbar>

      <div id="library-filters" hidden={!filtersOpen} className="well space-y-4 p-4">
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          {filterSelect('filter-monitor', 'Download mode', monitor, setMonitor, [
            { value: 'all', label: 'Any' },
            { value: 'monitored', label: 'Automatic downloads' },
            { value: 'unmonitored', label: 'Manual selection' },
          ])}
          {profiles.length > 0 &&
            filterSelect('filter-profile', 'Quality profile', profile, setProfile, [
              { value: 'all', label: 'Any' },
              ...profiles.map((item) => ({ value: item.id, label: item.name })),
            ])}
          {qualityOptions.length > 0 &&
            filterSelect('filter-quality', 'File quality', quality, setQuality, [
              { value: 'all', label: 'Any' },
              ...qualityOptions.map((value) => ({ value, label: value })),
            ])}
          {metadataFilters.map((filter) =>
            filterSelect(
              `filter-${filter.key}`,
              filter.label,
              metaFilters[filter.key],
              (value) => setMetaFilters({ ...metaFilters, [filter.key]: value }),
              [{ value: 'all', label: 'Any' }, ...(metadataOptions.get(filter.key) ?? []).map((value) => ({ value, label: value }))],
            ),
          )}
          <Field label="Released from" htmlFor="filter-released-from">
            <Input id="filter-released-from" type="date" value={releasedFrom} onChange={(event) => setReleasedFrom(event.target.value)} />
          </Field>
          <Field label="Released to" htmlFor="filter-released-to">
            <Input id="filter-released-to" type="date" value={releasedTo} onChange={(event) => setReleasedTo(event.target.value)} />
          </Field>
          <Field label="IMDb rating min" htmlFor="filter-rating-min">
            <Input
              id="filter-rating-min"
              type="number"
              min="0"
              max="10"
              step="0.1"
              inputMode="decimal"
              placeholder="Any"
              value={ratingMin}
              onChange={(event) => setRatingMin(event.target.value)}
            />
          </Field>
          <Field label="IMDb rating max" htmlFor="filter-rating-max">
            <Input
              id="filter-rating-max"
              type="number"
              min="0"
              max="10"
              step="0.1"
              inputMode="decimal"
              placeholder="Any"
              value={ratingMax}
              onChange={(event) => setRatingMax(event.target.value)}
            />
          </Field>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-3">
          <p className="text-xs text-muted-foreground">Unknown release dates and ratings stay visible unless a range is set.</p>
          <Button variant="outline" size="sm" disabled={activeFilterCount === 0} onClick={clearFilters}>
            <XIcon data-icon="inline-start" />
            Clear filters
          </Button>
        </div>
      </div>

      <p role="status" className="text-[13px] text-muted-foreground tabular-nums">
        {visible.length === movies.length ? pluralize(movies.length, 'movie') : `${visible.length} of ${pluralize(movies.length, 'movie')}`}
      </p>

      {bulkNotice && <Callout tone="success">{bulkNotice}</Callout>}

      {visible.length === 0 ? (
        movies.length === 0 ? (
          <EmptyState
            icon={FilmIcon}
            title="Your library is empty"
            description={
              canWrite
                ? 'Add a movie by title or scan an existing folder to import files you already have.'
                : 'An administrator or operator can add movies and scan folders.'
            }
            action={
              canWrite && (
                <>
                  <Button onClick={onAdd}>
                    <PlusIcon data-icon="inline-start" />
                    Add movie
                  </Button>
                  {canReadSettings && (
                    <Button variant="outline" onClick={onScan}>
                      <FolderSearchIcon data-icon="inline-start" />
                      Scan library
                    </Button>
                  )}
                </>
              )
            }
          />
        ) : (
          <EmptyState
            icon={SearchIcon}
            title="No movies match"
            description="Try a different search, or clear the filters."
            action={
              <Button variant="outline" onClick={resetAll}>
                Clear search and filters
              </Button>
            }
          />
        )
      ) : view === 'grid' ? (
        <PosterGrid>
          {visible.map((movie) => {
            const file = bestFile(movie)
            const rating = ratingValue(movie)
            const title = movie.metadata.title || 'Untitled'
            return (
              <PosterCard
                key={movie.id}
                title={title}
                poster={movie.metadata.poster}
                kind="movie"
                meta={dotted([
                  yearText(movie.metadata.year),
                  rating !== null && <Rating value={rating} />,
                  file ? file.quality : movieFiles(movie).length > 0 && 'File missing',
                ])}
                badge={<StatusBadge movie={movie} overlay />}
                progress={['downloading', 'importing'].includes(stateKey(movie)) ? { value: null, label: `${statusLabels[stateKey(movie)]} ${title}` } : undefined}
                footer={movie.monitored ? undefined : <span className="text-xs text-faint-foreground">Manual selection</span>}
                onOpen={() => onOpenMovie(movie.id)}
                selectable={canWrite}
                selected={selected.has(movie.id)}
                selectionActive={selected.size > 0}
                onSelectedChange={() => toggle(movie.id)}
              />
            )
          })}
        </PosterGrid>
      ) : (
        <Card className="gap-0 py-0">
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-[13px]">
              <thead className="border-b border-border bg-white/[0.02] text-left text-xs text-muted-foreground">
                <tr>
                  {canWrite && (
                    <th scope="col" className="w-10 py-2.5 pr-0 pl-4">
                      <CheckboxInput checked={allSelected} onChange={toggleAll} aria-label="Select all visible movies" />
                    </th>
                  )}
                  <th scope="col" className="px-4 py-2.5 font-medium">Movie</th>
                  <th scope="col" className="px-4 py-2.5 font-medium">Status</th>
                  <th scope="col" className="px-4 py-2.5 font-medium max-md:hidden">Profile</th>
                  <th scope="col" className="px-4 py-2.5 font-medium max-md:hidden">Quality</th>
                  <th scope="col" className="px-4 py-2.5 text-right font-medium max-md:hidden">Size</th>
                  <th scope="col" className="px-4 py-2.5 font-medium max-lg:hidden">Added</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {visible.map((movie) => {
                  const file = bestFile(movie)
                  const rating = ratingValue(movie)
                  const runtime = runtimeText(movie)
                  const title = movie.metadata.title || 'Untitled'
                  return (
                    <tr key={movie.id} className="transition-colors hover:bg-white/[0.025]">
                      {canWrite && (
                        <td className="w-10 py-3 pr-0 pl-4">
                          <CheckboxInput checked={selected.has(movie.id)} onChange={() => toggle(movie.id)} aria-label={`Select ${title}`} />
                        </td>
                      )}
                      <td className="px-4 py-3">
                        <button
                          type="button"
                          onClick={() => onOpenMovie(movie.id)}
                          className="flex items-center gap-3 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                        >
                          <Poster title={title} src={movie.metadata.poster} kind="movie" className={cn(thumbClass, 'h-12 w-8')} />
                          <span className="min-w-0">
                            <span className="block font-semibold break-words">{title}</span>
                            <span className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
                              {dotted([yearText(movie.metadata.year), runtime, rating !== null && <Rating value={rating} />])}
                            </span>
                            <span className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground tabular-nums md:hidden">
                              {dotted([profileName(profiles, movie.profileId), file?.quality, file && formatBytes(file.size)])}
                            </span>
                          </span>
                        </button>
                      </td>
                      <td className="px-4 py-3">
                        <div className="flex flex-col items-start gap-1">
                          <StatusBadge movie={movie} />
                          {!movie.monitored && <span className="text-xs text-faint-foreground">Manual selection</span>}
                        </div>
                      </td>
                      <td className="px-4 py-3 text-muted-foreground max-md:hidden">{profileName(profiles, movie.profileId)}</td>
                      <td className="px-4 py-3 max-md:hidden">
                        {file ? file.quality || 'Unknown' : <span className="text-faint-foreground">{movieFiles(movie).length > 0 ? 'File missing' : '—'}</span>}
                      </td>
                      <td className="px-4 py-3 text-right font-mono text-xs text-muted-foreground tabular-nums max-md:hidden">
                        {file ? formatBytes(file.size) : '—'}
                      </td>
                      <td className="px-4 py-3 text-muted-foreground tabular-nums max-lg:hidden">{formatDate(Date.parse(movie.addedAt) || null)}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      {canWrite && selected.size > 0 && (
        <div
          role="region"
          aria-label="Bulk actions"
          className="sticky bottom-[calc(96px+env(safe-area-inset-bottom))] z-30 mx-auto w-full max-w-3xl rounded-2xl border border-border-strong bg-popover/95 shadow-overlay backdrop-blur-md lg:bottom-4"
        >
          {bulkOpen && (
            <div className="max-h-[55dvh] space-y-4 overflow-y-auto border-b border-border p-4">
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
                <Field label="Download mode" htmlFor="bulk-monitored">
                  <Select id="bulk-monitored" className="w-full" value={bulk.monitored} onChange={(event) => setBulk({ ...bulk, monitored: event.target.value })}>
                    <option value="keep">Keep as is</option>
                    <option value="monitored">Automatic downloads</option>
                    <option value="unmonitored">Manual selection</option>
                  </Select>
                </Field>
                <Field label="Quality profile" htmlFor="bulk-profile">
                  <Select
                    id="bulk-profile"
                    className="w-full"
                    value={bulk.profileId}
                    onChange={(event) => setBulk({ ...bulk, profileId: event.target.value })}
                    disabled={profiles.length === 0}
                  >
                    <option value="keep">Keep as is</option>
                    {profiles.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label="Root folder" htmlFor="bulk-root">
                  <Select
                    id="bulk-root"
                    className="w-full"
                    value={bulk.rootId}
                    onChange={(event) => setBulk({ ...bulk, rootId: event.target.value })}
                    disabled={roots.length === 0}
                  >
                    <option value="keep">Keep as is</option>
                    {roots.map((root) => (
                      <option key={root.id || root.path} value={root.id}>
                        {root.path}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label="Tags" htmlFor="bulk-tags" hint="Comma separated. Replaces existing tags.">
                  <Input id="bulk-tags" value={bulk.tags} onChange={(event) => setBulk({ ...bulk, tags: event.target.value, clearTags: false })} placeholder="4k, kids" />
                </Field>
                <Field label="Collection" htmlFor="bulk-collection">
                  <Input
                    id="bulk-collection"
                    value={bulk.collection}
                    onChange={(event) => setBulk({ ...bulk, collection: event.target.value, clearCollection: false })}
                    placeholder="The Matrix Collection"
                  />
                </Field>
                <div className="flex flex-col justify-end gap-2.5 pb-1.5">
                  <Checkbox label="Clear tags" checked={bulk.clearTags} onChange={(clearTags) => setBulk({ ...bulk, clearTags, tags: '' })} />
                  <Checkbox label="Clear collection" checked={bulk.clearCollection} onChange={(clearCollection) => setBulk({ ...bulk, clearCollection, collection: '' })} />
                </div>
              </div>
              <div className="flex justify-end">
                <Button size="sm" disabled={bulkBusy} onClick={applyBulk}>
                  <ButtonIcon busy={bulkBusy} icon={CheckIcon} />
                  Apply to selected
                </Button>
              </div>
            </div>
          )}
          {bulkError && (
            <div className="px-4 pt-3">
              <Callout tone="danger">{bulkError}</Callout>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2 px-4 py-3">
            <div className="mr-auto flex items-center gap-1">
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label="Clear selection"
                onClick={() => {
                  setSelectedIds(new Set())
                  setBulkOpen(false)
                  setBulkError('')
                }}
              >
                <XIcon />
              </Button>
              <p className="text-sm font-semibold tabular-nums">{selected.size} selected</p>
            </div>
            {!allSelected && (
              <Button variant="ghost" size="sm" className="max-sm:hidden" onClick={toggleAll}>
                Select all {visible.length}
              </Button>
            )}
            <Button variant="outline" size="sm" className="max-sm:hidden" disabled={bulkBusy} onClick={() => void runBulk({ monitored: true })}>
              Automatic downloads
            </Button>
            <Button variant="outline" size="sm" className="max-sm:hidden" disabled={bulkBusy} onClick={() => void runBulk({ monitored: false })}>
              Manual selection
            </Button>
            <Button variant={bulkOpen ? 'secondary' : 'outline'} size="sm" aria-expanded={bulkOpen} onClick={() => setBulkOpen((open) => !open)}>
              <PencilIcon data-icon="inline-start" />
              More edits
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}

function WantedList({
  movies,
  canWrite,
  onOpenMovie,
  onChooseRelease,
}: {
  movies: Movie[]
  canWrite: boolean
  onOpenMovie: (id: string) => void
  onChooseRelease: (id: string) => void
}) {
  const [syncing, setSyncing] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<SyncResult | null>(null)
  const [confirmSearch, setConfirmSearch] = useState(false)

  const wanted = useMemo(
    () => movies.filter(needsFile).sort((a, b) => (releasedTimestamp(b) ?? 0) - (releasedTimestamp(a) ?? 0)),
    [movies],
  )
  const automatic = wanted.filter((movie) => movie.monitored).length

  const runSync = async () => {
    setConfirmSearch(false)
    setSyncing(true)
    setError('')
    setResult(null)
    try {
      setResult(await moviesApi.sync())
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSyncing(false)
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <Toolbar className="justify-between gap-x-6 gap-y-3">
        <p className="max-w-2xl text-[13px] leading-relaxed text-muted-foreground">
          {wanted.length} {wanted.length === 1 ? 'movie has' : 'movies have'} no usable file yet.
          {canWrite
            ? ' Searching covers movies set to Automatic downloads. Movies on Manual selection wait until you choose a release.'
            : ' Choosing releases requires library write access.'}
        </p>
        {canWrite && (
          <Button disabled={syncing || automatic === 0} onClick={() => setConfirmSearch(true)}>
            <ButtonIcon busy={syncing} icon={SearchIcon} />
            {syncing ? 'Searching…' : 'Search & download'}
          </Button>
        )}
      </Toolbar>

      {confirmSearch && (
        <div role="group" aria-label="Confirm automatic search">
          <Callout
            tone="warning"
            title="Search all movies with automatic downloads?"
            action={
              <>
                <Button size="sm" onClick={() => void runSync()}>Search & download</Button>
                <Button size="sm" variant="outline" onClick={() => setConfirmSearch(false)}>Keep browsing</Button>
              </>
            }
          >
            Matching releases are queued. This can also download upgrades and sync your watchlists.
          </Callout>
        </div>
      )}
      {error && <ErrorNote onRetry={() => void runSync()}>{error}</ErrorNote>}
      {result && <Callout tone="success">Searched {result.searched}, queued {result.queued}, imported {result.imported}.</Callout>}

      {wanted.length === 0 ? (
        <EmptyState
          icon={CircleDashedIcon}
          title="Nothing is waiting for a file"
          description="Movies without a usable file appear here, whatever their download mode."
        />
      ) : (
        <RowList>
          {wanted.map((movie) => (
            <li key={movie.id} className={rowClass}>
              <MovieLine
                movie={movie}
                onOpen={() => onOpenMovie(movie.id)}
                subtitle={dotted([
                  yearText(movie.metadata.year),
                  `Released ${formatDate(releasedTimestamp(movie))}`,
                  movie.monitored ? 'Automatic downloads' : 'Manual selection',
                  movie.lastSearchAt && `Last search ${formatAge(movie.lastSearchAt)}`,
                ])}
              >
                {movie.error && <p className="mt-0.5 text-xs text-destructive">{movie.error}</p>}
              </MovieLine>
              <div className="flex w-full items-center gap-2 sm:w-auto">
                <StatusBadge movie={movie} />
                <div className="ml-auto flex items-center gap-1">
                  {canWrite ? (
                    <Button size="sm" variant="outline" onClick={() => onChooseRelease(movie.id)}>
                      <SearchIcon data-icon="inline-start" />
                      Choose release
                    </Button>
                  ) : (
                    <Button size="sm" variant="outline" onClick={() => onOpenMovie(movie.id)}>
                      View details
                    </Button>
                  )}
                  {canWrite && <OpenButton title={movie.metadata.title || 'movie'} onOpen={() => onOpenMovie(movie.id)} />}
                </div>
              </div>
            </li>
          ))}
        </RowList>
      )}
    </div>
  )
}

function DateBlock({ at }: { at: number | null }) {
  if (at === null) return <span className="w-12 shrink-0 text-center text-faint-foreground">—</span>
  const date = new Date(at)
  return (
    <div className="w-12 shrink-0 text-center leading-none">
      <p className="eyebrow">{date.toLocaleDateString(undefined, { month: 'short' })}</p>
      <p className="mt-1 font-heading text-xl font-bold tabular-nums">{date.getDate()}</p>
    </div>
  )
}

function CalendarTab({ onOpenMovie }: { onOpenMovie: (id: string) => void }) {
  const [movies, setMovies] = useState<Movie[] | null>(null)
  const [error, setError] = useState('')

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const result = await moviesApi.calendar(signal)
      if (!signal?.aborted) {
        setMovies(result)
        setError('')
      }
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const groups = useMemo(() => {
    const map = new Map<string, { at: number | null; movies: Movie[] }>()
    for (const movie of movies ?? []) {
      const at = releasedTimestamp(movie)
      const key = at === null ? 'unknown' : new Date(at).toLocaleDateString(undefined, { year: 'numeric', month: 'long' })
      const group = map.get(key) ?? { at, movies: [] }
      group.movies.push(movie)
      map.set(key, group)
    }
    return [...map.entries()]
      .map(([key, group]) => ({
        key,
        at: group.at,
        movies: group.movies.sort((a, b) => (releasedTimestamp(a) ?? 0) - (releasedTimestamp(b) ?? 0)),
      }))
      .sort((a, b) => (a.at === null ? 1 : b.at === null ? -1 : a.at - b.at))
  }, [movies])

  if (error)
    return (
      <ErrorNote
        onRetry={() => {
          setMovies(null)
          setError('')
          void load()
        }}
      >
        {error}
      </ErrorNote>
    )
  if (movies === null) return <LoadingState>Loading release calendar…</LoadingState>

  return (
    <div className="flex flex-col gap-6">
      <Toolbar className="justify-between gap-x-6 gap-y-3">
        <p className="text-[13px] text-muted-foreground">Release dates from movie metadata. Titles keep their catalog status.</p>
        <Button asChild variant="outline">
          <a href={moviesApi.calendarIcsUrl()} download="constellarr-movies.ics">
            <CalendarIcon data-icon="inline-start" />
            Export .ics
          </a>
        </Button>
      </Toolbar>

      {groups.length === 0 ? (
        <EmptyState icon={CalendarIcon} title="Nothing on the calendar" description="Movies with a release date appear here once they are in your library." />
      ) : (
        groups.map((group) => (
          <section key={group.key} className="space-y-3">
            <SectionHeader as="h3" title={group.key === 'unknown' ? 'No release date' : group.key} />
            <RowList>
              {group.movies.map((movie) => (
                <li key={movie.id} className={rowClass}>
                  <DateBlock at={releasedTimestamp(movie)} />
                  <MovieLine
                    movie={movie}
                    onOpen={() => onOpenMovie(movie.id)}
                    subtitle={dotted([yearText(movie.metadata.year), !movie.monitored && 'Manual selection'])}
                  />
                  <div className="flex items-center gap-1">
                    <StatusBadge movie={movie} />
                    <OpenButton title={movie.metadata.title || 'movie'} onOpen={() => onOpenMovie(movie.id)} />
                  </div>
                </li>
              ))}
            </RowList>
          </section>
        ))
      )}
    </div>
  )
}

function ActivityTab({ movies, onOpenMovie }: { movies: Movie[]; onOpenMovie: (id: string) => void }) {
  const [entries, setEntries] = useState<HistoryEntry[] | null>(null)
  const [error, setError] = useState('')
  const [type, setType] = useState('all')

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const result = await moviesApi.allHistory(signal)
      if (!signal?.aborted) {
        setEntries(result)
        setError('')
      }
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const titles = useMemo(() => new Map(movies.map((movie) => [movie.id, movie.metadata.title])), [movies])
  const types = useMemo(
    () => [...new Set((entries ?? []).map((entry) => entry.type).filter(Boolean))].sort(),
    [entries],
  )
  const visible = useMemo(
    () => (entries ?? []).filter((entry) => type === 'all' || entry.type === type),
    [entries, type],
  )

  if (error)
    return (
      <ErrorNote
        onRetry={() => {
          setEntries(null)
          setError('')
          void load()
        }}
      >
        {error}
      </ErrorNote>
    )
  if (entries === null) return <LoadingState>Loading history…</LoadingState>

  return (
    <div className="flex flex-col gap-5">
      <Toolbar className="justify-between">
        <p role="status" className="text-[13px] text-muted-foreground tabular-nums">
          {visible.length} of {pluralize(entries.length, 'event')}
        </p>
        {types.length > 0 && (
          <Select aria-label="Filter history by type" className="w-full sm:w-48" value={type} onChange={(event) => setType(event.target.value)}>
            <option value="all">All event types</option>
            {types.map((value) => (
              <option key={value} value={value}>
                {value}
              </option>
            ))}
          </Select>
        )}
      </Toolbar>

      {visible.length === 0 ? (
        <EmptyState icon={HistoryIcon} title="No activity yet" description="Acquisitions, imports, and metadata refreshes appear here." />
      ) : (
        <RowList>
          {visible.map((entry) => (
            <li key={entry.id} className="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3">
              <EventBadge type={entry.type} />
              <div className="min-w-0 flex-1 basis-60">
                <p className="text-sm break-words">{entry.message}</p>
                <p className="mt-0.5 text-xs text-muted-foreground">
                  {titles.get(entry.movieId) ?? entry.movieId} ·{' '}
                  <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)}>
                    {formatAge(entry.createdAt)}
                  </time>
                </p>
              </div>
              {titles.has(entry.movieId) && <OpenButton title={titles.get(entry.movieId) || 'movie'} onOpen={() => onOpenMovie(entry.movieId)} />}
            </li>
          ))}
        </RowList>
      )}
    </div>
  )
}

type ProfileDraft = {
  id: string
  name: string
  qualities: string
  cutoff: string
  upgrade: boolean
  minMB: string
  maxMB: string
  language: string
  minScore: string
  cutoffScore: string
  rules: QualityRule[]
}

function profileDraft(profile: MovieProfile): ProfileDraft {
  return {
    id: profile.id,
    name: profile.name,
    qualities: strings(profile.qualities).join(', '),
    cutoff: profile.cutoff,
    upgrade: profile.upgrade,
    minMB: String(profile.minMB || 0),
    maxMB: String(profile.maxMB || 0),
    language: profile.language,
    minScore: String(profile.minScore || 0),
    cutoffScore: String(profile.cutoffScore || 0),
    rules: (profile.rules ?? []).map((rule) => ({ ...rule })),
  }
}

function emptyProfileDraft(): ProfileDraft {
  return {
    id: '',
    name: '',
    qualities: '',
    cutoff: '',
    upgrade: true,
    minMB: '0',
    maxMB: '0',
    language: '',
    minScore: '0',
    cutoffScore: '0',
    rules: [],
  }
}

function draftToProfile(draft: ProfileDraft): MovieProfile {
  return {
    id: draft.id,
    name: draft.name.trim(),
    qualities: splitList(draft.qualities),
    cutoff: draft.cutoff.trim(),
    upgrade: draft.upgrade,
    minMB: Number(draft.minMB) || 0,
    maxMB: Number(draft.maxMB) || 0,
    language: draft.language.trim(),
    minScore: Number(draft.minScore) || 0,
    cutoffScore: Number(draft.cutoffScore) || 0,
    rules: draft.rules.map((rule) => ({
      name: rule.name.trim(),
      pattern: rule.pattern,
      score: Number(rule.score) || 0,
      required: rule.required,
      negate: rule.negate,
    })),
  }
}



export function QualityProfilesTab({ profiles, canWrite, onChanged }: { profiles: MovieProfile[]; canWrite: boolean; onChanged: () => void }) {
  const fieldId = useId()
  const [initial] = useState(() => (profiles[0] ? profileDraft(profiles[0]) : emptyProfileDraft()))
  const [selectedId, setSelectedId] = useState<string | null>(profiles[0]?.id ?? null)
  const [draft, setDraft] = useState<ProfileDraft>(initial)
  const [baseline, setBaseline] = useState<ProfileDraft>(initial)
  const [newQuality, setNewQuality] = useState('')
  const [busy, setBusy] = useState<'save' | 'delete' | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [confirmDelete, setConfirmDelete] = useState(false)

  const qualities = splitList(draft.qualities)
  const cutoffOptions = [...new Set([...qualities, draft.cutoff].filter(Boolean))]
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline)

  const open = (id: string | null, next: ProfileDraft) => {
    setSelectedId(id)
    setDraft(next)
    setBaseline(next)
    setNewQuality('')
    setError('')
    setNotice('')
    setConfirmDelete(false)
  }

  const setQualities = (next: string[]) => setDraft({ ...draft, qualities: next.join(', ') })

  const moveQuality = (index: number, offset: number) => {
    const next = [...qualities]
    const target = index + offset
    if (target < 0 || target >= next.length) return
    const [item] = next.splice(index, 1)
    next.splice(target, 0, item)
    setQualities(next)
  }

  const addQualities = () => {
    const added = splitList(newQuality).filter((quality) => !qualities.includes(quality))
    if (added.length > 0) setQualities([...qualities, ...added])
    setNewQuality('')
  }

  const updateRule = (index: number, patch: Partial<QualityRule>) => {
    setDraft({
      ...draft,
      rules: draft.rules.map((rule, ruleIndex) => (ruleIndex === index ? { ...rule, ...patch } : rule)),
    })
  }

  const save = async () => {
    if (!draft.name.trim()) {
      setError('Give the profile a name.')
      return
    }
    setBusy('save')
    setError('')
    setNotice('')
    try {
      const saved = await moviesApi.saveProfile(draftToProfile(draft))
      open(saved.id, profileDraft(saved))
      setNotice(`Saved “${saved.name}”.`)
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  const remove = async () => {
    if (!selectedId) return
    setBusy('delete')
    setError('')
    setNotice('')
    try {
      await moviesApi.deleteProfile(selectedId)
      open(null, emptyProfileDraft())
      setNotice('Profile deleted.')
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  const numberField = (key: 'minMB' | 'maxMB' | 'minScore' | 'cutoffScore', label: string, hint?: string) => (
    <Field label={label} htmlFor={`${fieldId}-${key}`} hint={hint}>
      <Input
        id={`${fieldId}-${key}`}
        type="number"
        min={key.endsWith('MB') ? '0' : undefined}
        value={draft[key]}
        onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
      />
    </Field>
  )

  return (
    <div className="grid items-start gap-6 xl:grid-cols-[18rem_minmax(0,1fr)]">
      <Card className="gap-0 py-0">
        <div className="flex items-center justify-between gap-2 border-b border-border px-4 py-3">
          <h3 className="font-heading text-[15px] font-semibold">Quality profiles</h3>
          {canWrite && (
            <Button size="sm" variant="outline" onClick={() => open(null, emptyProfileDraft())}>
              <PlusIcon data-icon="inline-start" />
              New
            </Button>
          )}
        </div>
        {profiles.length === 0 ? (
          <div className="p-4">
            <EmptyState compact icon={SlidersHorizontalIcon} title="No profiles yet" description="Create one to control quality and upgrades." />
          </div>
        ) : (
          <ul className="divide-y divide-border">
            {profiles.map((profile) => (
              <li key={profile.id}>
                <button
                  type="button"
                  onClick={() => open(profile.id, profileDraft(profile))}
                  aria-current={selectedId === profile.id ? 'true' : undefined}
                  className={cn(
                    'w-full px-4 py-3 text-left transition-colors outline-none hover:bg-white/[0.03] focus-visible:bg-white/[0.05] focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset',
                    selectedId === profile.id && 'bg-section/[0.08] shadow-[inset_2px_0_0_var(--section)]',
                  )}
                >
                  <p className="flex items-center gap-2 text-sm font-semibold">
                    {profile.name || 'Untitled profile'}
                    {profile.upgrade && <Badge variant="neutral">Upgrades</Badge>}
                  </p>
                  <p className="mt-0.5 text-xs text-muted-foreground">
                    {pluralize(strings(profile.qualities).length, 'quality', 'qualities')}
                    {profile.cutoff ? ` · cutoff ${profile.cutoff}` : ''}
                  </p>
                </button>
              </li>
            ))}
          </ul>
        )}
      </Card>

      <div className="min-w-0 space-y-4">
        <Card>
          <CardHeader>
            <CardTitle>
              <SlidersHorizontalIcon aria-hidden="true" />
              {draft.id ? `Edit ${draft.name || 'profile'}` : 'New profile'}
            </CardTitle>
            <CardDescription>Qualities are ordered best first. Rules score releases by pattern.</CardDescription>
          </CardHeader>
          <CardContent>
            <fieldset disabled={!canWrite} className="grid min-w-0 gap-6">
              <FieldGroup>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Name" htmlFor={`${fieldId}-name`}>
                    <Input id={`${fieldId}-name`} value={draft.name} placeholder="HD Bluray" onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
                  </Field>
                  <Field label="Language" htmlFor={`${fieldId}-language`} hint="Leave empty to accept any language.">
                    <Input id={`${fieldId}-language`} value={draft.language} placeholder="English" onChange={(event) => setDraft({ ...draft, language: event.target.value })} />
                  </Field>
                </div>
                <Switch
                  id={`${fieldId}-upgrade`}
                  label="Allow upgrades"
                  description="Replace a file when a better release passes the cutoff."
                  checked={draft.upgrade}
                  onChange={(upgrade) => setDraft({ ...draft, upgrade })}
                />
              </FieldGroup>

              <FieldGroup title="Qualities" description="Best first. A release is graded by the first quality it matches.">
                {qualities.length > 0 && (
                  <ol className="well divide-y divide-border">
                    {qualities.map((quality, index) => (
                      <li key={`${quality}-${index}`} className="flex items-center gap-3 py-1.5 pr-1.5 pl-3">
                        <span className="w-4 text-center text-xs font-semibold text-faint-foreground tabular-nums">{index + 1}</span>
                        <span className="min-w-0 flex-1 truncate text-sm font-medium">{quality}</span>
                        {quality === draft.cutoff && <Badge variant="default">Cutoff</Badge>}
                        <div className="flex items-center">
                          <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${quality} earlier`} disabled={index === 0} onClick={() => moveQuality(index, -1)}>
                            <ArrowUpIcon />
                          </Button>
                          <Button type="button" variant="ghost" size="icon-sm" aria-label={`Move ${quality} later`} disabled={index === qualities.length - 1} onClick={() => moveQuality(index, 1)}>
                            <ArrowDownIcon />
                          </Button>
                          <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove ${quality}`} onClick={() => setQualities(qualities.filter((_, i) => i !== index))}>
                            <XIcon />
                          </Button>
                        </div>
                      </li>
                    ))}
                  </ol>
                )}
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Add a quality" htmlFor={`${fieldId}-quality`} hint="Separate several with commas, for example WEB-2160p, Bluray-1080p.">
                    <div className="flex gap-2">
                      <Input
                        id={`${fieldId}-quality`}
                        value={newQuality}
                        placeholder="Bluray-1080p"
                        onChange={(event) => setNewQuality(event.target.value)}
                        onKeyDown={(event) => {
                          if (event.key !== 'Enter') return
                          event.preventDefault()
                          addQualities()
                        }}
                      />
                      <Button type="button" variant="outline" disabled={!newQuality.trim()} onClick={addQualities}>
                        <PlusIcon data-icon="inline-start" />
                        Add
                      </Button>
                    </div>
                  </Field>
                  <Field label="Upgrade cutoff" htmlFor={`${fieldId}-cutoff`} hint="Without a cutoff, upgrades stop at your most preferred allowed quality.">
                    <Select id={`${fieldId}-cutoff`} className="w-full" value={draft.cutoff} onChange={(event) => setDraft({ ...draft, cutoff: event.target.value })}>
                      <option value="">Best allowed quality</option>
                      {cutoffOptions.map((quality) => (
                        <option key={quality} value={quality}>
                          {quality}
                        </option>
                      ))}
                    </Select>
                  </Field>
                </div>
              </FieldGroup>

              <FieldGroup title="Size and score limits" description="Zero means no limit.">
                <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                  {numberField('minMB', 'Minimum size (MB)')}
                  {numberField('maxMB', 'Maximum size (MB)')}
                  {numberField('minScore', 'Minimum score')}
                  {numberField('cutoffScore', 'Cutoff score')}
                </div>
              </FieldGroup>

              <FieldGroup>
                <SectionHeader
                  as="h3"
                  title="Release rules"
                  description="Score or reject releases by pattern."
                  action={
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => setDraft({ ...draft, rules: [...draft.rules, { name: '', pattern: '', score: 0, required: false, negate: false }] })}
                    >
                      <PlusIcon data-icon="inline-start" />
                      Add rule
                    </Button>
                  }
                />
                {draft.rules.length === 0 ? (
                  <p className="text-xs text-muted-foreground">No rules. Add patterns such as “Remux” or “CAM” to score or reject releases.</p>
                ) : (
                  <ul className="well divide-y divide-border">
                    {draft.rules.map((rule, index) => (
                      <li key={index} className="grid gap-3 p-3 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_5rem]">
                        <Input value={rule.name} aria-label={`Rule ${index + 1} name`} placeholder="Rule name" onChange={(event) => updateRule(index, { name: event.target.value })} />
                        <Input
                          value={rule.pattern}
                          aria-label={`Rule ${index + 1} pattern`}
                          placeholder="Regex pattern"
                          className="font-mono text-xs"
                          onChange={(event) => updateRule(index, { pattern: event.target.value })}
                        />
                        <Input type="number" value={rule.score} aria-label={`Rule ${index + 1} score`} onChange={(event) => updateRule(index, { score: Number(event.target.value) || 0 })} />
                        <div className="flex flex-wrap items-center gap-x-5 gap-y-2 lg:col-span-3">
                          <Checkbox label="Require match" checked={rule.required} onChange={(required) => updateRule(index, { required })} />
                          <Checkbox label="Reject matches" checked={rule.negate} onChange={(negate) => updateRule(index, { negate })} />
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            className="ml-auto"
                            aria-label={`Remove ${rule.name || `rule ${index + 1}`}`}
                            onClick={() => setDraft({ ...draft, rules: draft.rules.filter((_, i) => i !== index) })}
                          >
                            <Trash2Icon />
                          </Button>
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </FieldGroup>
            </fieldset>
          </CardContent>
        </Card>

        {error && <Callout tone="danger">{error}</Callout>}
        {notice && <Callout tone="success">{notice}</Callout>}
        {confirmDelete && (
          <Callout
            tone="danger"
            title="Delete this profile?"
            action={
              <>
                <Button type="button" variant="outline" size="sm" onClick={() => setConfirmDelete(false)}>
                  Cancel
                </Button>
                <Button type="button" variant="destructive" size="sm" disabled={busy === 'delete'} onClick={() => void remove()}>
                  <ButtonIcon busy={busy === 'delete'} icon={Trash2Icon} />
                  Delete profile
                </Button>
              </>
            }
          >
            Movies keep their files.
          </Callout>
        )}
        {canWrite ? (
          <SaveBar
            dirty={dirty}
            saving={busy === 'save'}
            status={!draft.id && !dirty ? 'Fill in the details to create a profile.' : undefined}
            saveLabel={draft.id ? 'Save profile' : 'Create profile'}
            onDiscard={() => setDraft(baseline)}
            onSave={() => void save()}
            extra={
              selectedId && (
                <Button type="button" variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => setConfirmDelete(true)}>
                  <Trash2Icon data-icon="inline-start" />
                  Delete
                </Button>
              )
            }
          />
        ) : (
          <Callout tone="info">Your role can view quality profiles but not change them.</Callout>
        )}
      </div>
    </div>
  )
}

type WatchlistDraft = Watchlist & { imdbIdsText: string }

function emptyWatchlist(profiles: MovieProfile[], roots: RootFolder[]): Watchlist {
  return {
    id: '',
    name: '',
    url: '',
    imdbIds: [],
    monitor: true,
    profileId: profiles[0]?.id ?? '',
    rootId: roots[0]?.id ?? '',
    intervalHours: 24,
    lastSyncAt: null,
    error: '',
  }
}



function WatchlistDialog({
  list,
  profiles,
  roots,
  onClose,
  onSaved,
}: {
  list: Watchlist
  profiles: MovieProfile[]
  roots: RootFolder[]
  onClose: () => void
  onSaved: (list: Watchlist) => void
}) {
  const [draft, setDraft] = useState<WatchlistDraft>(() => ({
    ...list,
    imdbIdsText: strings(list.imdbIds).join('\n'),
  }))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const save = async () => {
    if (!draft.name.trim()) {
      setError('Give the watchlist a name.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const { imdbIdsText, ...rest } = draft
      const saved = await moviesApi.saveWatchlist({ ...rest, imdbIds: splitList(imdbIdsText) })
      onSaved(saved)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <MovieDialog
      title={draft.id ? 'Edit watchlist' : 'New watchlist'}
      description="Import IMDb IDs from a list or by pasting them, then sync on a schedule."
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="button" disabled={busy} onClick={() => void save()}>
            <ButtonIcon busy={busy} icon={SaveIcon} />
            Save watchlist
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Name" htmlFor="watchlist-name">
            <Input id="watchlist-name" value={draft.name} placeholder="Awards shortlist" onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          </Field>
          <Field label="List URL" htmlFor="watchlist-url" hint="Optional. The server reads IMDb IDs from this list during sync.">
            <Input
              id="watchlist-url"
              type="url"
              value={draft.url}
              placeholder="https://www.imdb.com/list/ls000000000/"
              onChange={(event) => setDraft({ ...draft, url: event.target.value })}
            />
          </Field>
        </div>

        <Field
          label="IMDb IDs"
          htmlFor="watchlist-ids"
          hint={`Paste a CSV or one ID per line. Currently ${pluralize(splitList(draft.imdbIdsText).length, 'entry', 'entries')}.`}
        >
          <Textarea
            id="watchlist-ids"
            value={draft.imdbIdsText}
            rows={5}
            spellCheck={false}
            placeholder={'tt0111161\ntt0068646, tt0071562'}
            onChange={(event) => setDraft({ ...draft, imdbIdsText: event.target.value })}
            className="font-mono text-xs"
          />
        </Field>

        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Quality profile" htmlFor="watchlist-profile">
            <Select id="watchlist-profile" className="w-full" value={draft.profileId} onChange={(event) => setDraft({ ...draft, profileId: event.target.value })}>
              <option value="">Default</option>
              {profiles.map((profile) => (
                <option key={profile.id} value={profile.id}>
                  {profile.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Root folder" htmlFor="watchlist-root">
            <Select id="watchlist-root" className="w-full" value={draft.rootId} onChange={(event) => setDraft({ ...draft, rootId: event.target.value })}>
              <option value="">Default</option>
              {roots.map((root) => (
                <option key={root.id || root.path} value={root.id}>
                  {root.path}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Sync interval (hours)" htmlFor="watchlist-interval">
            <Input
              id="watchlist-interval"
              type="number"
              min="1"
              value={draft.intervalHours}
              onChange={(event) => setDraft({ ...draft, intervalHours: Number(event.target.value) || 1 })}
            />
          </Field>
        </div>

        <Switch
          id="watchlist-monitor"
          label="Monitor added movies"
          description="New entries are searched automatically after import."
          checked={draft.monitor}
          onChange={(monitor) => setDraft({ ...draft, monitor })}
        />

        {error && <Callout tone="danger">{error}</Callout>}
      </div>
    </MovieDialog>
  )
}

function WatchlistsTab({ profiles, roots, canWrite }: { profiles: MovieProfile[]; roots: RootFolder[]; canWrite: boolean }) {
  const [lists, setLists] = useState<Watchlist[] | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [editing, setEditing] = useState<Watchlist | null>(null)
  const [syncing, setSyncing] = useState('')
  const [removing, setRemoving] = useState('')
  const [confirming, setConfirming] = useState('')

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const result = await moviesApi.watchlists(signal)
      if (!signal?.aborted) {
        setLists(result)
        setError('')
      }
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const sync = async (list: Watchlist) => {
    setSyncing(list.id)
    setError('')
    setNotice('')
    try {
      const result = await moviesApi.syncWatchlist(list.id)
      setNotice(`${list.name || 'Watchlist'}: added ${pluralize(result.added, 'movie')}.`)
      notifyMoviesChanged()
      await load()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSyncing('')
    }
  }

  const remove = async (list: Watchlist) => {
    setRemoving(list.id)
    setError('')
    setNotice('')
    try {
      await moviesApi.deleteWatchlist(list.id)
      setConfirming('')
      setNotice('Watchlist deleted. Movies stay in the catalog.')
      await load()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setRemoving('')
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <Toolbar className="justify-between gap-x-6 gap-y-3">
        <p className="max-w-2xl text-[13px] leading-relaxed text-muted-foreground">
          Sync IMDb lists on a schedule. New titles are added to the catalog and watched for releases.
          {!canWrite && ' Changing watchlists requires settings write access.'}
        </p>
        {canWrite && lists?.length !== 0 && (
          <Button onClick={() => setEditing(emptyWatchlist(profiles, roots))}>
            <PlusIcon data-icon="inline-start" />
            New watchlist
          </Button>
        )}
      </Toolbar>

      {error && <ErrorNote onRetry={() => void load()}>{error}</ErrorNote>}
      {notice && <Callout tone="success">{notice}</Callout>}

      {lists === null ? (
        <LoadingState>Loading watchlists…</LoadingState>
      ) : lists.length === 0 ? (
        <EmptyState
          icon={ListChecksIcon}
          title="No watchlists yet"
          description="Add one to import an IMDb list automatically."
          action={
            canWrite && (
              <Button variant="outline" onClick={() => setEditing(emptyWatchlist(profiles, roots))}>
                <PlusIcon data-icon="inline-start" />
                New watchlist
              </Button>
            )
          }
        />
      ) : (
        <RowList>
          {lists.map((list) => (
            <li key={list.id} className="space-y-3 px-4 py-3.5">
              <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
                <div className="min-w-0 flex-1 basis-64">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                    {list.name || 'Untitled watchlist'}
                    <Badge variant="neutral">{list.monitor ? 'Monitored' : 'Not monitored'}</Badge>
                  </p>
                  {list.url && (
                    <a href={list.url} target="_blank" rel="noreferrer" className="mt-0.5 block text-xs break-all text-primary underline-offset-4 hover:underline">
                      {list.url}
                    </a>
                  )}
                  <p className="mt-0.5 text-xs text-muted-foreground">
                    {pluralize(strings(list.imdbIds).length, 'IMDb ID')} · every {list.intervalHours}h
                    {list.lastSyncAt ? ` · last sync ${formatAge(list.lastSyncAt)}` : ' · never synced'}
                  </p>
                  {list.error && <p className="mt-1 text-xs text-destructive">{list.error}</p>}
                </div>
                {canWrite && (
                  <div className="flex items-center gap-1">
                    <Button size="sm" variant="outline" disabled={syncing === list.id} onClick={() => void sync(list)}>
                      <ButtonIcon busy={syncing === list.id} icon={RefreshCwIcon} />
                      {syncing === list.id ? 'Syncing…' : 'Sync now'}
                    </Button>
                    <Button size="sm" variant="ghost" onClick={() => setEditing(list)}>
                      <PencilIcon data-icon="inline-start" />
                      Edit
                    </Button>
                    <Button size="icon-sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={`Delete ${list.name || 'watchlist'}`} onClick={() => setConfirming(list.id)}>
                      <Trash2Icon />
                    </Button>
                  </div>
                )}
              </div>
              {confirming === list.id && (
                <Callout
                  tone="danger"
                  title="Delete this watchlist?"
                  action={
                    <>
                      <Button size="sm" variant="outline" onClick={() => setConfirming('')}>
                        Cancel
                      </Button>
                      <Button size="sm" variant="destructive" disabled={removing === list.id} onClick={() => void remove(list)}>
                        <ButtonIcon busy={removing === list.id} icon={Trash2Icon} />
                        Delete
                      </Button>
                    </>
                  }
                >
                  Movies and files stay in the catalog.
                </Callout>
              )}
            </li>
          ))}
        </RowList>
      )}

      {canWrite && editing && (
        <WatchlistDialog
          list={editing}
          profiles={profiles}
          roots={roots}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            setEditing(null)
            setNotice(`Saved “${saved.name || 'watchlist'}”.`)
            notifyMoviesChanged()
            void load()
          }}
        />
      )}
    </div>
  )
}

function MovieReleaseDialog({
  movie,
  onClose,
  onGrabbed,
}: {
  movie: Movie
  onClose: () => void
  onGrabbed: (id: string) => void
}) {
  const { can } = useAuth()
  const [releases, setReleases] = useState<MovieRelease[] | null>(null)
  const [searching, setSearching] = useState(true)
  const [grabbing, setGrabbing] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [queueHref, setQueueHref] = useState('#usenet')
  const [confirmRelease, setConfirmRelease] = useState('')
  const controller = useRef<AbortController | null>(null)

  const search = useCallback(
    async (signal: AbortSignal) => {
      try {
        const found = await moviesApi.searchReleases(movie.id, signal)
        if (!signal.aborted) {
          setReleases(found)
          setError('')
        }
      } catch (cause) {
        if (!signal.aborted) setError(errorMessage(cause))
      } finally {
        if (!signal.aborted) setSearching(false)
      }
    },
    [movie.id],
  )

  const runSearch = () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setSearching(true)
    setReleases(null)
    setError('')
    setNotice('')
    void search(request.signal)
  }

  useEffect(() => {
    const request = new AbortController()
    controller.current = request
    // eslint-disable-next-line react-hooks/set-state-in-effect -- results are applied after the request settles
    void search(request.signal)
    return () => request.abort()
  }, [search])

  const grab = async (release: MovieRelease) => {
    setConfirmRelease('')
    setGrabbing(release.id)
    setError('')
    setNotice('')
    try {
      await moviesApi.grab(movie.id, release.id, !release.decision.allowed)
      onGrabbed(movie.id)
      setQueueHref(release.protocol === 'torrent' ? '#torrents' : '#usenet')
      setNotice('Download queued.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setGrabbing('')
    }
  }

  const bestId = releases?.find((release) => release.decision.allowed)?.id

  return (
    <MovieDialog
      title="Choose a release"
      description={`${movie.metadata.title || 'Untitled'}${movie.metadata.year > 0 ? ` (${movie.metadata.year})` : ''}. Compare releases and pick one to download.`}
      onClose={onClose}
      size="xl"
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <p className="max-w-2xl text-[13px] leading-relaxed text-muted-foreground">
            {movie.monitored
              ? 'Automatic downloads are on for this movie, so Constellarr may also pick releases on its own.'
              : 'Manual selection: only the release you choose here downloads.'}
          </p>
          <Button variant="outline" disabled={searching} onClick={runSearch}>
            <ButtonIcon busy={searching} icon={SearchIcon} />
            {searching ? 'Searching…' : 'Search again'}
          </Button>
        </div>

        {error && <ErrorNote onRetry={releases === null && !searching ? runSearch : undefined}>{error}</ErrorNote>}
        {notice && (
          <Callout tone="success">
            {notice}
            {can('downloads.read') && (
              <>
                {' '}
                <a href={queueHref} onClick={onClose} className="font-semibold underline underline-offset-4">
                  View download
                </a>
              </>
            )}
          </Callout>
        )}

        {releases === null ? (
          searching ? (
            <div className="space-y-3">
              <LoadingState>Searching indexers…</LoadingState>
              <Card className="gap-0 py-0">
                <div className="divide-y divide-border">
                  {[0, 1, 2].map((item) => (
                    <div key={item} className="space-y-2 px-4 py-3.5">
                      <Skeleton className="h-4 w-3/4" />
                      <Skeleton className="h-3 w-1/2" />
                    </div>
                  ))}
                </div>
              </Card>
            </div>
          ) : (
            !error && <EmptyState icon={SearchIcon} title="No results yet" description="Search again to retry." />
          )
        ) : releases.length === 0 ? (
          <EmptyState icon={SearchIcon} title="No releases found" description="No indexer returned a release for this movie. Search again later or check your indexer settings." />
        ) : (
          <RowList>
            {releases.map((release) => {
              const decision = release.decision
              const reasons = strings(decision.reasons)
              const details = [
                decision.details.resolution && !decision.details.quality.includes(String(decision.details.resolution)) ? `${decision.details.resolution}p` : '',
                decision.details.source,
                decision.details.codec,
                decision.details.audio,
                decision.details.hdr,
                decision.details.group,
                decision.details.edition,
                decision.details.proper ? 'Proper' : '',
                decision.details.language,
              ].filter(Boolean)
              return (
                <li key={release.id} className="grid gap-x-5 gap-y-3 px-4 py-3.5 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-start">
                  <div className="min-w-0 space-y-1.5">
                    <p className="text-sm leading-snug font-semibold break-words">{release.title}</p>
                    <div className="flex flex-wrap items-center gap-1.5">
                      {decision.details.quality && <Badge>{decision.details.quality}</Badge>}
                      <Badge variant="neutral">{release.protocol === 'torrent' ? 'Torrent' : 'Usenet'}</Badge>
                      {decision.upgrade && <Badge variant="success">Upgrade</Badge>}
                      <Badge variant={decision.allowed ? 'success' : 'warning'}>{decision.allowed ? 'Allowed' : 'Rejected'}</Badge>
                    </div>
                    <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground tabular-nums">
                      {dotted([
                        <span className="font-mono">{formatBytes(release.size)}</span>,
                        <time dateTime={release.published} title={formatDateTime(release.published)}>
                          {formatAge(release.published)}
                        </time>,
                        release.source,
                        release.protocol === 'torrent' && release.seeders !== undefined && `${release.seeders} seeders`,
                        <span>Score <span className="font-mono">{decision.score}</span></span>,
                      ])}
                    </p>
                    {details.length > 0 && <p className="text-xs text-faint-foreground">{details.join(' · ')}</p>}
                    {reasons.length > 0 && (
                      <ul className="space-y-0.5 text-xs text-warning">
                        {reasons.map((reason, index) => (
                          <li key={`${reason}-${index}`} className="flex gap-1.5">
                            <TriangleAlertIcon aria-hidden="true" className="mt-px size-3.5 shrink-0" />
                            {reason}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                  <Button
                    variant={decision.allowed ? (release.id === bestId ? 'default' : 'outline') : 'outline'}
                    className={cn('max-sm:w-full', !decision.allowed && 'border-warning/40 text-warning hover:border-warning/60 hover:text-warning')}
                    disabled={!!grabbing || !!notice}
                    aria-label={`${decision.allowed ? 'Download' : 'Override and download'} ${release.title}`}
                    onClick={() => (decision.allowed ? void grab(release) : setConfirmRelease(release.id))}
                  >
                    <ButtonIcon busy={grabbing === release.id} icon={DownloadIcon} />
                    {decision.allowed ? 'Download' : 'Override and download…'}
                  </Button>
                  {confirmRelease === release.id && (
                    <div className="sm:col-span-2">
                      <Callout
                        tone="warning"
                        title="This release does not meet your rules"
                        action={
                          <>
                            <Button size="sm" variant="destructive" disabled={!!grabbing} onClick={() => void grab(release)}>
                              Download anyway
                            </Button>
                            <Button size="sm" variant="outline" onClick={() => setConfirmRelease('')}>
                              Keep browsing
                            </Button>
                          </>
                        }
                      >
                        Downloading it overrides your quality profile.
                      </Callout>
                    </div>
                  )}
                </li>
              )
            })}
          </RowList>
        )}
      </div>
    </MovieDialog>
  )
}

const movieForm = (movie: Movie) => ({
  monitored: movie.monitored,
  profileId: movie.profileId,
  rootId: movie.rootId,
  tags: tagsOf(movie).join(', '),
  collection: movie.collection,
})

type DetailTab = 'overview' | 'history' | 'settings'

function MovieDetailDialog({
  movie,
  profiles,
  roots,
  canWrite,
  canReadSettings,
  canReadSubtitles,
  onClose,
  onSave,
  onRemove,
  onRefreshed,
  onChooseRelease,
  onChanged,
}: {
  movie: Movie
  profiles: MovieProfile[]
  roots: RootFolder[]
  canWrite: boolean
  canReadSettings: boolean
  canReadSubtitles: boolean
  onClose: () => void
  onSave: (movie: Movie) => Promise<Movie>
  onRemove: (id: string) => Promise<void>
  onRefreshed: (movie: Movie) => void
  onChooseRelease: (id: string) => void
  onChanged: () => void
}) {
  const [form, setForm] = useState(() => movieForm(movie))
  const [saving, setSaving] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [renaming, setRenaming] = useState<'preview' | 'apply' | null>(null)
  const [renameResult, setRenameResult] = useState<RenameResult | null>(null)
  const [removing, setRemoving] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const [tab, setTab] = useState<DetailTab>('overview')
  const [history, setHistory] = useState<HistoryEntry[] | null>(null)
  const [historyError, setHistoryError] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const dirty = JSON.stringify(form) !== JSON.stringify(movieForm(movie))

  useEffect(() => {
    const controller = new AbortController()
    moviesApi
      .history(movie.id, controller.signal)
      .then((entries) => {
        if (!controller.signal.aborted) setHistory(entries)
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setHistoryError(errorMessage(cause))
      })
    return () => controller.abort()
  }, [movie.id])

  const save = async () => {
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const saved = await onSave({
        ...movie,
        monitored: form.monitored,
        profileId: form.profileId,
        rootId: form.rootId,
        tags: splitList(form.tags),
        collection: form.collection.trim(),
      })
      setForm(movieForm(saved))
      setNotice('Movie settings saved.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSaving(false)
    }
  }

  const refresh = async () => {
    setRefreshing(true)
    setError('')
    setNotice('')
    try {
      onRefreshed(await moviesApi.refresh(movie.id))
      setNotice('Metadata refreshed.')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setRefreshing(false)
    }
  }

  const runRename = async (preview: boolean) => {
    setRenaming(preview ? 'preview' : 'apply')
    setError('')
    setNotice('')
    try {
      const result = await moviesApi.rename(movie.id, preview)
      setRenameResult(result)
      if (!preview && result.applied) onChanged()
      setNotice(
        preview
          ? `${pluralize(result.files.length, 'file')} checked. Nothing changed yet.`
          : result.applied
            ? 'Files renamed.'
            : 'Rename applied with no changes.',
      )
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setRenaming(null)
    }
  }

  const remove = async () => {
    setRemoving(true)
    setError('')
    try {
      await onRemove(movie.id)
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setRemoving(false)
    }
  }

  const files = movieFiles(movie)
  const metadata = movie.metadata
  const title = metadata.title || 'Untitled'
  const rating = ratingValue(movie)
  const runtime = runtimeText(movie)
  const file = bestFile(movie)
  const detailTabs: TabItem<DetailTab>[] = [
    { id: 'overview', label: 'Overview' },
    { id: 'history', label: 'History', count: history?.length ?? 0 },
    { id: 'settings', label: 'Settings' },
  ]
  const joined = (values: string[] | null) => strings(values).join(', ') || 'Unknown'
  const panel = (id: DetailTab) => tabPanelProps('movie-detail', id, tab === id)

  return (
    <MovieDialog
      title={title}
      description={`${yearText(metadata.year)} · ${statusLabels[stateKey(movie)] ?? stateKey(movie)}`}
      variant="sheet"
      size="lg"
      onClose={onClose}
      header={
        // The hero stretches its poster to the text height; keep it at its own ratio, top aligned.
        <div className="contents [&_div.isolate]:self-start">
          <MediaHero
            title={title}
            poster={metadata.poster}
            kind="movie"
            eyebrow={movie.collection || 'Movie'}
            meta={
              <>
                <span>{yearText(metadata.year)}</span>
                {runtime && <span>{runtime}</span>}
                {metadata.certification && <span>{metadata.certification}</span>}
                {rating !== null && <Rating value={rating} />}
              </>
            }
            badges={
              <>
                <StatusBadge movie={movie} />
                {canReadSettings && <Badge variant="neutral">{profileName(profiles, movie.profileId)}</Badge>}
                <DownloadModeBadge monitored={movie.monitored} />
              </>
            }
            actions={
              <>
                {canWrite && (
                  <Button onClick={() => onChooseRelease(movie.id)}>
                    <SearchIcon data-icon="inline-start" />
                    Choose release
                  </Button>
                )}
                {file && (
                  <Button asChild variant="outline">
                    <a href={moviesApi.fileUrl(movie.id, file.path)} target="_blank" rel="noreferrer" aria-label={`Play ${file.path}`}>
                      <PlayIcon data-icon="inline-start" />
                      Play
                    </a>
                  </Button>
                )}
                {canWrite && (
                  <div className="flex items-center">
                    <Button variant="ghost" size="icon" aria-label="Refresh metadata" title="Refresh metadata" disabled={refreshing} onClick={() => void refresh()}>
                      {refreshing ? <Spinner /> : <RefreshCwIcon />}
                    </Button>
                    <Button variant="ghost" size="icon" aria-label="Edit settings" title="Edit settings" onClick={() => setTab('settings')}>
                      <PencilIcon />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label="Remove from catalog"
                      title="Remove from catalog"
                      className="hover:text-destructive"
                      onClick={() => setConfirmRemove(true)}
                    >
                      <Trash2Icon />
                    </Button>
                  </div>
                )}
              </>
            }
          >
            {metadata.plot || undefined}
          </MediaHero>
        </div>
      }
      footer={
        canWrite && dirty ? (
          <>
            <p role="status" className="mr-auto flex items-center gap-2 text-[13px] text-muted-foreground">
              <span aria-hidden="true" className="size-1.5 rounded-full bg-primary" />
              You have unsaved changes.
            </p>
            <Button variant="ghost" onClick={() => setForm(movieForm(movie))}>
              Discard
            </Button>
            <Button disabled={saving} onClick={() => void save()}>
              <ButtonIcon busy={saving} icon={SaveIcon} />
              Save changes
            </Button>
          </>
        ) : undefined
      }
    >
      <div className="space-y-6">
        <Nearest>
          {movie.error && <Callout tone="danger" title="Last error">{movie.error}</Callout>}
          {confirmRemove && (
            <Callout
              tone="danger"
              title={`Remove ${title} from the catalog?`}
              action={
                <>
                  <Button size="sm" variant="destructive" disabled={removing} onClick={() => void remove()}>
                    <ButtonIcon busy={removing} icon={Trash2Icon} />
                    Yes, remove from catalog
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => setConfirmRemove(false)}>
                    Keep movie
                  </Button>
                </>
              }
            >
              Downloaded files stay on disk and active downloads keep running.
            </Callout>
          )}
          {error && <Callout tone="danger">{error}</Callout>}
          {notice && <Callout tone="success">{notice}</Callout>}
        </Nearest>

        <Tabs label="Movie sections" idBase="movie-detail" items={detailTabs} value={tab} onChange={setTab} />

        {tab === 'overview' && (
          <div {...panel('overview')} className="space-y-8">
            <section className="space-y-3">
              <SectionHeader as="h3" title="File and quality" description={movie.lastSearchAt ? `Last searched for releases ${formatAge(movie.lastSearchAt)}.` : 'Never searched for releases.'} />
              {files.length === 0 ? (
                <EmptyState
                  compact
                  icon={FilmIcon}
                  title="No usable file yet"
                  description={canWrite ? 'Choose a release to download this movie.' : 'A file appears here once the movie is imported.'}
                  action={
                    canWrite && (
                      <Button size="sm" onClick={() => onChooseRelease(movie.id)}>
                        <SearchIcon data-icon="inline-start" />
                        Choose release
                      </Button>
                    )
                  }
                />
              ) : (
                <RowList>
                  {files.map((item) => (
                    <li key={`${item.rootId}-${item.path}`} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                      <div className="min-w-0 flex-1 basis-64 space-y-1.5">
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                          {item.quality && <Badge>{item.quality}</Badge>}
                          {item.missing && <Badge variant="destructive">Missing</Badge>}
                          <span className="font-mono text-xs text-muted-foreground tabular-nums">{formatBytes(item.size)}</span>
                          {item.importedAt && <span className="text-xs text-muted-foreground">Imported {formatAge(item.importedAt)}</span>}
                        </div>
                        <p className="font-mono text-xs break-all text-muted-foreground">{item.path}</p>
                        {item.missing && <p className="text-xs text-warning">File not found on disk. Import a replacement to restore playback.</p>}
                      </div>
                      {!item.missing && (
                        <div className="flex items-center gap-1">
                          <Button asChild size="sm" variant="outline">
                            <a href={moviesApi.fileUrl(movie.id, item.path)} target="_blank" rel="noreferrer" aria-label={`Play ${item.path}`}>
                              <PlayIcon data-icon="inline-start" />
                              Play
                            </a>
                          </Button>
                          <Button asChild size="sm" variant="ghost">
                            <a href={moviesApi.fileUrl(movie.id, item.path)} download aria-label={`Download ${item.path}`}>
                              <FileDownIcon data-icon="inline-start" />
                              Download
                            </a>
                          </Button>
                        </div>
                      )}
                    </li>
                  ))}
                </RowList>
              )}
            </section>

            <section className="space-y-2">
              <SectionHeader as="h3" title="Details" />
              <dl className="grid gap-x-10 sm:grid-cols-2">
                <MetaRow label="Released">{formatDate(releasedTimestamp(movie))}</MetaRow>
                <MetaRow label="Genres">{joined(metadata.genres)}</MetaRow>
                <MetaRow label="Directors">{joined(metadata.directors)}</MetaRow>
                <MetaRow label="Languages">{joined(metadata.languages)}</MetaRow>
                <MetaRow label="Cast">{joined(metadata.cast)}</MetaRow>
                <MetaRow label="Countries">{joined(metadata.countries)}</MetaRow>
                <MetaRow label="IMDb">
                  {metadata.imdbId ? (
                    <a href={`https://www.imdb.com/title/${encodeURIComponent(metadata.imdbId)}/`} target="_blank" rel="noreferrer" className="font-mono text-xs text-primary underline-offset-4 hover:underline">
                      {metadata.imdbId}
                    </a>
                  ) : (
                    'Unknown'
                  )}
                  {rating !== null && (
                    <span className="text-muted-foreground">
                      {' '}· {rating.toFixed(1)}
                      {metadata.votes > 0 ? ` from ${metadata.votes.toLocaleString()} votes` : ''}
                    </span>
                  )}
                </MetaRow>
                <MetaRow label="Added">{formatDate(Date.parse(movie.addedAt) || null)}</MetaRow>
                {tagsOf(movie).length > 0 && <MetaRow label="Tags">{tagsOf(movie).join(', ')}</MetaRow>}
              </dl>
            </section>

            {canReadSubtitles && (
              <section>
                <SectionHeader
                  as="h3"
                  title="Subtitles"
                  description="Search for and manage subtitles for this movie."
                  action={
                    file ? (
                      <Button asChild size="sm" variant="outline">
                        <a href={`#subtitles?kind=movie&id=${encodeURIComponent(movie.id)}`} onClick={onClose}>
                          <CaptionsIcon data-icon="inline-start" />
                          Manage subtitles
                        </a>
                      </Button>
                    ) : (
                      <span className="text-xs text-muted-foreground">Available after the movie is imported</span>
                    )
                  }
                />
              </section>
            )}
          </div>
        )}

        {tab === 'history' && (
          <div {...panel('history')}>
            {historyError ? (
              <ErrorNote>{historyError}</ErrorNote>
            ) : history === null ? (
              <LoadingState>Loading history…</LoadingState>
            ) : history.length === 0 ? (
              <EmptyState compact icon={HistoryIcon} title="No history yet" description="Acquisitions, imports, and refreshes for this movie appear here." />
            ) : (
              <RowList>
                {history.map((entry) => (
                  <li key={entry.id} className="flex flex-wrap items-start gap-x-4 gap-y-1.5 px-4 py-3">
                    <EventBadge type={entry.type} />
                    <span className="min-w-0 flex-1 basis-48 text-sm break-words">{entry.message}</span>
                    <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)} className="text-xs text-muted-foreground">
                      {formatAge(entry.createdAt)}
                    </time>
                  </li>
                ))}
              </RowList>
            )}
          </div>
        )}

        {tab === 'settings' && (
          <div {...panel('settings')}>
            {canWrite ? (
              <div className="space-y-6">
                <FieldGroup title="Downloads and organization">
                  <Switch
                    id="detail-monitored"
                    label="Download automatically"
                    description="Constellarr searches indexers and downloads releases for this movie. Off keeps it in Wanted until you choose a release."
                    checked={form.monitored}
                    onChange={(monitored) => setForm({ ...form, monitored })}
                  />
                  <div className="grid gap-4 sm:grid-cols-2">
                    {canReadSettings && (
                      <Field label="Quality profile" htmlFor="detail-profile">
                        <Select id="detail-profile" className="w-full" value={form.profileId} onChange={(event) => setForm({ ...form, profileId: event.target.value })}>
                          <option value="">Default</option>
                          {profiles.map((profile) => (
                            <option key={profile.id} value={profile.id}>
                              {profile.name}
                            </option>
                          ))}
                        </Select>
                      </Field>
                    )}
                    {canReadSettings && (
                      <Field label="Root folder" htmlFor="detail-root">
                        <Select id="detail-root" className="w-full" value={form.rootId} onChange={(event) => setForm({ ...form, rootId: event.target.value })}>
                          <option value="">Default</option>
                          {roots.map((root) => (
                            <option key={root.id || root.path} value={root.id}>
                              {root.path}
                            </option>
                          ))}
                        </Select>
                      </Field>
                    )}
                    <Field label="Tags" htmlFor="detail-tags" hint="Comma separated.">
                      <Input id="detail-tags" value={form.tags} placeholder="4k, kids" onChange={(event) => setForm({ ...form, tags: event.target.value })} />
                    </Field>
                    <Field label="Collection" htmlFor="detail-collection">
                      <Input id="detail-collection" value={form.collection} placeholder="The Matrix Collection" onChange={(event) => setForm({ ...form, collection: event.target.value })} />
                    </Field>
                  </div>
                  {!canReadSettings ? (
                    <Callout tone="info">The current root folder and quality profile stay as configured on the server.</Callout>
                  ) : (
                    (profiles.length === 0 || roots.length === 0) && (
                      <Callout tone="warning">
                        {roots.length === 0 ? (
                          <>
                            Add a root folder in{' '}
                            <a href="#storage" className="font-semibold underline underline-offset-4">
                              Storage & Paths
                            </a>
                            .
                          </>
                        ) : (
                          'Create a quality profile in the Profiles tab.'
                        )}
                      </Callout>
                    )
                  )}
                </FieldGroup>

                <FieldGroup title="File naming" description="Shows the new paths before anything on disk changes.">
                  <div>
                    <Button variant="outline" disabled={renaming !== null} onClick={() => void runRename(true)}>
                      <ButtonIcon busy={renaming === 'preview'} icon={PencilIcon} />
                      Rename preview
                    </Button>
                  </div>
                  {renameResult && (
                    <div className="well space-y-3 p-3">
                      <p className="text-sm font-semibold">{renameResult.applied ? 'Renamed files' : 'Rename preview'}</p>
                      {renameResult.files.length === 0 ? (
                        <p className="text-xs text-muted-foreground">No files to rename.</p>
                      ) : (
                        <ul className="space-y-2 font-mono text-xs">
                          {renameResult.files.map((item, index) => (
                            <li key={`${item.from}-${index}`} className="break-all">
                              <span className="text-muted-foreground">{item.from}</span>
                              <span className="text-faint-foreground">{' → '}</span>
                              <span>{item.to}</span>
                            </li>
                          ))}
                        </ul>
                      )}
                      {!renameResult.applied && renameResult.files.length > 0 && (
                        <Button size="sm" variant="outline" disabled={renaming !== null} onClick={() => void runRename(false)}>
                          <ButtonIcon busy={renaming === 'apply'} icon={CheckIcon} />
                          Apply rename
                        </Button>
                      )}
                    </div>
                  )}
                </FieldGroup>

                <FieldGroup title="Remove from catalog" description="Removing forgets the catalog entry only. Files and downloads are untouched.">
                  <div>
                    <Button variant="outline" className="text-destructive hover:text-destructive" onClick={() => setConfirmRemove(true)}>
                      <Trash2Icon data-icon="inline-start" />
                      Remove from catalog
                    </Button>
                  </div>
                </FieldGroup>
              </div>
            ) : (
              <div className="space-y-3">
                <dl className="grid gap-x-10 sm:grid-cols-2">
                  <MetaRow label="Download mode">{downloadModeLabel(movie.monitored)}</MetaRow>
                  <MetaRow label="Quality profile">{canReadSettings ? profileName(profiles, movie.profileId) : movie.profileId ? 'Configured profile' : 'Default'}</MetaRow>
                  <MetaRow label="Root folder">
                    {canReadSettings
                      ? roots.find((root) => root.id === movie.rootId)?.path || movie.rootId || 'Default'
                      : movie.rootId
                        ? 'Configured root folder'
                        : 'Default'}
                  </MetaRow>
                  <MetaRow label="Tags">{tagsOf(movie).join(', ') || 'None'}</MetaRow>
                  <MetaRow label="Collection">{movie.collection || 'None'}</MetaRow>
                </dl>
                <Callout tone="info">Editing movie settings requires library write access.</Callout>
              </div>
            )}
          </div>
        )}
      </div>
    </MovieDialog>
  )
}

type ManualFields = {
  title: string
  year: string
  imdbId: string
  released: string
  runtime: string
  certification: string
  genres: string
  directors: string
  cast: string
  poster: string
  plot: string
}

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

function AddMovieDialog({
  movies,
  profiles,
  roots,
  canReadSettings,
  onClose,
  onAdded,
  onOpenMovie,
  onChooseRelease,
}: {
  movies: Movie[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  canReadSettings: boolean
  onClose: () => void
  onAdded: (input: AddMovieInput) => Promise<Movie>
  onOpenMovie: (id: string) => void
  onChooseRelease: (id: string) => void
}) {
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<Title[] | null>(null)
  const [page, setPage] = useState(1)
  const [busy, setBusy] = useState<'search' | 'add' | null>(null)
  const [error, setError] = useState('')
  const [added, setAdded] = useState<Movie | null>(null)
  const [searchFailed, setSearchFailed] = useState(false)
  const [other, setOther] = useState<'imdb' | 'manual'>('imdb')
  const [imdbId, setImdbId] = useState('')
  const [options, setOptions] = useState({
    automatic: false,
    profileId: profiles[0]?.id ?? '',
    rootId: roots[0]?.id ?? '',
    tags: '',
    collection: '',
  })
  const [fields, setFields] = useState<ManualFields>({
    title: '',
    year: '',
    imdbId: '',
    released: '',
    runtime: '',
    certification: '',
    genres: '',
    directors: '',
    cast: '',
    poster: '',
    plot: '',
  })
  // Catalog contents when the dialog opened, so an existing entry is reported instead of a fresh add.
  const [knownIds] = useState(() => new Set(movies.map((movie) => movie.id)))
  const controller = useRef<AbortController | null>(null)
  const confirmation = useRef<HTMLHeadingElement>(null)

  useEffect(() => () => controller.current?.abort(), [])

  useEffect(() => {
    if (added) confirmation.current?.focus()
  }, [added])

  const base = {
    monitored: options.automatic,
    profileId: options.profileId,
    rootId: options.rootId,
    tags: splitList(options.tags),
    collection: options.collection.trim(),
  }

  const search = async (nextPage: number) => {
    const term = query.trim()
    if (!term) return
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setBusy('search')
    setError('')
    try {
      const found = await moviesApi.discover(term, nextPage, request.signal)
      if (request.signal.aborted) return
      setResults(found)
      setPage(nextPage)
    } catch (cause) {
      if (request.signal.aborted) return
      setError(errorMessage(cause))
      setOther('manual')
      setSearchFailed(true)
    } finally {
      if (!request.signal.aborted) setBusy(null)
    }
  }

  const add = async (input: AddMovieInput) => {
    setBusy('add')
    setError('')
    try {
      setAdded(await onAdded(input))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  const addResult = (candidate: Title) =>
    add(candidate.imdbId ? { imdbId: candidate.imdbId, ...base } : { metadata: candidate, ...base })

  const addByImdb = () => {
    const id = imdbId.trim()
    if (!id) {
      setError('Enter an IMDb ID such as tt0111161.')
      return
    }
    return add({ imdbId: id, ...base })
  }

  const addManual = () => {
    if (!fields.title.trim()) {
      setError('Enter at least a title for a manual entry.')
      return
    }
    return add({ metadata: manualTitle(fields), ...base })
  }

  const field = (key: keyof ManualFields, label: string, props: ComponentProps<'input'> = {}) => (
    <Field label={label} htmlFor={`manual-${key}`}>
      <Input id={`manual-${key}`} value={fields[key]} onChange={(event) => setFields({ ...fields, [key]: event.target.value })} {...props} />
    </Field>
  )

  if (added) {
    const title = added.metadata.title || 'Untitled'
    const existed = knownIds.has(added.id)
    return (
      <MovieDialog
        title={existed ? 'Already in your library' : 'Movie added'}
        description={added.monitored ? 'Automatic downloads are enabled for this movie.' : 'Nothing downloads until you choose a release.'}
        onClose={onClose}
        footer={
          <>
            <Button variant="outline" onClick={onClose}>
              Done
            </Button>
            <Button onClick={() => onChooseRelease(added.id)}>
              <SearchIcon data-icon="inline-start" />
              Choose release
            </Button>
          </>
        }
      >
        <div className="flex gap-4 sm:gap-5">
          <Poster title={title} src={added.metadata.poster} kind="movie" className="aspect-[2/3] w-24 shrink-0 rounded-xl ring-1 ring-white/10 sm:w-28" />
          <div className="min-w-0 space-y-2">
            <h3 ref={confirmation} tabIndex={-1} className="font-heading text-lg leading-tight font-bold outline-none focus-visible:ring-2 focus-visible:ring-ring/60">
              {title}
              {added.metadata.year > 0 && <span className="font-normal text-muted-foreground"> ({added.metadata.year})</span>}
            </h3>
            <p className="text-sm text-muted-foreground">
              {existed
                ? 'This movie is already in your library, so nothing changed. Its existing settings stay as they are.'
                : added.monitored
                  ? 'Added with Automatic downloads on. Constellarr searches for releases in the background.'
                  : 'Added to Wanted with automatic downloading off. Nothing was queued or downloaded.'}
            </p>
            <p className="text-sm text-muted-foreground">
              {added.monitored ? 'You can also choose a release yourself.' : 'Next step: choose a release yourself.'}
            </p>
          </div>
        </div>
      </MovieDialog>
    )
  }

  return (
    <MovieDialog title="Add movie" description="Search for a title, then add it to Wanted." onClose={onClose} size="lg">
      <div className="space-y-5">
        <form
          className="flex flex-col gap-2 sm:flex-row"
          onSubmit={(event) => {
            event.preventDefault()
            void search(1)
          }}
        >
          <div className="relative flex-1">
            <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search for a movie title"
              aria-label="Search movie by title"
              className="h-11 pl-9 text-[15px]"
              autoFocus
            />
          </div>
          <Button type="submit" size="lg" disabled={!query.trim() || busy === 'search'}>
            <ButtonIcon busy={busy === 'search'} icon={SearchIcon} />
            {busy === 'search' ? 'Searching…' : 'Search'}
          </Button>
        </form>

        <div className="well px-4 py-3">
          <Switch
            id="add-automatic"
            label="Download automatically"
            description="Let Constellarr search and download matching releases in the background."
            checked={options.automatic}
            onChange={(automatic) => setOptions({ ...options, automatic })}
          />
        </div>

        {error && <Callout tone="danger">{error}</Callout>}

        {results === null ? (
          <EmptyState compact icon={SearchIcon} title="Find the movie you want" description="Results show the poster, year, and rating so you can pick the right one." />
        ) : results.length === 0 ? (
          <EmptyState compact icon={SearchIcon} title="No results" description="Try another title, or add the movie without searching below." />
        ) : (
          <div className="space-y-3">
            <RowList>
              {results.map((candidate) => {
                const match = catalogMatch(movies, candidate)
                return (
                  <li key={`${candidate.imdbId}-${candidate.title}`} className="flex items-center gap-4 px-4 py-3">
                    <div className="flex min-w-0 flex-1 gap-4">
                      <Poster title={candidate.title} src={candidate.poster} kind="movie" className={cn(thumbClass, 'aspect-[2/3] w-14 ring-1 ring-white/10')} />
                      <div className="min-w-0 space-y-1">
                        <p className="text-sm font-semibold">
                          {candidate.title || 'Untitled'} <span className="font-normal text-muted-foreground">{yearText(candidate.year)}</span>
                        </p>
                        <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
                          {dotted([
                            strings(candidate.genres).slice(0, 3).join(', ') || candidate.type || 'Movie',
                            candidate.rating !== null && candidate.rating > 0 && <Rating value={candidate.rating} />,
                          ])}
                        </p>
                        {candidate.plot && <p className="line-clamp-2 text-xs leading-relaxed text-faint-foreground">{candidate.plot}</p>}
                        {match && <p className="text-xs text-warning">Already in your library as {match.metadata.title || 'an existing entry'}.</p>}
                      </div>
                    </div>
                    {match ? (
                      <Button
                        variant="outline"
                        className="shrink-0"
                        onClick={() => {
                          onClose()
                          onOpenMovie(match.id)
                        }}
                      >
                        View details
                      </Button>
                    ) : (
                      <Button className="shrink-0" aria-label={`Add ${candidate.title} (${candidate.year})`} disabled={busy !== null} onClick={() => void addResult(candidate)}>
                        <ButtonIcon busy={busy === 'add'} icon={PlusIcon} />
                        Add
                      </Button>
                    )}
                  </li>
                )
              })}
            </RowList>
            <div className="flex items-center justify-between gap-2">
              <Button variant="outline" size="sm" disabled={page <= 1 || busy !== null} onClick={() => void search(page - 1)}>
                <ChevronLeftIcon data-icon="inline-start" />
                Previous
              </Button>
              <span className="text-xs text-muted-foreground tabular-nums">Page {page}</span>
              <Button variant="outline" size="sm" disabled={results.length === 0 || busy !== null} onClick={() => void search(page + 1)}>
                Next
                <ChevronRightIcon data-icon="inline-end" />
              </Button>
            </div>
          </div>
        )}

        <div className="space-y-3">
          <Disclosure
            title="Library options"
            description={
              canReadSettings
                ? "Quality profile, root folder, tags, and collection. Defaults come from the server's settings."
                : "Tags and collection. Movies use the server's default root folder and quality profile."
            }
          >
            <div className="space-y-4">
              {canReadSettings && roots.length === 0 && (
                <Callout tone="warning">
                  No root folder configured. Add one in{' '}
                  <a href="#storage" className="font-semibold underline underline-offset-4">
                    Storage & Paths
                  </a>{' '}
                  so imports have a destination.
                </Callout>
              )}
              <div className="grid gap-4 sm:grid-cols-2">
                {canReadSettings && (
                  <Field label="Quality profile" htmlFor="add-profile">
                    <Select id="add-profile" className="w-full" value={options.profileId} onChange={(event) => setOptions({ ...options, profileId: event.target.value })}>
                      <option value="">Default</option>
                      {profiles.map((profile) => (
                        <option key={profile.id} value={profile.id}>
                          {profile.name}
                        </option>
                      ))}
                    </Select>
                  </Field>
                )}
                {canReadSettings && (
                  <Field label="Root folder" htmlFor="add-root">
                    <Select id="add-root" className="w-full" value={options.rootId} onChange={(event) => setOptions({ ...options, rootId: event.target.value })}>
                      <option value="">Default</option>
                      {roots.map((root) => (
                        <option key={root.id || root.path} value={root.id}>
                          {root.path}
                        </option>
                      ))}
                    </Select>
                  </Field>
                )}
                <Field label="Tags" htmlFor="add-tags" hint="Comma separated.">
                  <Input id="add-tags" value={options.tags} placeholder="4k, kids" onChange={(event) => setOptions({ ...options, tags: event.target.value })} />
                </Field>
                <Field label="Collection" htmlFor="add-collection">
                  <Input id="add-collection" value={options.collection} placeholder="The Matrix Collection" onChange={(event) => setOptions({ ...options, collection: event.target.value })} />
                </Field>
              </div>
            </div>
          </Disclosure>

          <Disclosure
            title="Add without searching"
            description="Use an IMDb ID or your own details when the movie is missing from search results or no metadata provider is configured."
            defaultOpen={searchFailed}
          >
            <div className="space-y-4">
              <Segmented
                label="Entry method"
                value={other}
                onChange={setOther}
                options={[
                  { value: 'imdb', label: 'IMDb ID' },
                  { value: 'manual', label: 'My own details' },
                ]}
              />
              {other === 'imdb' ? (
                <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                  <Field label="IMDb ID" htmlFor="add-imdb" hint="The metadata provider fills in the details." className="sm:max-w-xs sm:flex-1">
                    <Input id="add-imdb" value={imdbId} onChange={(event) => setImdbId(event.target.value)} placeholder="tt0111161" className="font-mono" />
                  </Field>
                  <Button variant="outline" disabled={busy !== null} onClick={() => void addByImdb()}>
                    <ButtonIcon busy={busy === 'add'} icon={PlusIcon} />
                    Add by IMDb ID
                  </Button>
                </div>
              ) : (
                <div className="space-y-4">
                  <p className="text-xs text-muted-foreground">Details are stored with the movie when no metadata provider is configured.</p>
                  <div className="grid gap-4 sm:grid-cols-2">
                    {field('title', 'Title', { required: true })}
                    {field('year', 'Year', { type: 'number', min: 0 })}
                    {field('imdbId', 'IMDb ID')}
                    {field('released', 'Release date')}
                    {field('runtime', 'Runtime (minutes)', { type: 'number', min: 0 })}
                    {field('certification', 'Certification')}
                    {field('genres', 'Genres', { placeholder: 'Action, Sci-Fi' })}
                    {field('directors', 'Directors')}
                    {field('cast', 'Cast')}
                    {field('poster', 'Poster URL', { type: 'url' })}
                    <Field label="Plot" htmlFor="manual-plot" className="sm:col-span-2">
                      <Textarea id="manual-plot" rows={3} value={fields.plot} onChange={(event) => setFields({ ...fields, plot: event.target.value })} />
                    </Field>
                  </div>
                  <div className="flex justify-end">
                    <Button variant="outline" disabled={busy !== null} onClick={() => void addManual()}>
                      <PlusIcon data-icon="inline-start" />
                      Add with my details
                    </Button>
                  </div>
                </div>
              )}
            </div>
          </Disclosure>
        </div>
      </div>
    </MovieDialog>
  )
}

function ScanDialog({
  movies,
  roots,
  importMode,
  onClose,
  onImported,
}: {
  movies: Movie[]
  roots: RootFolder[]
  importMode: string
  onClose: () => void
  onImported: (movie: Movie) => void
}) {
  const [rootId, setRootId] = useState(roots[0]?.id ?? '')
  const [candidates, setCandidates] = useState<ScanCandidate[] | null>(null)
  const [scanning, setScanning] = useState(false)
  const [importing, setImporting] = useState('')
  const [matches, setMatches] = useState<Record<string, string>>({})
  const [imdbIds, setImdbIds] = useState<Record<string, string>>({})
  const [importedPaths, setImportedPaths] = useState<Record<string, boolean>>({})
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const controller = useRef<AbortController | null>(null)

  useEffect(() => () => controller.current?.abort(), [])

  // A matched id means identity only; imported means a catalog file really sits at this path and root.
  const isImported = (candidate: ScanCandidate) =>
    Boolean(importedPaths[candidate.path]) ||
    movies.some((movie) =>
      availableFiles(movie).some((file) => file.rootId === rootId && file.path === candidate.path),
    )

  const scan = async () => {
    if (!rootId) {
      setError('Choose a root folder to scan.')
      return
    }
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    setScanning(true)
    setCandidates(null)
    setMatches({})
    setImdbIds({})
    setImportedPaths({})
    setError('')
    setNotice('')
    try {
      const found = await moviesApi.scan(rootId, request.signal)
      if (!request.signal.aborted) setCandidates(found)
    } catch (cause) {
      if (!request.signal.aborted) setError(errorMessage(cause))
    } finally {
      if (!request.signal.aborted) setScanning(false)
    }
  }

  const importCandidate = async (candidate: ScanCandidate) => {
    const movieId = matches[candidate.path] ?? candidate.matchedMovieId ?? ''
    const imdbId = (imdbIds[candidate.path] ?? candidate.imdbId ?? '').trim()
    if (!movieId && !imdbId) {
      setError('Match this file to a catalog movie or enter an IMDb ID before importing.')
      return
    }
    setImporting(candidate.path)
    setError('')
    setNotice('')
    try {
      const movie = await moviesApi.importFile({
        rootId,
        path: candidate.path,
        movieId: movieId || undefined,
        imdbId: movieId ? undefined : imdbId || undefined,
      })
      onImported(movie)
      setImportedPaths((previous) => ({ ...previous, [candidate.path]: true }))
      setNotice(`Imported ${candidate.path} into ${movie.metadata.title || 'the catalog'}.`)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setImporting('')
    }
  }

  return (
    <MovieDialog
      title="Scan library"
      description="Scanning is read-only. Matching only preselects a catalog movie; choose Import to link the file."
      onClose={onClose}
      size="xl"
      footer={
        <>
          <p className="mr-auto text-xs text-muted-foreground">Imports follow the configured import mode ({importMode || 'copy'}). Existing files are preserved.</p>
          <Button variant="outline" onClick={onClose}>
            Close
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-end gap-3">
          <Field label="Root folder" htmlFor="scan-root" className="min-w-52 flex-1">
            <Select id="scan-root" className="w-full" value={rootId} onChange={(event) => setRootId(event.target.value)}>
              {roots.length === 0 && <option value="">No root folders configured</option>}
              {roots.map((root) => (
                <option key={root.id || root.path} value={root.id}>
                  {root.path}
                </option>
              ))}
            </Select>
          </Field>
          <Button className="max-sm:w-full" disabled={scanning || !rootId} onClick={() => void scan()}>
            <ButtonIcon busy={scanning} icon={FolderSearchIcon} />
            {scanning ? 'Scanning…' : 'Scan folder'}
          </Button>
        </div>

        {error && <Callout tone="danger">{error}</Callout>}
        {notice && <Callout tone="success">{notice}</Callout>}

        {candidates === null ? (
          <EmptyState
            icon={FolderSearchIcon}
            title={scanning ? 'Scanning folder…' : 'Nothing scanned yet'}
            description="Choose a root folder and scan to list movie files that are not in the catalog."
          />
        ) : candidates.length === 0 ? (
          <EmptyState icon={FolderSearchIcon} title="No movie files found" description="This folder has no movie files that are missing from the catalog." />
        ) : (
          <RowList>
            {candidates.map((candidate) => {
              const targetId = matches[candidate.path] ?? candidate.matchedMovieId ?? ''
              const target = movies.find((movie) => movie.id === targetId)
              const imported = isImported(candidate)
              return (
                <li key={candidate.path} className="space-y-3 px-4 py-3.5">
                  <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                    <div className="min-w-0 flex-1 basis-64 space-y-1">
                      <p className="text-sm font-semibold">
                        {candidate.title || 'Unknown title'}
                        {candidate.year > 0 && <span className="font-normal text-muted-foreground"> ({candidate.year})</span>}
                      </p>
                      <p className="font-mono text-xs break-all text-muted-foreground">{candidate.path}</p>
                      <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
                        {dotted([<span className="font-mono tabular-nums">{formatBytes(candidate.size)}</span>, candidate.quality, candidate.imdbId && <span className="font-mono">{candidate.imdbId}</span>])}
                      </p>
                    </div>
                    {imported ? (
                      <Badge variant="success">Imported</Badge>
                    ) : target ? (
                      <Badge variant="info">Matches {target.metadata.title}</Badge>
                    ) : (
                      <Badge variant="warning">Unmatched</Badge>
                    )}
                  </div>
                  {candidate.error && <p className="text-xs text-destructive">{candidate.error}</p>}
                  {imported && <p className="text-xs text-muted-foreground">This file is already in the catalog under this root. Scan again to refresh the list.</p>}
                  <div className="flex flex-wrap items-end gap-3">
                    <Field label="Match to catalog movie" htmlFor={`scan-movie-${candidate.path}`} className="min-w-52 flex-1">
                      <Select
                        id={`scan-movie-${candidate.path}`}
                        className="w-full"
                        value={targetId}
                        onChange={(event) => setMatches({ ...matches, [candidate.path]: event.target.value })}
                      >
                        <option value="">No catalog match</option>
                        {movies.map((movie) => (
                          <option key={movie.id} value={movie.id}>
                            {movie.metadata.title}
                            {movie.metadata.year > 0 ? ` (${movie.metadata.year})` : ''}
                          </option>
                        ))}
                      </Select>
                    </Field>
                    <Field label="IMDb ID" htmlFor={`scan-imdb-${candidate.path}`} className="w-full sm:w-40">
                      <Input
                        id={`scan-imdb-${candidate.path}`}
                        value={imdbIds[candidate.path] ?? candidate.imdbId ?? ''}
                        placeholder="tt0111161"
                        className="font-mono text-xs"
                        onChange={(event) => setImdbIds({ ...imdbIds, [candidate.path]: event.target.value })}
                      />
                    </Field>
                    <Button variant="outline" className="max-sm:w-full" disabled={importing !== '' || imported} onClick={() => void importCandidate(candidate)}>
                      <ButtonIcon busy={importing === candidate.path} icon={FileDownIcon} />
                      Import
                    </Button>
                  </div>
                </li>
              )
            })}
          </RowList>
        )}
      </div>
    </MovieDialog>
  )
}

type Tab = 'library' | 'wanted' | 'calendar' | 'profiles' | 'watchlists' | 'activity'

export function MoviesPage() {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.libraryWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)
  const [movies, setMovies] = useState<Movie[] | null>(null)
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [config, setConfig] = useState<MovieConfig | null>(null)
  const [loadError, setLoadError] = useState('')
  const [setupError, setSetupError] = useState('')
  const [tab, setTab] = useState<Tab>('library')
  const [detailId, setDetailId] = useState<string | null>(null)
  const [releaseId, setReleaseId] = useState<string | null>(null)
  const [addOpen, setAddOpen] = useState(false)
  const [scanOpen, setScanOpen] = useState(false)
  const [watched, setWatched] = useState<string[]>([])
  const requestId = useRef(0)
  const controller = useRef<AbortController | null>(null)
  const watchTimers = useRef<number[]>([])
  const rootRef = useRef<HTMLDivElement>(null)

  // App keeps the movies route mounted but hidden; skip background work while it is off screen.
  const pageVisible = useCallback(() => {
    const root = rootRef.current
    return (
      root !== null &&
      document.visibilityState === 'visible' &&
      !root.closest('[hidden]') &&
      !root.closest('[inert]')
    )
  }, [])

  const reload = useCallback(async () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    const id = requestId.current + 1
    requestId.current = id

    try {
      const list = await moviesApi.list(request.signal)
      if (requestId.current !== id) return
      setMovies(list)
      setLoadError('')
    } catch (cause) {
      if (request.signal.aborted || requestId.current !== id) return
      setLoadError(errorMessage(cause))
    }

    // Profiles and configuration sit behind settings.read; the catalog still loads without them.
    if (!canReadSettings) {
      setProfiles([])
      setConfig(null)
      setSetupError('')
      return
    }

    const [profilesResult, configResult] = await Promise.allSettled([
      moviesApi.profiles(request.signal),
      moviesApi.config(request.signal),
    ])
    if (requestId.current !== id) return
    if (profilesResult.status === 'fulfilled') setProfiles(profilesResult.value)
    if (configResult.status === 'fulfilled') setConfig(configResult.value)
    const failed = [profilesResult, configResult].find((result) => result.status === 'rejected')
    setSetupError(failed ? errorMessage(failed.reason) : '')
  }, [canReadSettings])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void reload()
    return () => controller.current?.abort()
  }, [reload])

  useEffect(() => {
    const refresh = () => void reload()
    window.addEventListener('movies-changed', refresh)
    return () => window.removeEventListener('movies-changed', refresh)
  }, [reload])

  useEffect(
    () => () => {
      watchTimers.current.forEach((timer) => window.clearTimeout(timer))
      watchTimers.current = []
    },
    [],
  )

  // A link such as #movies?open=<id> opens that movie once the catalog has loaded.
  const loaded = movies !== null
  useEffect(() => {
    if (!loaded) return
    const openRequested = () => {
      const id = readRouteQuery().get('open')
      if (!id || !moviesRouteActive()) return
      clearRouteQuery()
      setDetailId(id)
    }
    openRequested()
    window.addEventListener('hashchange', openRequested)
    return () => window.removeEventListener('hashchange', openRequested)
  }, [loaded])

  const watchMovie = useCallback((id: string) => {
    setWatched((previous) => (previous.includes(id) ? previous : [...previous, id]))
    watchTimers.current.push(
      window.setTimeout(
        () => setWatched((previous) => previous.filter((item) => item !== id)),
        5 * 60_000,
      ),
    )
  }, [])

  const saveMovie = useCallback(async (movie: Movie) => {
    const saved = await moviesApi.update(movie)
    setMovies((list) => list?.map((item) => (item.id === saved.id ? saved : item)) ?? list)
    notifyMoviesChanged()
    return saved
  }, [])

  const removeMovie = useCallback(async (id: string) => {
    await moviesApi.remove(id)
    setMovies((list) => list?.filter((item) => item.id !== id) ?? list)
    notifyMoviesChanged()
  }, [])

  const addMovie = useCallback(async (input: AddMovieInput) => {
    const movie = await moviesApi.add(input)
    setMovies((list) => (list ? [movie, ...list.filter((item) => item.id !== movie.id)] : [movie]))
    notifyMoviesChanged()
    return movie
  }, [])

  const bulkEdit = useCallback(async (input: BulkEditInput) => {
    const updated = await moviesApi.bulkEdit(input)
    const byId = new Map(updated.map((movie) => [movie.id, movie]))
    setMovies((list) => list?.map((item) => byId.get(item.id) ?? item) ?? list)
    notifyMoviesChanged()
  }, [])

  const mergeMovie = useCallback((movie: Movie) => {
    setMovies((list) => list?.map((item) => (item.id === movie.id ? movie : item)) ?? list)
    notifyMoviesChanged()
  }, [])

  const openMovie = useCallback((id: string) => setDetailId(id), [])

  // Choosing a release needs library.write; the release dialog is only reachable with that right.
  const chooseRelease = useCallback(
    (id: string) => {
      setAddOpen(false)
      setDetailId(null)
      if (canWrite) setReleaseId(id)
    },
    [canWrite],
  )

  const activeCount = (movies ?? []).filter((movie) => activeStatuses.has(stateKey(movie))).length
  const shouldPoll = activeCount > 0 || watched.length > 0

  useEffect(() => {
    if (!shouldPoll) return
    let wake: number | undefined
    const tick = () => {
      if (pageVisible()) void reload()
    }
    const onWake = () => {
      window.clearTimeout(wake)
      wake = window.setTimeout(tick, 0)
    }
    const timer = window.setInterval(tick, watchedIntervalMs)
    document.addEventListener('visibilitychange', onWake)
    window.addEventListener('hashchange', onWake)
    return () => {
      window.clearTimeout(wake)
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onWake)
      window.removeEventListener('hashchange', onWake)
    }
  }, [pageVisible, reload, shouldPoll])

  const roots = config?.rootFolders ?? []
  const detailMovie = detailId ? ((movies ?? []).find((movie) => movie.id === detailId) ?? null) : null
  const releaseMovie = releaseId ? ((movies ?? []).find((movie) => movie.id === releaseId) ?? null) : null
  const wantedCount = (movies ?? []).filter(needsFile).length
  const downloadedCount = (movies ?? []).filter((movie) => availableFiles(movie).length > 0).length
  const canReadSubtitles = can('subtitles.read')

  const tabs: TabItem<Tab>[] = [
    { id: 'library', label: 'Library', icon: FilmIcon },
    { id: 'wanted', label: 'Wanted', icon: CircleDashedIcon, count: wantedCount, tone: 'warning' },
    { id: 'calendar', label: 'Calendar', icon: CalendarIcon },
  ]
  if (canReadSettings) {
    tabs.push({ id: 'profiles', label: 'Profiles', icon: SlidersHorizontalIcon, count: profiles.length })
    tabs.push({ id: 'watchlists', label: 'Watchlists', icon: ListChecksIcon })
  }
  tabs.push({ id: 'activity', label: 'Activity', icon: HistoryIcon })
  // A tab can disappear when permissions change; fall back instead of rendering an empty panel.
  const activeTab = tabs.some((item) => item.id === tab) ? tab : 'library'
  const panel = (id: Tab, content: ReactNode) => activeTab === id && <div {...tabPanelProps('movies', id, true)}>{content}</div>

  return (
    <div ref={rootRef} className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Library"
        icon={FilmIcon}
        title="Movies"
        description="Search, organize, and monitor your movie catalog."
        meta={
          movies !== null &&
          movies.length > 0 && (
            <>
              <span className="tabular-nums">{pluralize(movies.length, 'movie')}</span>
              {downloadedCount > 0 && <StatusDot tone="success">{downloadedCount} downloaded</StatusDot>}
              {wantedCount > 0 && <StatusDot tone="warning">{wantedCount} wanted</StatusDot>}
              {activeCount > 0 && <StatusDot tone="info" pulse>{activeCount} in progress</StatusDot>}
            </>
          )
        }
        actions={
          <>
            <Button asChild variant="outline">
              <a href="#usenet">View queue</a>
            </Button>
            {canWrite && (
              <Button onClick={() => setAddOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                Add movie
              </Button>
            )}
          </>
        }
      />

      {loadError && movies !== null && <ErrorNote onRetry={() => void reload()}>Could not refresh the catalog. {loadError}</ErrorNote>}
      {setupError && <ErrorNote onRetry={() => void reload()}>Some movie settings could not be loaded. {setupError}</ErrorNote>}

      {movies === null && !loadError && (
        <div className="space-y-6">
          <LoadingState>Loading movie catalog…</LoadingState>
          <PosterGrid>
            {Array.from({ length: 12 }, (_, index) => (
              <div key={index} className="space-y-2.5">
                <Skeleton className="aspect-[2/3] rounded-xl" />
                <Skeleton className="h-3.5 w-3/4" />
                <Skeleton className="h-3 w-1/2" />
              </div>
            ))}
          </PosterGrid>
        </div>
      )}
      {movies === null && loadError && <ErrorNote onRetry={() => void reload()}>Could not load the movie catalog. {loadError}</ErrorNote>}

      {movies !== null && (
        <>
          <Tabs label="Movie sections" idBase="movies" items={tabs} value={activeTab} onChange={setTab} />

          <div>
            <div {...tabPanelProps('movies', 'library', activeTab === 'library')}>
              <LibraryView
                movies={movies}
                profiles={profiles}
                roots={roots}
                canWrite={canWrite}
                canReadSettings={canReadSettings}
                onOpenMovie={openMovie}
                onScan={() => setScanOpen(true)}
                onAdd={() => setAddOpen(true)}
                onBulkEdit={bulkEdit}
              />
            </div>
            {panel('wanted', <WantedList movies={movies} canWrite={canWrite} onOpenMovie={openMovie} onChooseRelease={chooseRelease} />)}
            {panel('calendar', <CalendarTab onOpenMovie={openMovie} />)}
            {panel('profiles', <QualityProfilesTab profiles={profiles} canWrite={canWriteSettings} onChanged={() => void reload()} />)}
            {panel('watchlists', <WatchlistsTab profiles={profiles} roots={roots} canWrite={canWriteSettings} />)}
            {panel('activity', <ActivityTab movies={movies} onOpenMovie={openMovie} />)}
          </div>
        </>
      )}

      {canWrite && addOpen && (
        <AddMovieDialog
          movies={movies ?? []}
          profiles={profiles}
          roots={roots}
          canReadSettings={canReadSettings}
          onClose={() => setAddOpen(false)}
          onAdded={addMovie}
          onOpenMovie={openMovie}
          onChooseRelease={chooseRelease}
        />
      )}

      {canWrite && canReadSettings && scanOpen && (
        <ScanDialog
          movies={movies ?? []}
          roots={roots}
          importMode={config?.importMode ?? ''}
          onClose={() => setScanOpen(false)}
          onImported={mergeMovie}
        />
      )}

      {detailMovie && (
        <MovieDetailDialog
          key={detailMovie.id}
          movie={detailMovie}
          profiles={profiles}
          roots={roots}
          canWrite={canWrite}
          canReadSettings={canReadSettings}
          canReadSubtitles={canReadSubtitles}
          onClose={() => setDetailId(null)}
          onSave={saveMovie}
          onRemove={removeMovie}
          onRefreshed={mergeMovie}
          onChooseRelease={chooseRelease}
          onChanged={notifyMoviesChanged}
        />
      )}

      {canWrite && releaseMovie && (
        <MovieReleaseDialog key={releaseMovie.id} movie={releaseMovie} onClose={() => setReleaseId(null)} onGrabbed={watchMovie} />
      )}
    </div>
  )
}

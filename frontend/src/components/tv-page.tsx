import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  ActivityIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  CalendarDaysIcon,
  CalendarIcon,
  CheckCheckIcon,
  CheckIcon,
  CircleAlertIcon,
  FolderSearchIcon,
  HistoryIcon,
  LayoutGridIcon,
  LibraryIcon,
  ListFilterIcon,
  ListIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  SearchXIcon,
  SlidersHorizontalIcon,
  TargetIcon,
  TvIcon,
  XIcon,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton, Spinner } from '@/components/ui/feedback'
import { Checkbox, CheckboxInput } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PosterCard, PosterGrid, Rating } from '@/components/ui/media'
import { PageHeader, SectionHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import { AddSeriesDialog } from '@/components/tv-add-dialog'
import { SeriesDetailDialog } from '@/components/tv-detail-dialog'
import { ReleaseDialog } from '@/components/tv-release-dialog'
import { ScanDialog } from '@/components/tv-scan-dialog'
import { EpisodeProgress, HistoryBadge, ListCard, SeriesStatusBadge, StatusBadge } from '@/components/tv-ui'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { moviesApi, type MovieProfile } from '@/lib/movies-api'
import { clearRouteQuery, readRouteQuery, routeOf } from '@/lib/navigation'
import { QualityProfilesTab } from '@/components/movies-page'
import {
  activeStatuses,
  airDateValue,
  bestFile,
  detailFetchLimit,
  episodeCode,
  formatDate,
  formatDateTime,
  manualWantedRows,
  monitorModes,
  ratingText,
  seriesNeedsAttention,
  splitList,
  stateKey,
  statusLabel,
  strings,
  tagsOf,
  todayStart,
  wantedRows,
  type WantedRow,
} from '@/components/tv-shared'
import {
  tvApi,
  type AddSeriesInput,
  type BulkSeriesInput,
  type CalendarEntry,
  type Episode,
  type RootFolder,
  type Series,
  type Target,
  type TvConfig,
  type TvHistoryEntry,
} from '@/lib/tv-api'
import { cn } from 'cn'

type Tab = 'library' | 'wanted' | 'calendar' | 'activity' | 'profiles'

type SortField = 'title' | 'year' | 'rating' | 'added' | 'progress' | 'next'

const manualPickPageSize = 25

const sortFields: { value: SortField; label: string }[] = [
  { value: 'title', label: 'Title' },
  { value: 'year', label: 'Year' },
  { value: 'rating', label: 'IMDb rating' },
  { value: 'added', label: 'Date added' },
  { value: 'progress', label: 'Progress' },
  { value: 'next', label: 'Next air date' },
]

function matchesSearch(series: Series, term: string) {
  const metadata = series.metadata
  return [
    metadata.title,
    metadata.imdbId,
    metadata.year > 0 ? String(metadata.year) : '',
    metadata.certification,
    metadata.plot,
    ...strings(metadata.genres),
    ...strings(metadata.directors),
    ...strings(metadata.cast),
    ...tagsOf(series),
  ]
    .join(' ')
    .toLowerCase()
    .includes(term)
}

function sortValue(series: Series, field: SortField, nextAirdates: Map<string, number>) {
  switch (field) {
    case 'title':
      return series.metadata.title || null
    case 'year':
      return series.metadata.year > 0 ? series.metadata.year : null
    case 'rating':
      return typeof series.metadata.rating === 'number' && series.metadata.rating > 0
        ? series.metadata.rating
        : null
    case 'added': {
      const value = Date.parse(series.addedAt)
      return Number.isFinite(value) ? value : null
    }
    case 'progress':
      return series.total > 0 ? series.downloaded / series.total : null
    case 'next':
      return nextAirdates.get(series.id) ?? null
  }
}

// Unknown values stay last in both directions.
function compareSeries(a: Series, b: Series, field: SortField, ascending: boolean, nextAirdates: Map<string, number>) {
  const left = sortValue(a, field, nextAirdates)
  const right = sortValue(b, field, nextAirdates)
  if (left === null && right === null) return 0
  if (left === null) return 1
  if (right === null) return -1
  const result =
    typeof left === 'number' && typeof right === 'number'
      ? left - right
      : String(left).localeCompare(String(right), undefined, { sensitivity: 'base', numeric: true })
  return ascending ? result : -result
}

const emptyBulk = { monitored: 'keep', monitorMode: 'keep', profileId: 'keep', rootId: 'keep', tags: '', clearTags: false }

function BulkBar({
  count,
  profiles,
  roots,
  onClear,
  onApply,
}: {
  count: number
  profiles: MovieProfile[]
  roots: RootFolder[]
  onClear: () => void
  onApply: (input: Omit<BulkSeriesInput, 'ids'>) => Promise<void>
}) {
  const [values, setValues] = useState(emptyBulk)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const apply = async () => {
    const input: Omit<BulkSeriesInput, 'ids'> = {}
    if (values.monitored !== 'keep') input.monitored = values.monitored === 'monitored'
    if (values.monitorMode !== 'keep') input.monitorMode = values.monitorMode
    if (values.profileId !== 'keep') input.profileId = values.profileId
    if (values.rootId !== 'keep') input.rootId = values.rootId
    if (values.clearTags) input.tags = []
    else if (values.tags.trim()) input.tags = splitList(values.tags)
    if (Object.keys(input).length === 0) {
      setOpen(true)
      setError('Choose at least one change to apply.')
      return
    }
    setBusy(true)
    setError('')
    try {
      await onApply(input)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <div
      role="region"
      aria-label="Bulk actions"
      className="sticky bottom-[calc(96px+env(safe-area-inset-bottom))] z-20 rounded-xl border border-border-strong bg-popover/95 p-3 shadow-overlay backdrop-blur-md lg:bottom-4"
    >
      <div className="flex flex-wrap items-center gap-2">
        <p className="px-1 text-sm font-semibold tabular-nums">{count} selected</p>
        <Button variant="ghost" size="sm" onClick={onClear}>
          Clear selection
        </Button>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" size="sm" className="lg:hidden" aria-expanded={open} aria-controls="tv-bulk-fields" onClick={() => setOpen((current) => !current)}>
            <SlidersHorizontalIcon data-icon="inline-start" />
            Settings
          </Button>
          <Button size="sm" disabled={busy} onClick={() => void apply()}>
            {busy ? <Spinner className="text-current" /> : <CheckIcon data-icon="inline-start" />}
            Apply to selected
          </Button>
        </div>
      </div>
      <div id="tv-bulk-fields" className={cn(open ? 'grid' : 'hidden', 'mt-3 gap-2 sm:grid-cols-2 lg:grid lg:grid-cols-5')}>
        <Select
          aria-label="Bulk automatic downloads"
          value={values.monitored}
          onChange={(event) => setValues({ ...values, monitored: event.target.value })}
        >
          <option value="keep">Downloads: keep</option>
          <option value="monitored">Downloads: on</option>
          <option value="unmonitored">Downloads: off</option>
        </Select>
        <Select
          aria-label="Bulk episodes to download"
          value={values.monitorMode}
          onChange={(event) => setValues({ ...values, monitorMode: event.target.value })}
        >
          <option value="keep">Episodes: keep</option>
          {monitorModes.map((mode) => (
            <option key={mode.value} value={mode.value}>
              Episodes: {mode.label}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Bulk quality profile"
          value={values.profileId}
          onChange={(event) => setValues({ ...values, profileId: event.target.value })}
          disabled={profiles.length === 0}
        >
          <option value="keep">Profile: keep</option>
          {profiles.map((item) => (
            <option key={item.id} value={item.id}>
              Profile: {item.name}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Bulk root folder"
          value={values.rootId}
          onChange={(event) => setValues({ ...values, rootId: event.target.value })}
          disabled={roots.length === 0}
        >
          <option value="keep">Root folder: keep</option>
          {roots.map((root) => (
            <option key={root.id || root.path} value={root.id}>
              Root: {root.path}
            </option>
          ))}
        </Select>
        <div className="flex items-center gap-3">
          <Input
            value={values.tags}
            onChange={(event) => setValues({ ...values, tags: event.target.value, clearTags: false })}
            placeholder="Set tags"
            aria-label="Bulk tags"
          />
          <Checkbox
            label="Clear tags"
            checked={values.clearTags}
            onChange={(clearTags) => setValues({ ...values, clearTags, tags: '' })}
            className="shrink-0"
          />
        </div>
      </div>
      {error && (
        <p role="alert" className="mt-2 px-1 text-[13px] text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

function LibrarySkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-6">
      <LoadingState className="sr-only">Loading TV library…</LoadingState>
      <div className="flex gap-2">
        <Skeleton className="h-9 w-full max-w-sm rounded-lg" />
        <Skeleton className="hidden h-9 w-44 rounded-lg sm:block" />
      </div>
      <PosterGrid>
        {Array.from({ length: 10 }, (_, index) => (
          <div key={index} className="space-y-2.5">
            <Skeleton className="aspect-[2/3] w-full rounded-xl" />
            <Skeleton className="h-3.5 w-3/4" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        ))}
      </PosterGrid>
    </div>
  )
}

function LibraryView({
  series,
  profiles,
  roots,
  nextAirdates,
  canWrite,
  canReadSettings,
  onOpen,
  onAdd,
  onScan,
  onBulk,
}: {
  series: Series[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  nextAirdates: Map<string, number>
  canWrite: boolean
  canReadSettings: boolean
  onOpen: (id: string) => void
  onAdd: () => void
  onScan: () => void
  onBulk: (input: BulkSeriesInput) => Promise<void>
}) {
  const [query, setQuery] = useState('')
  const [monitor, setMonitor] = useState('all')
  const [status, setStatus] = useState('all')
  const [genre, setGenre] = useState('all')
  const [cast, setCast] = useState('all')
  const [ratingMin, setRatingMin] = useState('')
  const [ratingMax, setRatingMax] = useState('')
  const [profile, setProfile] = useState('all')
  const [sort, setSort] = useState<SortField>('added')
  const [ascending, setAscending] = useState(false)
  const [view, setView] = useState<'grid' | 'table'>('grid')
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [bulkNotice, setBulkNotice] = useState('')
  const [filtersOpen, setFiltersOpen] = useState(false)

  const statusOptions = useMemo(() => [...new Set(series.map((item) => stateKey(item)))].sort(), [series])
  const genreOptions = useMemo(
    () => [...new Set(series.flatMap((item) => strings(item.metadata.genres)))].sort((a, b) => a.localeCompare(b)),
    [series],
  )
  const castOptions = useMemo(
    () => [...new Set(series.flatMap((item) => strings(item.metadata.cast)))].sort((a, b) => a.localeCompare(b)),
    [series],
  )

  // Status sits in the main toolbar; the badge on the Filters button counts only the secondary filters.
  const filterCount =
    (monitor !== 'all' ? 1 : 0) +
    (genre !== 'all' ? 1 : 0) +
    (cast !== 'all' ? 1 : 0) +
    (profile !== 'all' ? 1 : 0) +
    (ratingMin.trim() || ratingMax.trim() ? 1 : 0)
  const filtered = filterCount > 0 || status !== 'all'

  const clearFilters = () => {
    setMonitor('all')
    setStatus('all')
    setGenre('all')
    setCast('all')
    setProfile('all')
    setRatingMin('')
    setRatingMax('')
  }

  const visible = useMemo(() => {
    const term = query.trim().toLowerCase()
    const min = ratingMin.trim() === '' ? null : Number(ratingMin)
    const max = ratingMax.trim() === '' ? null : Number(ratingMax)
    return series
      .filter((item) => {
        const rating = ratingText(item.metadata.rating)
        return (
          (monitor === 'all' || (monitor === 'monitored') === item.monitored) &&
          (status === 'all' || stateKey(item) === status) &&
          (genre === 'all' || strings(item.metadata.genres).includes(genre)) &&
          (cast === 'all' || strings(item.metadata.cast).includes(cast)) &&
          (profile === 'all' || item.profileId === profile) &&
          (min === null || !Number.isFinite(min) || (rating !== null && Number(rating) >= min)) &&
          (max === null || !Number.isFinite(max) || (rating !== null && Number(rating) <= max)) &&
          (!term || matchesSearch(item, term))
        )
      })
      .sort((a, b) => compareSeries(a, b, sort, ascending, nextAirdates))
  }, [series, query, monitor, status, genre, cast, profile, ratingMin, ratingMax, sort, ascending, nextAirdates])

  const selected = useMemo(() => {
    const ids = new Set(series.map((item) => item.id))
    return new Set([...selectedIds].filter((id) => ids.has(id)))
  }, [selectedIds, series])
  const allVisibleSelected = visible.length > 0 && visible.every((item) => selected.has(item.id))

  const select = (id: string, on: boolean) =>
    setSelectedIds((previous) => {
      const next = new Set(previous)
      if (on) next.add(id)
      else next.delete(id)
      return next
    })

  const toggleVisible = () => setSelectedIds(allVisibleSelected ? new Set() : new Set(visible.map((item) => item.id)))

  const applyBulk = async (input: Omit<BulkSeriesInput, 'ids'>) => {
    await onBulk({ ids: [...selected], ...input })
    setBulkNotice(`Updated ${selected.size} series.`)
    setSelectedIds(new Set())
  }

  if (series.length === 0) {
    return (
      <EmptyState
        icon={TvIcon}
        title="Your TV library is empty"
        description={
          canWrite
            ? 'Add a series to start tracking its episodes, or scan a folder to match files you already have.'
            : 'An administrator or operator can add series and scan folders.'
        }
        action={
          canWrite && (
            <>
              <Button onClick={onAdd}>
                <PlusIcon data-icon="inline-start" />
                Add series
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
    )
  }

  return (
    <div className="flex flex-col gap-4">
      <Toolbar>
        <div className="relative min-w-0 basis-full sm:max-w-sm sm:flex-1 sm:basis-64">
          <SearchIcon
            className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Search title, cast, genre, tag…"
            aria-label="Search series"
            className="pl-9"
          />
        </div>
        <Select aria-label="Filter by status" className="min-w-0 flex-1 sm:w-44 sm:flex-none" value={status} onChange={(event) => setStatus(event.target.value)}>
          <option value="all">All statuses</option>
          {statusOptions.map((value) => (
            <option key={value} value={value}>
              {statusLabel(value)}
            </option>
          ))}
        </Select>
        <Button variant="outline" aria-expanded={filtersOpen} aria-controls="tv-library-filters" onClick={() => setFiltersOpen((open) => !open)}>
          <ListFilterIcon data-icon="inline-start" />
          Filters
          {filterCount > 0 && (
            <Badge variant="solid" aria-label={`${filterCount} active`} className="h-4 min-w-4 px-1 tabular-nums">
              {filterCount}
            </Badge>
          )}
        </Button>
        <div className="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
          <Select aria-label="Sort by" className="min-w-0 flex-1 sm:w-36 sm:flex-none" value={sort} onChange={(event) => setSort(event.target.value as SortField)}>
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
              { value: 'table', label: 'Table view', icon: ListIcon, iconOnly: true },
            ]}
          />
        </div>
      </Toolbar>

      {filtersOpen && (
        <div id="tv-library-filters" className="well grid gap-x-4 gap-y-3 p-4 sm:grid-cols-2 lg:grid-cols-5">
          <Field label="Automatic downloads" htmlFor="tv-filter-monitor">
            <Select id="tv-filter-monitor" className="w-full" value={monitor} onChange={(event) => setMonitor(event.target.value)}>
              <option value="all">All series</option>
              <option value="monitored">Downloading automatically</option>
              <option value="unmonitored">Manual only</option>
            </Select>
          </Field>
          <Field label="Genre" htmlFor="tv-filter-genre">
            <Select id="tv-filter-genre" className="w-full" value={genre} onChange={(event) => setGenre(event.target.value)}>
              <option value="all">Any genre</option>
              {genreOptions.map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Cast" htmlFor="tv-filter-cast">
            <Select id="tv-filter-cast" className="w-full" value={cast} onChange={(event) => setCast(event.target.value)}>
              <option value="all">Any cast member</option>
              {castOptions.map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Quality profile" htmlFor="tv-filter-profile">
            <Select
              id="tv-filter-profile"
              className="w-full"
              value={profile}
              onChange={(event) => setProfile(event.target.value)}
              disabled={profiles.length === 0}
            >
              <option value="all">All profiles</option>
              {profiles.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="IMDb rating" htmlFor="tv-filter-rating-min">
            <div className="grid grid-cols-2 gap-2">
              <Input
                id="tv-filter-rating-min"
                type="number"
                min="0"
                max="10"
                step="0.1"
                inputMode="decimal"
                placeholder="Min"
                value={ratingMin}
                onChange={(event) => setRatingMin(event.target.value)}
              />
              <Input
                type="number"
                min="0"
                max="10"
                step="0.1"
                inputMode="decimal"
                placeholder="Max"
                aria-label="Maximum IMDb rating"
                value={ratingMax}
                onChange={(event) => setRatingMax(event.target.value)}
              />
            </div>
          </Field>
          {filtered && (
            <div className="flex justify-end sm:col-span-full">
              <Button variant="ghost" size="sm" onClick={clearFilters}>
                <XIcon data-icon="inline-start" />
                Clear filters
              </Button>
            </div>
          )}
        </div>
      )}

      {bulkNotice && <Callout tone="success">{bulkNotice}</Callout>}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <p role="status" className="text-[13px] text-muted-foreground tabular-nums">
          {visible.length === series.length ? `${series.length} series` : `${visible.length} of ${series.length} series`}
        </p>
        {canWrite && visible.length > 0 && (
          <Button variant="ghost" size="sm" onClick={toggleVisible}>
            <CheckCheckIcon data-icon="inline-start" />
            {allVisibleSelected ? 'Clear selection' : 'Select all'}
          </Button>
        )}
      </div>

      {visible.length === 0 ? (
        <EmptyState
          icon={SearchXIcon}
          title="No series match"
          description="Try a different search, or relax the filters."
          action={
            filtered && (
              <Button variant="outline" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            )
          }
        />
      ) : view === 'grid' ? (
        <PosterGrid>
          {visible.map((item) => {
            const rating = ratingText(item.metadata.rating)
            const next = nextAirdates.get(item.id)
            return (
              <PosterCard
                key={item.id}
                kind="tv"
                title={item.metadata.title || 'Untitled'}
                poster={item.metadata.poster}
                onOpen={() => onOpen(item.id)}
                selectable={canWrite}
                selected={selected.has(item.id)}
                selectionActive={selected.size > 0}
                onSelectedChange={(on) => select(item.id, on)}
                badge={<SeriesStatusBadge series={item} overlay />}
                meta={
                  <>
                    <span>{item.metadata.year > 0 ? item.metadata.year : 'Year unknown'}</span>
                    {rating && <span aria-hidden="true" className="text-faint-foreground">·</span>}
                    <Rating value={item.metadata.rating} />
                  </>
                }
                footer={
                  <div className="space-y-1">
                    <EpisodeProgress series={item} />
                    {next !== undefined && <p className="text-xs text-muted-foreground">Next episode {formatDate(next)}</p>}
                  </div>
                }
              />
            )
          })}
        </PosterGrid>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-border bg-card shadow-raised">
          <table className="w-full min-w-[60rem] border-collapse text-[13px]">
            <thead className="border-b border-border text-left">
              <tr>
                {canWrite && (
                  <th scope="col" className="w-10 px-3 py-2.5">
                    <CheckboxInput checked={allVisibleSelected} onChange={toggleVisible} aria-label="Select all visible series" />
                  </th>
                )}
                {['Title', 'Status', 'Progress', 'Next air date', 'Rating', 'Automatic downloads', 'Profile', 'Tags'].map((heading) => (
                  <th key={heading} scope="col" className="eyebrow px-3 py-2.5">
                    {heading}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {visible.map((item) => {
                const rating = ratingText(item.metadata.rating)
                const next = nextAirdates.get(item.id)
                const profileName = profiles.find((entry) => entry.id === item.profileId)?.name || item.profileId || 'Default'
                return (
                  <tr key={item.id} className="align-middle transition-colors hover:bg-white/[0.025]">
                    {canWrite && (
                      <td className="px-3 py-2.5">
                        <CheckboxInput
                          checked={selected.has(item.id)}
                          onChange={(event) => select(item.id, event.target.checked)}
                          aria-label={`Select ${item.metadata.title || 'series'}`}
                        />
                      </td>
                    )}
                    <td className="px-3 py-2.5">
                      <button
                        type="button"
                        onClick={() => onOpen(item.id)}
                        className="flex items-center gap-3 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                      >
                        <Poster title={item.metadata.title} src={item.metadata.poster} kind="tv" className="h-12 w-8 shrink-0 rounded" />
                        <span className="min-w-0">
                          <span className="block font-semibold">{item.metadata.title || 'Untitled'}</span>
                          <span className="block text-xs text-muted-foreground">
                            {item.metadata.year > 0 ? item.metadata.year : 'Year unknown'}
                            {item.metadata.imdbId ? ` · ${item.metadata.imdbId}` : ''}
                          </span>
                        </span>
                      </button>
                    </td>
                    <td className="px-3 py-2.5">
                      <SeriesStatusBadge series={item} />
                    </td>
                    <td className="w-48 px-3 py-2.5">
                      <EpisodeProgress series={item} />
                    </td>
                    <td className="px-3 py-2.5 text-muted-foreground tabular-nums">{next !== undefined ? formatDate(next) : 'None'}</td>
                    <td className="px-3 py-2.5 text-muted-foreground tabular-nums">{rating ?? 'Unknown'}</td>
                    <td className="px-3 py-2.5 text-muted-foreground">{item.monitored ? 'Automatic' : 'Manual'}</td>
                    <td className="px-3 py-2.5 text-muted-foreground">{profileName}</td>
                    <td className="px-3 py-2.5">
                      {tagsOf(item).length > 0 ? (
                        <span className="flex flex-wrap gap-1">
                          {tagsOf(item).map((tag) => (
                            <Badge key={tag} variant="neutral">
                              {tag}
                            </Badge>
                          ))}
                        </span>
                      ) : (
                        <span className="text-muted-foreground">None</span>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}

      {canWrite && selected.size > 0 && (
        <BulkBar count={selected.size} profiles={profiles} roots={roots} onClear={() => setSelectedIds(new Set())} onApply={applyBulk} />
      )}
    </div>
  )
}

function WantedItem({
  row,
  manual,
  canWrite,
  onOpenSeries,
  onSearch,
}: {
  row: WantedRow
  manual: boolean
  canWrite: boolean
  onOpenSeries: (id: string) => void
  onSearch: (series: Series, episode: Episode) => void
}) {
  const { series: item, episode } = row
  const at = airDateValue(episode.airDate)
  const upgrade = episode.status === 'cutoff-unmet'
  const current = bestFile(episode)
  const context = `${item.metadata.title || 'Series'} ${episodeCode(episode)}`
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3">
      <Poster title={item.metadata.title} src={item.metadata.poster} kind="tv" className="h-14 w-10 shrink-0 rounded-md" />
      <div className="min-w-0 flex-1 basis-60 space-y-0.5">
        <p className="truncate text-sm font-semibold">{item.metadata.title || 'Untitled'}</p>
        <p className="flex items-baseline gap-2 text-[13px]">
          <span className="shrink-0 font-mono text-xs text-muted-foreground">{episodeCode(episode)}</span>
          <span className="truncate text-foreground/85">{episode.title || 'Untitled episode'}</span>
        </p>
        <p className="text-xs text-muted-foreground">
          {at === null ? 'Air date unknown' : `Aired ${formatDate(at)}`}
          {upgrade && current ? ` · Current file ${current.quality || 'quality unknown'}` : ''}
          {episode.lastSearchAt ? ` · Last search ${formatAge(episode.lastSearchAt)}` : ''}
        </p>
        {manual && (
          <p className="text-xs text-muted-foreground">
            Automatic downloads are off for this series. Search releases and pick one yourself, or turn them on in the
            series details.
          </p>
        )}
        {upgrade && <p className="text-xs text-warning">Below the profile cutoff; an upgrade is wanted.</p>}
        {!manual && at === null && !upgrade && (
          <p className="flex items-center gap-1 text-xs text-warning">
            <CircleAlertIcon aria-hidden="true" className="size-3.5 shrink-0" />
            Waiting for a known air date; automatic searches skip this episode until then.
          </p>
        )}
        {episode.error && <p className="text-xs text-destructive">{episode.error}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="neutral">{manual ? 'Manual' : at === null ? 'Manual choice' : 'Automatic'}</Badge>
        {episode.status && <StatusBadge status={episode.status} />}
        <Button size="sm" variant="ghost" onClick={() => onOpenSeries(item.id)}>
          Open series
        </Button>
        {canWrite && (
          <Button size="sm" variant="outline" aria-label={`Search releases for ${context}`} onClick={() => onSearch(item, episode)}>
            <SearchIcon data-icon="inline-start" />
            Search releases
          </Button>
        )}
      </div>
    </li>
  )
}

function WantedTab({
  active,
  series,
  details,
  canWrite,
  onOpenSeries,
  onGrabbed,
  onLoadDetails,
}: {
  active: boolean
  series: Series[]
  details: Record<string, Series>
  canWrite: boolean
  onOpenSeries: (id: string) => void
  onGrabbed: (id: string) => void
  onLoadDetails: (ids: string[]) => Promise<string[]>
}) {
  const [syncing, setSyncing] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<string>('')
  const [release, setRelease] = useState<{ series: Series; target: Target } | null>(null)
  const [manualOpen, setManualOpen] = useState(false)
  const [manualShown, setManualShown] = useState(manualPickPageSize)
  const [manualLoading, setManualLoading] = useState(false)
  const [manualFailed, setManualFailed] = useState<string[]>([])

  const pendingDetails = series.filter((item) => seriesNeedsAttention(item) && !details[item.id])
  const rows = useMemo(() => wantedRows(series, details), [series, details])
  const searchable = rows.filter((row) => airDateValue(row.episode.airDate) !== null).length
  const manualSeries = useMemo(() => series.filter((item) => !item.monitored), [series])
  const manualIds = useMemo(
    () => manualSeries.slice(0, detailFetchLimit).map((item) => item.id),
    [manualSeries],
  )
  const manualRows = useMemo(() => manualWantedRows(manualSeries, details), [manualSeries, details])
  const manualPending = manualIds.filter((id) => !details[id] && !manualFailed.includes(id)).length
  const manualRequested = useRef<Set<string>>(new Set())

  const loadManual = useCallback(
    async (ids: string[]) => {
      setManualLoading(true)
      setManualFailed(await onLoadDetails(ids))
      setManualLoading(false)
    },
    [onLoadDetails],
  )

  // Manual picks load their episode details only after the row list is expanded; a failed series waits for Retry.
  useEffect(() => {
    if (!manualOpen) return
    const pending = manualIds.filter(
      (id) => !details[id] && !manualRequested.current.has(id) && !manualFailed.includes(id),
    )
    if (pending.length === 0) return
    pending.forEach((id) => manualRequested.current.add(id))
    void loadManual(pending)
  }, [manualOpen, manualIds, details, manualFailed, loadManual])

  const retryManual = () => {
    const failed = manualFailed
    setManualFailed([])
    if (failed.length > 0) void loadManual(failed)
  }

  const openRelease = (item: Series, episode: Episode) =>
    setRelease({ series: item, target: { season: episode.season, episode: episode.number } })

  const runSync = async () => {
    setSyncing(true)
    setError('')
    setResult('')
    try {
      const summary = await tvApi.sync()
      setResult(`Searched ${summary.searched}, queued ${summary.queued}, imported ${summary.imported}.`)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setSyncing(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <SectionHeader
        title="Wanted episodes"
        description={
          <span className="block max-w-xl">
            Aired episodes with automatic downloads on that have no file yet or sit below the profile cutoff. Rows with
            a known air date are searched on the schedule; the rest wait for a date.
            {!canWrite && ' Searching for releases requires library write access.'}
          </span>
        }
        action={
          canWrite && (
            <Button
              variant="outline"
              disabled={syncing || searchable === 0}
              title={searchable === 0 ? 'Nothing has an air date to search yet.' : undefined}
              onClick={() => void runSync()}
            >
              {syncing ? <Spinner className="text-current" /> : <SearchIcon data-icon="inline-start" />}
              {syncing ? 'Searching…' : 'Search missing and upgrades'}
            </Button>
          )
        }
      />

      {error && <ErrorNote onRetry={() => void runSync()}>{error}</ErrorNote>}
      {result && <Callout tone="success">{result}</Callout>}
      {pendingDetails.length > 0 && (
        <LoadingState>
          Loading episode details for {Math.min(pendingDetails.length, detailFetchLimit)} of {pendingDetails.length}{' '}
          series that need attention…
        </LoadingState>
      )}

      {rows.length === 0 ? (
        <EmptyState
          icon={CheckCheckIcon}
          title="Nothing is waiting"
          description="Missing episodes with automatic downloads on, and below-cutoff upgrades, appear here once they have aired."
        />
      ) : (
        <ListCard>
          {rows.map((row) => (
            <WantedItem
              key={row.episode.id}
              row={row}
              manual={false}
              canWrite={canWrite}
              onOpenSeries={onOpenSeries}
              onSearch={openRelease}
            />
          ))}
        </ListCard>
      )}

      {manualSeries.length > 0 && (
        // The toggle event from the inner details element bubbles through the React tree.
        <div onToggle={(event) => event.target instanceof HTMLDetailsElement && setManualOpen(event.target.open)}>
          <Disclosure
            title="Manual picks"
            description={`${manualSeries.length} series with automatic downloads off`}
            icon={TargetIcon}
          >
            <div className="space-y-3">
              <p className="text-[13px] text-muted-foreground">
                The schedule never searches these series. Search releases yourself for the aired episodes they are
                missing. Details load for up to {detailFetchLimit} series at a time.
              </p>
              {manualFailed.length > 0 && (
                <ErrorNote onRetry={retryManual}>
                  Could not load episode details for {manualFailed.length} series with automatic downloads off, so this
                  list is incomplete.
                </ErrorNote>
              )}
              {(manualLoading || manualPending > 0) && <LoadingState>Loading manual series details…</LoadingState>}
              {manualOpen && manualRows.length === 0 && manualPending === 0 && manualFailed.length === 0 && (
                <EmptyState
                  compact
                  title="No aired episodes are missing files"
                  description="Open a series to add episodes or fetch metadata."
                />
              )}
              {manualRows.length > 0 && (
                <p className="text-xs text-muted-foreground tabular-nums">
                  Showing {Math.min(manualShown, manualRows.length)} of {manualRows.length} missing episodes, newest first.
                </p>
              )}
              {manualRows.length > 0 && (
                <ul className="-mx-4 divide-y divide-border border-t border-border">
                  {manualRows.slice(0, manualShown).map((row) => (
                    <WantedItem
                      key={row.episode.id}
                      row={row}
                      manual
                      canWrite={canWrite}
                      onOpenSeries={onOpenSeries}
                      onSearch={openRelease}
                    />
                  ))}
                </ul>
              )}
              {manualRows.length > manualShown && (
                <Button
                  size="sm"
                  variant="outline"
                  aria-label={`Show more missing episodes from manual series (${manualRows.length - manualShown} remaining)`}
                  onClick={() => setManualShown((current) => current + manualPickPageSize)}
                >
                  Show more ({manualRows.length - manualShown} more)
                </Button>
              )}
            </div>
          </Disclosure>
        </div>
      )}

      {release && (
        <ReleaseDialog
          key={`${release.series.id}-${release.target.season}-${release.target.episode}`}
          active={active}
          seriesId={release.series.id}
          seriesTitle={release.series.metadata.title}
          target={release.target}
          onClose={() => setRelease(null)}
          onGrabbed={onGrabbed}
        />
      )}
    </div>
  )
}

function CalendarTab({
  entries,
  error,
  onRetry,
  onOpenSeries,
}: {
  entries: CalendarEntry[] | null
  error: string
  onRetry: () => void
  onOpenSeries: (id: string) => void
}) {
  const groups = useMemo(() => {
    const map = new Map<string, { at: number | null; entries: CalendarEntry[] }>()
    for (const entry of entries ?? []) {
      const at = airDateValue(entry.airDate)
      const key = at === null ? 'unknown' : new Date(at).toLocaleDateString(undefined, { year: 'numeric', month: 'long' })
      const group = map.get(key) ?? { at, entries: [] }
      group.entries.push(entry)
      map.set(key, group)
    }
    return [...map.entries()]
      .map(([key, group]) => ({
        key,
        at: group.at,
        entries: group.entries.sort((a, b) => (airDateValue(a.airDate) ?? 0) - (airDateValue(b.airDate) ?? 0)),
      }))
      .sort((a, b) => (a.at === null ? 1 : b.at === null ? -1 : a.at - b.at))
  }, [entries])

  if (error) return <ErrorNote onRetry={onRetry}>{error}</ErrorNote>
  if (entries === null) {
    return (
      <div aria-busy="true" className="space-y-3">
        <LoadingState>Loading episode air dates…</LoadingState>
        <Skeleton className="h-40 w-full rounded-xl" />
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <SectionHeader
        title="Upcoming and recent episodes"
        description="Air dates come from series metadata. A date-only air date keeps its calendar day in every timezone."
        action={
          <Button asChild variant="outline">
            <a href={tvApi.calendarIcsUrl()} download="constellarr-tv.ics">
              <CalendarIcon data-icon="inline-start" />
              Export .ics
            </a>
          </Button>
        }
      />

      {groups.length === 0 ? (
        <EmptyState
          icon={CalendarDaysIcon}
          title="Nothing on the calendar yet"
          description="Episodes with a known air date appear here. Refresh a series to fetch its schedule."
        />
      ) : (
        groups.map((group) => (
          <section key={group.key} className="space-y-3">
            <SectionHeader as="h3" title={group.key === 'unknown' ? 'Air date unknown' : group.key} />
            <ListCard>
              {group.entries.map((entry) => {
                const at = airDateValue(entry.airDate)
                const aired = at !== null && at <= todayStart()
                return (
                  <li key={entry.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                    <div className="w-11 shrink-0 text-center leading-none">
                      <p className="eyebrow">{at === null ? '' : new Date(at).toLocaleDateString(undefined, { weekday: 'short' })}</p>
                      <p className="mt-1 font-heading text-xl font-bold tabular-nums">{at === null ? '–' : new Date(at).getDate()}</p>
                    </div>
                    <Poster title={entry.seriesTitle} src={entry.poster} kind="tv" className="h-14 w-10 shrink-0 rounded-md" />
                    <div className="min-w-0 flex-1 basis-48">
                      <p className="truncate text-sm font-semibold">{entry.seriesTitle || 'Untitled series'}</p>
                      <p className="flex items-baseline gap-2 text-[13px]">
                        <span className="shrink-0 font-mono text-xs text-muted-foreground">{episodeCode(entry)}</span>
                        <span className="truncate text-foreground/85">{entry.title || 'Untitled episode'}</span>
                      </p>
                    </div>
                    <Badge variant={aired ? 'neutral' : 'info'}>{aired ? 'Aired' : 'Upcoming'}</Badge>
                    <Button size="sm" variant="ghost" onClick={() => onOpenSeries(entry.seriesId)}>
                      Open series
                    </Button>
                  </li>
                )
              })}
            </ListCard>
          </section>
        ))
      )}
    </div>
  )
}

function ActivityTab({
  series,
  onOpenSeries,
}: {
  series: Series[]
  onOpenSeries: (id: string) => void
}) {
  const [seriesId, setSeriesId] = useState('all')
  const [entries, setEntries] = useState<TvHistoryEntry[] | null>(null)
  const [error, setError] = useState('')
  const [reloadKey, setReloadKey] = useState(0)
  const [loadedKey, setLoadedKey] = useState('')
  const requestKey = `${seriesId}#${reloadKey}`

  useEffect(() => {
    const key = `${seriesId}#${reloadKey}`
    const controller = new AbortController()
    const request = seriesId === 'all' ? tvApi.allHistory(controller.signal) : tvApi.history(seriesId, controller.signal)
    request
      .then((result) => {
        if (controller.signal.aborted) return
        setEntries(result)
        setError('')
        setLoadedKey(key)
      })
      .catch((cause) => {
        if (controller.signal.aborted) return
        setError(errorMessage(cause))
        setLoadedKey(key)
      })
    return () => controller.abort()
  }, [seriesId, reloadKey])

  const loading = entries === null || loadedKey !== requestKey
  const titles = useMemo(() => new Map(series.map((item) => [item.id, item])), [series])
  const errored = series.filter((item) => item.error)

  return (
    <div className="flex flex-col gap-6">
      {errored.length > 0 && (
        <section className="space-y-3">
          <SectionHeader as="h3" title="Current errors" description="These series need attention before automation can continue." />
          <ListCard>
            {errored.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <SeriesStatusBadge series={item} />
                <span className="min-w-0 flex-1 basis-56 text-[13px] break-words">
                  <span className="font-semibold">{item.metadata.title || 'Untitled'}</span>
                  <span className="text-destructive"> · {item.error}</span>
                </span>
                <Button size="sm" variant="outline" onClick={() => onOpenSeries(item.id)}>
                  Open series
                </Button>
              </li>
            ))}
          </ListCard>
        </section>
      )}

      <section className="space-y-3">
        <Toolbar>
          <SectionHeader as="h3" title="History" description={loading || entries === null ? 'Loading history…' : `${entries.length} events`} className="mr-auto" />
          <Select aria-label="Filter history by series" className="w-full sm:w-56" value={seriesId} onChange={(event) => setSeriesId(event.target.value)}>
            <option value="all">All series</option>
            {series.map((item) => (
              <option key={item.id} value={item.id}>
                {item.metadata.title || 'Untitled series'}
              </option>
            ))}
          </Select>
          <Button variant="outline" onClick={() => setReloadKey((current) => current + 1)}>
            <RefreshCwIcon data-icon="inline-start" />
            Refresh
          </Button>
        </Toolbar>

        {error && <ErrorNote onRetry={() => setReloadKey((current) => current + 1)}>{error}</ErrorNote>}
        {loading && entries === null && !error && (
          <div aria-busy="true" className="space-y-2">
            <LoadingState>Loading history…</LoadingState>
            <Skeleton className="h-32 w-full rounded-xl" />
          </div>
        )}
        {!loading && entries !== null && entries.length === 0 && (
          <EmptyState
            icon={HistoryIcon}
            title="No history yet"
            description="Grabs, imports, renames, and metadata refreshes are recorded here."
          />
        )}
        {entries !== null && entries.length > 0 && (
          <ListCard>
            {entries.map((entry) => {
              const item = titles.get(entry.seriesId)
              return (
                <li key={entry.id} className="flex flex-wrap items-start gap-x-3 gap-y-2 px-4 py-3">
                  <div className="w-28 shrink-0 pt-0.5">
                    <HistoryBadge type={entry.type} />
                  </div>
                  <div className="min-w-0 flex-1 basis-60">
                    <p className="text-[13px] break-words">{entry.message}</p>
                    <p className="text-xs text-muted-foreground">
                      {item?.metadata.title || 'Series no longer in the library'} ·{' '}
                      <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)}>
                        {formatAge(entry.createdAt)}
                      </time>
                    </p>
                  </div>
                  {item && (
                    <Button size="sm" variant="ghost" onClick={() => onOpenSeries(item.id)}>
                      Open series
                    </Button>
                  )}
                </li>
              )
            })}
          </ListCard>
        )}
      </section>
    </div>
  )
}

function ProfilesTab({ profiles, canWrite, onChanged }: { profiles: MovieProfile[]; canWrite: boolean; onChanged: () => void }) {
  return (
    <div className="flex flex-col gap-4">
      <SectionHeader
        title="Quality profiles"
        description="TV uses the same quality profiles as movies, including the cutoff and release scoring rules. Changes here apply to both libraries."
      />
      <QualityProfilesTab profiles={profiles} canWrite={canWrite} onChanged={onChanged} />
    </div>
  )
}

export function TVPage({ active }: { active: boolean }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.libraryWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)
  const canReadSubtitles = can('subtitles.read')
  const [series, setSeries] = useState<Series[] | null>(null)
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [config, setConfig] = useState<TvConfig | null>(null)
  const [calendar, setCalendar] = useState<CalendarEntry[] | null>(null)
  const [calendarError, setCalendarError] = useState('')
  const [details, setDetails] = useState<Record<string, Series>>({})
  const [loadError, setLoadError] = useState('')
  const [setupError, setSetupError] = useState('')
  const [tab, setTab] = useState<Tab>('library')
  const [detailId, setDetailId] = useState<string | null>(null)
  const [addOpen, setAddOpen] = useState(false)
  const [scanOpen, setScanOpen] = useState(false)
  // Series-wide release search started from the add dialog confirmation.
  const [addedRelease, setAddedRelease] = useState<{ id: string; title: string } | null>(null)
  const [watched, setWatched] = useState<string[]>([])
  const controller = useRef<AbortController | null>(null)
  const requestId = useRef(0)
  const detailIdRef = useRef<string | null>(null)
  const wantedIdsRef = useRef<string[]>([])
  const watchTimers = useRef<number[]>([])

  const loadDetails = useCallback(async (ids: string[], signal?: AbortSignal) => {
    const unique = [...new Set(ids)].filter(Boolean).slice(0, detailFetchLimit)
    if (unique.length === 0) return []
    const results = await Promise.allSettled(unique.map((id) => tvApi.detail(id, signal)))
    if (signal?.aborted) return []
    setDetails((previous) => {
      const next = { ...previous }
      results.forEach((result) => {
        if (result.status !== 'fulfilled') return
        const fetched = result.value
        const current = next[fetched.id]
        next[fetched.id] = { ...current, ...fetched, episodes: fetched.episodes ?? current?.episodes }
      })
      return next
    })
    // Callers that need to retry failed series get the ids the detail call could not load.
    return unique.filter((_, index) => results[index].status === 'rejected')
  }, [])

  const reload = useCallback(async () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    const id = requestId.current + 1
    requestId.current = id

    const [listResult, calendarResult, profilesResult, configResult] = await Promise.allSettled([
      tvApi.list(request.signal),
      tvApi.calendar(request.signal),
      // Profiles and TV configuration sit behind settings.read; resolved stand-ins avoid a 403 fetch.
      canReadSettings ? moviesApi.profiles(request.signal) : Promise.resolve([] as MovieProfile[]),
      canReadSettings ? tvApi.config(request.signal) : Promise.resolve(null),
    ])
    if (requestId.current !== id) return

    if (listResult.status === 'fulfilled') {
      setSeries(listResult.value)
      setLoadError('')
    } else {
      setLoadError(errorMessage(listResult.reason))
    }
    if (calendarResult.status === 'fulfilled') {
      setCalendar(calendarResult.value)
      setCalendarError('')
    } else {
      setCalendarError(errorMessage(calendarResult.reason))
    }
    if (canReadSettings) {
      if (profilesResult.status === 'fulfilled') setProfiles(profilesResult.value)
      if (configResult.status === 'fulfilled') setConfig(configResult.value)
      const failedSettings = [profilesResult, configResult].find((result) => result.status === 'rejected')
      setSetupError(failedSettings ? errorMessage(failedSettings.reason) : '')
    } else {
      setProfiles([])
      setConfig(null)
      setSetupError('')
    }

    const ids = [detailIdRef.current, ...wantedIdsRef.current].filter((value): value is string => Boolean(value))
    if (ids.length > 0) await loadDetails(ids, request.signal)
  }, [canReadSettings, loadDetails])

  const live = useMemo(() => {
    const listActive = (series ?? []).some((item) => activeStatuses.has(stateKey(item)))
    const detailActive = Object.values(details).some((item) =>
      (item.episodes ?? []).some((episode) => activeStatuses.has(episode.status)),
    )
    return listActive || detailActive
  }, [series, details])
  const pollMs = live || watched.length > 0 ? 5000 : 60000

  // The page stays mounted while hidden; poll only on the TV route and pause when the tab is backgrounded.
  useEffect(() => {
    if (!active) return
    let wake: number | undefined
    const tick = () => {
      if (document.visibilityState === 'visible') void reload()
    }
    tick()
    const timer = window.setInterval(tick, pollMs)
    const onWake = () => {
      window.clearTimeout(wake)
      wake = window.setTimeout(tick, 0)
    }
    document.addEventListener('visibilitychange', onWake)
    return () => {
      window.clearTimeout(wake)
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onWake)
      controller.current?.abort()
    }
  }, [active, pollMs, reload])

  useEffect(() => {
    const refresh = () => void reload()
    window.addEventListener('tv-changed', refresh)
    return () => window.removeEventListener('tv-changed', refresh)
  }, [reload])

  useEffect(
    () => () => {
      watchTimers.current.forEach((timer) => window.clearTimeout(timer))
      watchTimers.current = []
    },
    [],
  )

  // Episode details are fetched for series that can contribute missing or upgrade rows, not the whole library.
  useEffect(() => {
    if (!active || tab !== 'wanted' || series === null) return
    const ids = series.filter(seriesNeedsAttention).map((item) => item.id)
    wantedIdsRef.current = ids
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetches settle
    void loadDetails(ids)
  }, [active, tab, series, loadDetails])

  // Stop background detail polls once the wanted tab is no longer visible.
  useEffect(() => {
    if (tab !== 'wanted') wantedIdsRef.current = []
  }, [tab])

  const watchSeries = useCallback((id: string) => {
    setWatched((previous) => (previous.includes(id) ? previous : [...previous, id]))
    watchTimers.current.push(
      window.setTimeout(() => setWatched((previous) => previous.filter((item) => item !== id)), 5 * 60_000),
    )
  }, [])

  const openSeries = useCallback(
    (id: string) => {
      setDetailId(id)
      detailIdRef.current = id
      void loadDetails([id])
    },
    [loadDetails],
  )

  // #tv-shows?open=<id> opens that series once the library has loaded, then drops the query.
  useEffect(() => {
    const openLinked = () => {
      if (series === null || routeOf(window.location.hash) !== 'tv-shows') return
      const id = readRouteQuery().get('open')
      if (!id) return
      clearRouteQuery()
      if (series.some((item) => item.id === id)) openSeries(id)
    }
    openLinked()
    window.addEventListener('hashchange', openLinked)
    return () => window.removeEventListener('hashchange', openLinked)
  }, [series, openSeries])

  const addSeries = useCallback(async (input: AddSeriesInput) => {
    const created = await tvApi.add(input)
    setSeries((list) => (list ? [created, ...list.filter((item) => item.id !== created.id)] : [created]))
    return created
  }, [])

  const saveSeries = useCallback(async (updated: Series) => {
    const saved = await tvApi.update(updated.id, updated)
    setSeries(
      (list) =>
        list?.map((item) =>
          item.id === saved.id ? { ...item, ...saved, episodes: saved.episodes ?? item.episodes } : item,
        ) ?? list,
    )
    setDetails((previous) => {
      const current = previous[saved.id]
      return { ...previous, [saved.id]: { ...current, ...saved, episodes: saved.episodes ?? current?.episodes } }
    })
    return saved
  }, [])

  const removeSeries = useCallback(async (id: string, deleteFiles: boolean) => {
    await tvApi.remove(id, deleteFiles)
    setSeries((list) => list?.filter((item) => item.id !== id) ?? list)
    setDetails((previous) => {
      const next = { ...previous }
      delete next[id]
      return next
    })
  }, [])

  const bulkEdit = useCallback(async (input: BulkSeriesInput) => {
    const updated = await tvApi.bulk(input)
    const byId = new Map(updated.map((item) => [item.id, item]))
    setSeries((list) => list?.map((item) => byId.get(item.id) ?? item) ?? list)
  }, [])

  // The import response is not decorated with counts, so refresh the list instead of merging it.
  const mergeImported = useCallback(
    (imported: Series) => {
      void loadDetails([imported.id])
      void reload()
    },
    [loadDetails, reload],
  )

  const nextAirdates = useMemo(() => {
    const map = new Map<string, number>()
    const today = todayStart()
    for (const entry of calendar ?? []) {
      const at = airDateValue(entry.airDate)
      if (at === null || at < today) continue
      const current = map.get(entry.seriesId)
      if (current === undefined || at < current) map.set(entry.seriesId, at)
    }
    return map
  }, [calendar])

  const roots = config?.rootFolders ?? []
  const wantedCount = (series ?? []).reduce((count, item) => count + (item.monitored ? item.wanted : 0), 0)
  const upcomingCount = (calendar ?? []).filter((entry) => (airDateValue(entry.airDate) ?? -1) >= todayStart()).length
  const errorCount = (series ?? []).filter((item) => item.error).length
  const detailSeries = detailId
    ? (details[detailId] ?? (series ?? []).find((item) => item.id === detailId) ?? null)
    : null

  const tabs = [
    { id: 'library' as Tab, label: 'Library', icon: LibraryIcon, count: series?.length },
    { id: 'wanted' as Tab, label: 'Wanted', icon: TargetIcon, count: wantedCount, tone: 'warning' as const },
    { id: 'calendar' as Tab, label: 'Calendar', icon: CalendarDaysIcon, count: upcomingCount },
    { id: 'activity' as Tab, label: 'Activity', icon: ActivityIcon, count: errorCount, tone: 'destructive' as const },
    ...(canReadSettings
      ? [{ id: 'profiles' as Tab, label: 'Profiles', icon: SlidersHorizontalIcon, count: profiles.length }]
      : []),
  ]
  // A tab can disappear when permissions change; fall back instead of rendering an empty panel.
  const activeTab = tabs.some((item) => item.id === tab) ? tab : 'library'
  const panel = (id: Tab) => tabPanelProps('tv', id, activeTab === id)

  let content: ReactNode
  if (series === null) {
    content = loadError ? (
      <ErrorNote onRetry={() => void reload()}>Could not load the TV library. {loadError}</ErrorNote>
    ) : (
      <LibrarySkeleton />
    )
  } else {
    content = (
      <>
        <Tabs label="TV sections" idBase="tv" items={tabs} value={activeTab} onChange={setTab} />
        <div {...panel('library')}>
          <LibraryView
            series={series}
            profiles={profiles}
            roots={roots}
            nextAirdates={nextAirdates}
            canWrite={canWrite}
            canReadSettings={canReadSettings}
            onOpen={openSeries}
            onAdd={() => setAddOpen(true)}
            onScan={() => setScanOpen(true)}
            onBulk={bulkEdit}
          />
        </div>
        <div {...panel('wanted')}>
          {activeTab === 'wanted' && (
            <WantedTab
              active={active}
              series={series}
              details={details}
              canWrite={canWrite}
              onOpenSeries={openSeries}
              onGrabbed={watchSeries}
              onLoadDetails={loadDetails}
            />
          )}
        </div>
        <div {...panel('calendar')}>
          {activeTab === 'calendar' && (
            <CalendarTab entries={calendar} error={calendarError} onRetry={() => void reload()} onOpenSeries={openSeries} />
          )}
        </div>
        <div {...panel('activity')}>
          {activeTab === 'activity' && <ActivityTab series={series} onOpenSeries={openSeries} />}
        </div>
        <div {...panel('profiles')}>
          {activeTab === 'profiles' && (
            <ProfilesTab profiles={profiles} canWrite={canWriteSettings} onChanged={() => void reload()} />
          )}
        </div>
      </>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Library"
        icon={TvIcon}
        title="TV Shows"
        description="Search, organize, and monitor your series, seasons, and episodes."
        actions={
          <>
            {canWrite && canReadSettings && (
              <Button variant="outline" onClick={() => setScanOpen(true)}>
                <FolderSearchIcon data-icon="inline-start" />
                Scan library
              </Button>
            )}
            {canWrite && (
              <Button onClick={() => setAddOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                Add series
              </Button>
            )}
          </>
        }
      />

      {loadError && series !== null && (
        <ErrorNote onRetry={() => void reload()}>Could not refresh the TV library. {loadError}</ErrorNote>
      )}
      {setupError && (
        <ErrorNote onRetry={() => void reload()}>Some TV settings could not be loaded. {setupError}</ErrorNote>
      )}

      {content}

      {canWrite && addOpen && (
        <AddSeriesDialog
          active={active}
          profiles={profiles}
          roots={roots}
          knownSeriesIds={(series ?? []).map((item) => item.id)}
          canReadSettings={canReadSettings}
          onClose={() => setAddOpen(false)}
          onAdded={addSeries}
          onOpenSeries={(id) => {
            setAddOpen(false)
            openSeries(id)
          }}
          onSearchReleases={(created) => {
            setAddOpen(false)
            setAddedRelease({ id: created.id, title: created.metadata.title })
          }}
        />
      )}

      {addedRelease && (
        <ReleaseDialog
          key={addedRelease.id}
          active={active}
          seriesId={addedRelease.id}
          seriesTitle={addedRelease.title}
          target={{ season: -1, episode: 0 }}
          onClose={() => setAddedRelease(null)}
          onGrabbed={watchSeries}
        />
      )}

      {canWrite && canReadSettings && scanOpen && (
        <ScanDialog
          active={active}
          series={series ?? []}
          roots={roots}
          importMode={config?.importMode ?? ''}
          onClose={() => setScanOpen(false)}
          onImported={mergeImported}
        />
      )}

      {detailSeries && (
        <SeriesDetailDialog
          key={detailSeries.id}
          active={active}
          series={detailSeries}
          profiles={profiles}
          roots={roots}
          canWrite={canWrite}
          canReadSettings={canReadSettings}
          canReadSubtitles={canReadSubtitles}
          onClose={() => {
            setDetailId(null)
            detailIdRef.current = null
          }}
          onSave={saveSeries}
          onReload={() => void loadDetails([detailSeries.id])}
          onRemove={removeSeries}
          onGrabbed={watchSeries}
          onChanged={() => void reload()}
        />
      )}
    </div>
  )
}

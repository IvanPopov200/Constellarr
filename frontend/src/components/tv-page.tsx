import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { CalendarIcon, FolderSearchIcon, LayoutGridIcon, ListFilterIcon, ListIcon, PlusIcon, RefreshCwIcon, SearchIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { EmptyState, ErrorNote, Skeleton, SkeletonPosters, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { List, ListRow } from '@/components/ui/list'
import { PosterCard, PosterGrid, Rating } from '@/components/ui/media'
import { PageHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { StatusLabel } from '@/components/ui/status'
import { Segmented, Tabs, tabPanelProps } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { AddSeriesDialog } from '@/components/tv-add-dialog'
import { SeriesDetail } from '@/components/tv-detail'
import { ReleaseDialog } from '@/components/tv-release-dialog'
import { ScanDialog } from '@/components/tv-scan-dialog'
import { useDialog } from '@/components/tv-dialog'
import { WantedSubtitlesList, useWantedSubtitles, type WantedSubtitles } from '@/components/subtitles-wanted'
import { failureText } from '@/components/torrents-shared'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { moviesApi, type MovieProfile } from '@/lib/movies-api'
import { useItemLink } from '@/lib/item-link'
import { QualityProfilesTab } from '@/components/movies-page'
import { readStored, writeStored } from '@/components/movies-model'
import { FilterChip } from '@/components/movies-shared'
import {
  activeStatuses,
  airDateValue,
  detailFetchLimit,
  episodeCode,
  episodeState,
  folderLabel,
  formatDate,
  formatDateTime,
  historyEvent,
  monitorModes,
  normalizeStatus,
  seriesNeedsAttention,
  seriesStateKey,
  seriesStates,
  splitList,
  strings,
  tagsOf,
  todayStart,
  wantedGroups,
  type SeriesStateKey,
} from '@/components/tv-shared'
import { tvApi, type AddSeriesInput, type BulkSeriesInput, type CalendarEntry, type RootFolder, type Series, type Target, type TvConfig, type TvHistoryEntry } from '@/lib/tv-api'
import { cn } from 'cn'

type Tab = 'library' | 'wanted' | 'calendar' | 'history' | 'profiles'

// Each sort runs the way people expect: newest, highest, most complete, and soonest first.
const sorts = {
  added: { label: 'Date added', value: (series: Series) => -Date.parse(series.addedAt) },
  title: { label: 'Title', value: (series: Series) => series.metadata.title || null },
  year: { label: 'Year', value: (series: Series) => (series.metadata.year > 0 ? -series.metadata.year : null) },
  rating: { label: 'Rating', value: (series: Series) => ((series.metadata.rating ?? 0) > 0 ? -(series.metadata.rating ?? 0) : null) },
  progress: { label: 'Progress', value: (series: Series) => (series.total > 0 ? -series.downloaded / series.total : null) },
  next: { label: 'Next airing', value: (series: Series, next: Map<string, number>) => next.get(series.id) ?? null },
}
type Sort = keyof typeof sorts

function matchesSearch(series: Series, term: string) {
  const metadata = series.metadata
  return [metadata.title, metadata.imdbId, String(metadata.year || ''), ...strings(metadata.genres), ...strings(metadata.cast), ...tagsOf(series)]
    .join(' ')
    .toLowerCase()
    .includes(term)
}

const prefsKey = 'constellarr.tv.library'
const defaultPrefs = { status: 'all' as SeriesStateKey | 'all', genre: 'all', profile: 'all', minRating: 0, sort: 'added' as Sort, view: 'grid' as 'grid' | 'table' }

const keepBulk = { monitor: 'keep', profileId: 'keep', rootId: 'keep', tags: '', clearTags: false }

function BulkBar({
  count,
  profiles,
  roots,
  onApply,
}: {
  count: number
  profiles: MovieProfile[]
  roots: RootFolder[]
  onApply: (input: Omit<BulkSeriesInput, 'ids'>) => Promise<void>
}) {
  const [values, setValues] = useState(keepBulk)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const input: Omit<BulkSeriesInput, 'ids'> = {}
  if (values.monitor === 'off') input.monitored = false
  else if (values.monitor !== 'keep') Object.assign(input, { monitored: true, monitorMode: values.monitor })
  if (values.profileId !== 'keep') input.profileId = values.profileId
  if (values.rootId !== 'keep') input.rootId = values.rootId
  if (values.clearTags) input.tags = []
  else if (values.tags.trim()) input.tags = splitList(values.tags)
  const changes = Object.keys(input).length

  const apply = async () => {
    setBusy(true)
    setError('')
    try {
      await onApply(input)
      setValues(keepBulk)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div role="region" aria-label="Edit selected series" className="sticky bottom-[calc(76px+env(safe-area-inset-bottom))] z-20 rounded-xl border border-border-strong bg-popover p-3 shadow-overlay animate-in fade-in-0 slide-in-from-bottom-2 motion-reduce:animate-none lg:bottom-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="figures px-1 text-[13.5px] font-semibold">{count} selected</p>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="ghost" size="sm" className="lg:hidden" aria-expanded={open} aria-controls="tv-bulk-fields" onClick={() => setOpen(!open)}>
            {open ? 'Hide changes' : 'Choose changes'}
          </Button>
          <Button size="sm" disabled={busy || changes === 0} onClick={() => void apply()} className="min-w-28" busy={busy}>
            Apply to {count}
          </Button>
        </div>
      </div>
      <div id="tv-bulk-fields" className={cn(open ? 'grid' : 'hidden', 'mt-3 gap-2 sm:grid-cols-2 lg:grid lg:grid-cols-[repeat(3,minmax(0,1fr))_minmax(0,1.4fr)]')}>
        <Select aria-label="Monitoring" value={values.monitor} onChange={(event) => setValues({ ...values, monitor: event.target.value })}>
          <option value="keep">Monitoring: keep</option>
          <option value="off">Unmonitored</option>
          {monitorModes.map((mode) => (
            <option key={mode.value} value={mode.value}>
              Monitor {mode.label.toLowerCase()}
            </option>
          ))}
        </Select>
        <Select aria-label="Quality profile" value={values.profileId} disabled={profiles.length === 0} onChange={(event) => setValues({ ...values, profileId: event.target.value })}>
          <option value="keep">Profile: keep</option>
          {profiles.map((profile) => (
            <option key={profile.id} value={profile.id}>
              {profile.name}
            </option>
          ))}
        </Select>
        <Select aria-label="Root folder" value={values.rootId} disabled={roots.length === 0} onChange={(event) => setValues({ ...values, rootId: event.target.value })}>
          <option value="keep">Root folder: keep</option>
          {roots.map((root) => (
            <option key={root.id || root.path} value={root.id}>
              {folderLabel(root.path)}
            </option>
          ))}
        </Select>
        <div className="flex items-center gap-3">
          <Input value={values.tags} disabled={values.clearTags} onChange={(event) => setValues({ ...values, tags: event.target.value })} placeholder="Replace tags" aria-label="Replace tags" />
          <label className="flex shrink-0 cursor-pointer items-center gap-2 text-[13px] text-muted-foreground">
            <CheckboxInput checked={values.clearTags} onChange={(event) => setValues({ ...values, clearTags: event.target.checked, tags: '' })} />
            Clear
          </label>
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

function LibraryView({
  series,
  profiles,
  roots,
  nextAirdates,
  canWrite,
  onOpen,
  onBulk,
  onAdd,
  onScan,
}: {
  series: Series[]
  profiles: MovieProfile[]
  roots: RootFolder[]
  nextAirdates: Map<string, number>
  canWrite: boolean
  onOpen: (id: string) => void
  onBulk: (input: BulkSeriesInput) => Promise<void>
  onAdd: () => void
  onScan?: () => void
}) {
  const [query, setQuery] = useState('')
  const [prefs, setPrefs] = useState(() => readStored(prefsKey, defaultPrefs))
  // Remembered values from an older build fall back instead of breaking the page.
  const status = prefs.status === 'all' || prefs.status in seriesStates ? prefs.status : 'all'
  const sort = prefs.sort in sorts ? prefs.sort : 'added'
  const { genre, profile, minRating, view } = prefs
  const update = (patch: Partial<typeof defaultPrefs>) => {
    const next = { ...prefs, ...patch }
    setPrefs(next)
    writeStored(prefsKey, next)
  }
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [selecting, setSelecting] = useState(false)
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())

  const statusOptions = useMemo(() => [...new Set(series.map(seriesStateKey))], [series])
  const genreOptions = useMemo(() => [...new Set(series.flatMap((item) => strings(item.metadata.genres)))].sort((a, b) => a.localeCompare(b)), [series])
  const filterCount = (genre !== 'all' ? 1 : 0) + (profile !== 'all' ? 1 : 0) + (minRating > 0 ? 1 : 0)
  const clearFilters = () => {
    setQuery('')
    update({ status: 'all', genre: 'all', profile: 'all', minRating: 0 })
  }
  const chips = [
    status !== 'all' && { label: seriesStates[status].label, clear: { status: 'all' as const } },
    genre !== 'all' && { label: genre, clear: { genre: 'all' } },
    profile !== 'all' && { label: profiles.find((item) => item.id === profile)?.name ?? 'Profile', clear: { profile: 'all' } },
    minRating > 0 && { label: `Rated ${minRating}+`, clear: { minRating: 0 } },
  ].filter((chip) => chip !== false)

  const visible = useMemo(() => {
    const term = query.trim().toLowerCase()
    const value = sorts[sort].value
    return series
      .filter(
        (item) =>
          (status === 'all' || seriesStateKey(item) === status) &&
          (genre === 'all' || strings(item.metadata.genres).includes(genre)) &&
          (profile === 'all' || item.profileId === profile) &&
          (item.metadata.rating ?? 0) >= minRating &&
          (!term || matchesSearch(item, term)),
      )
      .sort((a, b) => {
        const left = value(a, nextAirdates)
        const right = value(b, nextAirdates)
        if (left === null || right === null) return left === right ? 0 : left === null ? 1 : -1
        return typeof left === 'number' && typeof right === 'number' ? left - right : String(left).localeCompare(String(right), undefined, { sensitivity: 'base', numeric: true })
      })
  }, [series, query, status, genre, profile, minRating, sort, nextAirdates])

  // Selections of series that left the library drop out on their own.
  const selected = new Set(series.filter((item) => selectedIds.has(item.id)).map((item) => item.id))
  const allVisibleSelected = visible.length > 0 && visible.every((item) => selected.has(item.id))
  const select = (id: string, on: boolean) =>
    setSelectedIds((previous) => {
      const next = new Set(previous)
      if (on) next.add(id)
      else next.delete(id)
      return next
    })
  // Only the visible series change, so hidden selections survive a filter.
  const toggleVisible = () =>
    setSelectedIds((previous) => {
      const next = new Set(previous)
      for (const item of visible) {
        if (allVisibleSelected) next.delete(item.id)
        else next.add(item.id)
      }
      return next
    })
  const stopSelecting = () => {
    setSelecting(false)
    setSelectedIds(new Set())
  }

  if (series.length === 0) {
    return (
      <EmptyState
        title="No series yet"
        description={canWrite ? 'Add a show to start tracking its episodes, or scan a folder of files you already have.' : 'Someone with library access can add series.'}
        action={
          canWrite && (
            <>
              <Button onClick={onAdd}>Add series</Button>
              {onScan && <Button variant="outline" onClick={onScan}>Scan folder</Button>}
            </>
          )
        }
      />
    )
  }

  const filtered = chips.length > 0 || query.trim() !== ''
  return (
    <div className="flex flex-col gap-4">
      <Toolbar>
        <SearchInput enterKeyHint="search" value={query} onValueChange={setQuery} placeholder={`Search ${series.length} series`} aria-label="Search series" className="min-w-0 flex-1 basis-44 sm:max-w-xs sm:basis-56" />
        <Select aria-label="Status" className="w-36 sm:w-40" value={status} onChange={(event) => update({ status: event.target.value as SeriesStateKey | 'all' })}>
          <option value="all">All series</option>
          {(Object.keys(seriesStates) as SeriesStateKey[])
            .filter((key) => statusOptions.includes(key) || key === status)
            .map((key) => (
              <option key={key} value={key}>
                {seriesStates[key].label}
              </option>
            ))}
        </Select>
        <Select aria-label="Sort by" className="min-w-0 flex-1 basis-28 sm:w-40 sm:flex-none sm:basis-auto" value={sort} onChange={(event) => update({ sort: event.target.value as Sort })}>
          {(Object.keys(sorts) as Sort[]).map((key) => (
            <option key={key} value={key}>
              {sorts[key].label}
            </option>
          ))}
        </Select>
        <Button variant="outline" aria-expanded={filtersOpen} aria-controls="tv-library-filters" aria-label={`Filters${filterCount ? `, ${filterCount} active` : ''}`} onClick={() => setFiltersOpen(!filtersOpen)} className="max-sm:px-3">
          <ListFilterIcon data-icon="inline-start" />
          <span className="max-sm:hidden">Filters</span>
          {filterCount > 0 && <span className="figures text-signal">{filterCount}</span>}
        </Button>
        <Segmented
          label="Layout"
          value={view}
          onChange={(next) => update({ view: next })}
          className="ml-auto"
          options={[
            { value: 'grid', label: 'Posters', icon: LayoutGridIcon, iconOnly: true },
            { value: 'table', label: 'Table', icon: ListIcon, iconOnly: true },
          ]}
        />
        {canWrite && (
          <>
            {onScan && (
              <Button variant="ghost" onClick={onScan} aria-label="Scan folder" className="max-sm:px-2.5">
                <FolderSearchIcon data-icon="inline-start" className="sm:hidden" />
                <span className="max-sm:hidden">Scan folder</span>
              </Button>
            )}
            <Button onClick={onAdd} aria-label="Add series" className="max-sm:px-2.5">
              <PlusIcon data-icon="inline-start" />
              <span className="max-sm:hidden">Add</span>
            </Button>
          </>
        )}
      </Toolbar>

      {filtersOpen && (
        <div id="tv-library-filters" className="flex flex-wrap items-center gap-2 animate-in fade-in-0 slide-in-from-top-1 motion-reduce:animate-none">
          <Select aria-label="Genre" className="min-w-0 flex-1 sm:w-44 sm:flex-none" value={genre} onChange={(event) => update({ genre: event.target.value })}>
            <option value="all">Genre</option>
            {genreOptions.map((value) => (
              <option key={value} value={value}>
                {value}
              </option>
            ))}
          </Select>
          {profiles.length > 0 && (
            <Select aria-label="Quality profile" className="min-w-0 flex-1 sm:w-44 sm:flex-none" value={profile} onChange={(event) => update({ profile: event.target.value })}>
              <option value="all">Profile</option>
              {profiles.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </Select>
          )}
          <Select aria-label="Minimum rating" className="min-w-0 flex-1 sm:w-36 sm:flex-none" value={minRating} onChange={(event) => update({ minRating: Number(event.target.value) })}>
            <option value={0}>Rating</option>
            {[6, 7, 8, 9].map((value) => (
              <option key={value} value={value}>
                Rated {value}+
              </option>
            ))}
          </Select>
        </div>
      )}

      <div className="flex min-h-9 items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5 text-[13px]">
          <p role="status" className="figures mr-1 text-muted-foreground">
            {selecting ? `${selected.size} selected` : visible.length === series.length ? `${series.length} series` : `${visible.length} of ${series.length} series`}
          </p>
          {chips.map((chip) => (
            <FilterChip key={chip.label} label={chip.label} onRemove={() => update(chip.clear)} />
          ))}
          {chips.length > 0 && (
            <Button variant="link" size="sm" className="ml-1 text-muted-foreground" onClick={clearFilters}>
              Clear all
            </Button>
          )}
        </div>
        {canWrite && (
          <div className="flex shrink-0 items-center gap-1 self-start">
            {selecting && visible.length > 0 && (
              <Button variant="ghost" size="sm" onClick={toggleVisible}>
                {allVisibleSelected ? 'Deselect all' : 'Select all'}
              </Button>
            )}
            <Button variant="ghost" size="sm" onClick={selecting ? stopSelecting : () => setSelecting(true)}>
              {selecting ? 'Done' : 'Select'}
            </Button>
          </div>
        )}
      </div>

      {visible.length === 0 ? (
        <EmptyState
          compact
          title="No series match"
          description="Try another search or fewer filters."
          action={filtered && <Button variant="outline" size="sm" onClick={clearFilters}>Clear search and filters</Button>}
        />
      ) : view === 'grid' ? (
        <PosterGrid>
          {visible.map((item) => {
            const key = seriesStateKey(item)
            return (
              <PosterCard
                key={item.id}
                kind="tv"
                title={item.metadata.title || 'Untitled'}
                poster={item.metadata.poster}
                onOpen={() => (selecting ? select(item.id, !selected.has(item.id)) : onOpen(item.id))}
                selectable={selecting}
                selected={selected.has(item.id)}
                selectionActive={selecting}
                onSelectedChange={(on) => select(item.id, on)}
                status={seriesStates[key]}
                owned={key === 'current' && item.downloaded > 0}
                meta={
                  <>
                    {item.metadata.year > 0 && <span>{item.metadata.year}</span>}
                    {item.metadata.year > 0 && <span aria-hidden="true">·</span>}
                    {key === 'unmonitored' ? (
                      <span className="min-w-0 truncate text-faint-foreground">Unmonitored</span>
                    ) : (
                      <span className="figures">{item.total > 0 ? `${item.downloaded} of ${item.total}` : 'No episodes'}</span>
                    )}
                  </>
                }
              />
            )
          })}
        </PosterGrid>
      ) : (
        <Table>
          <TableHead>
            <tr>
              {selecting && (
                <TableHeader className="w-8">
                  <CheckboxInput checked={allVisibleSelected} onChange={toggleVisible} aria-label="Select all visible series" />
                </TableHeader>
              )}
              <TableHeader>Title</TableHeader>
              <TableHeader className="max-sm:hidden">Status</TableHeader>
              <TableHeader className="text-right">Episodes</TableHeader>
              <TableHeader className="max-md:hidden">Next episode</TableHeader>
              <TableHeader className="text-right max-lg:hidden">Rating</TableHeader>
              {profiles.length > 0 && <TableHeader className="max-lg:hidden">Profile</TableHeader>}
            </tr>
          </TableHead>
          <tbody>
            {visible.map((item) => {
              const next = nextAirdates.get(item.id)
              return (
                <TableRow key={item.id} className="cursor-pointer" onClick={() => (selecting ? select(item.id, !selected.has(item.id)) : onOpen(item.id))}>
                  {selecting && (
                    <TableCell onClick={(event) => event.stopPropagation()}>
                      <CheckboxInput checked={selected.has(item.id)} onChange={(event) => select(item.id, event.target.checked)} aria-label={`Select ${item.metadata.title}`} />
                    </TableCell>
                  )}
                  <TableCell>
                    <button
                      type="button"
                      onClick={(event) => {
                        event.stopPropagation()
                        if (selecting) select(item.id, !selected.has(item.id))
                        else onOpen(item.id)
                      }}
                      className="flex items-center gap-3 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <Poster title={item.metadata.title} src={item.metadata.poster} kind="tv" width={32} className="h-12 w-8 shrink-0 rounded" />
                      <span className="min-w-0">
                        <span className="block font-medium">{item.metadata.title || 'Untitled'}</span>
                        <span className="figures block text-xs text-muted-foreground">
                          {item.metadata.year > 0 ? item.metadata.year : ''}
                          <span className="sm:hidden">
                            {item.metadata.year > 0 && ' · '}
                            <StatusLabel state={seriesStates[seriesStateKey(item)]} />
                          </span>
                        </span>
                      </span>
                    </button>
                  </TableCell>
                  <TableCell className="max-sm:hidden">
                    <StatusLabel state={seriesStates[seriesStateKey(item)]} className="text-xs font-medium" />
                  </TableCell>
                  <TableCell className="figures text-right text-muted-foreground">{item.total > 0 ? `${item.downloaded} / ${item.total}` : '–'}</TableCell>
                  <TableCell className="figures text-muted-foreground max-md:hidden">{next !== undefined ? formatDate(next) : '–'}</TableCell>
                  <TableCell className="text-right text-muted-foreground max-lg:hidden">
                    <Rating value={item.metadata.rating} />
                  </TableCell>
                  {profiles.length > 0 && <TableCell className="text-muted-foreground max-lg:hidden">{profiles.find((entry) => entry.id === item.profileId)?.name ?? 'Default'}</TableCell>}
                </TableRow>
              )
            })}
          </tbody>
        </Table>
      )}

      {selecting && selected.size > 0 && (
        <BulkBar
          count={selected.size}
          profiles={profiles}
          roots={roots}
          onApply={async (input) => {
            await onBulk({ ids: [...selected], ...input })
            toast(`Updated ${selected.size} series`, { tone: 'success' })
            stopSelecting()
          }}
        />
      )}
    </div>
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
  onMonitor,
  onSearched,
  subtitles,
  releaseCount,
}: {
  active: boolean
  subtitles?: WantedSubtitles
  releaseCount: number
  series: Series[]
  details: Record<string, Series>
  canWrite: boolean
  onOpenSeries: (id: string) => void
  onGrabbed: (id: string) => void
  onLoadDetails: (ids: string[]) => Promise<string[]>
  onMonitor: (series: Series) => Promise<void>
  onSearched: () => void
}) {
  const [kind, setKind] = useState<'releases' | 'subtitles'>('releases')
  const [view, setView] = useState<'monitored' | 'unmonitored'>('monitored')
  const [syncing, setSyncing] = useState(false)
  const [monitoring, setMonitoring] = useState('')
  const [release, showRelease, hideRelease] = useDialog<{ series: Series; target: Target }>()
  const [expanded, setExpanded] = useState<Set<string>>(new Set())
  const [failed, setFailed] = useState<string[]>([])
  const requested = useRef<Set<string>>(new Set())

  const monitored = view === 'monitored'
  const candidates = series.filter((item) => (monitored ? seriesNeedsAttention(item) : !item.monitored)).slice(0, detailFetchLimit)
  const pending = candidates.filter((item) => !details[item.id] && !failed.includes(item.id))
  const groups = useMemo(() => wantedGroups(series, details, monitored), [series, details, monitored])
  const unmonitoredCount = series.filter((item) => !item.monitored).length

  // Unmonitored series load their episodes only when someone asks for them; failures wait for Retry.
  useEffect(() => {
    if (monitored) return
    const ids = pending.map((item) => item.id).filter((id) => !requested.current.has(id))
    if (ids.length === 0) return
    ids.forEach((id) => requested.current.add(id))
    void onLoadDetails(ids).then((missed) => setFailed((previous) => [...previous, ...missed]))
  }, [monitored, pending, onLoadDetails])

  const retry = () => {
    failed.forEach((id) => requested.current.delete(id))
    setFailed([])
  }

  const searchAll = async () => {
    setSyncing(true)
    try {
      const summary = await tvApi.sync()
      toast(`Searched ${summary.searched} episodes, queued ${summary.queued}`, { tone: 'success' })
      onSearched()
    } catch (cause) {
      toast(`Couldn’t search missing episodes: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSyncing(false)
    }
  }

  const monitorMissing = async (item: Series) => {
    setMonitoring(item.id)
    try {
      await onMonitor(item)
      toast(`Monitoring missing episodes of ${item.metadata.title || 'the series'}`, { tone: 'success' })
    } catch (cause) {
      toast(`Couldn’t monitor ${item.metadata.title || 'the series'}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setMonitoring('')
    }
  }

  // The switch stays the first child in both views so it keeps focus when it changes.
  const kindSwitch = subtitles && (
    <Segmented
      label="Wanted"
      value={kind}
      onChange={setKind}
      options={[
        { value: 'releases', label: 'Releases', count: releaseCount },
        { value: 'subtitles', label: 'Subtitles', count: subtitles.total },
      ]}
    />
  )
  if (subtitles && kind === 'subtitles') {
    return (
      <div className="flex flex-col gap-4">
        {kindSwitch}
        <WantedSubtitlesList wanted={subtitles} />
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      {kindSwitch}
      <Toolbar>
        <Segmented
          label="Series"
          value={view}
          onChange={setView}
          options={[
            { value: 'monitored', label: 'Monitored' },
            { value: 'unmonitored', label: 'Unmonitored', count: unmonitoredCount },
          ]}
        />
        {canWrite && monitored && groups.length > 0 && (
          <Button variant="outline" size="sm" className="ml-auto" disabled={syncing} onClick={() => void searchAll()}>
            {syncing ? <Spinner className="text-current" /> : <SearchIcon data-icon="inline-start" />}
            Search all<span className="max-sm:hidden"> missing</span>
          </Button>
        )}
      </Toolbar>

      {failed.length > 0 && <ErrorNote onRetry={retry}>Could not load episodes for {failed.length} series.</ErrorNote>}

      {groups.length === 0 ? (
        pending.length > 0 ? (
          <SkeletonRows rows={3} label="Loading episodes" />
        ) : (
          <EmptyState
            compact
            title={monitored ? 'Nothing missing' : 'Nothing to pick'}
            description={monitored ? 'Every aired episode you monitor has a file.' : 'Unmonitored series have no aired episodes without files.'}
          />
        )
      ) : (
        <div className="max-w-4xl">
          {groups.map(({ series: item, episodes }) => {
            const open = expanded.has(item.id)
            const upgrades = episodes.filter((episode) => normalizeStatus(episode.status) === 'cutoff-unmet').length
            const missing = episodes.length - upgrades
            // Missing is the default here, so a state column appears only when a row says something else.
            const showState = monitored && episodes.some((episode) => episodeState(episode).label !== 'Missing')
            return (
              <section key={item.id} className="border-b border-border py-3 first:pt-0">
                <div className="flex items-center gap-3">
                  <button type="button" onClick={() => onOpenSeries(item.id)} className="group flex min-w-0 flex-1 items-center gap-3 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-ring">
                    <Poster title={item.metadata.title} src={item.metadata.poster} kind="tv" width={32} className="h-12 w-8 shrink-0 rounded" />
                    <span className="min-w-0">
                      <span className="block truncate text-[14px] font-semibold group-hover:underline group-hover:decoration-foreground/30 group-hover:underline-offset-4">{item.metadata.title || 'Untitled'}</span>
                      <span className="figures block text-xs text-muted-foreground">
                        {!monitored ? (
                          `${episodes.length} without files`
                        ) : (
                          <>
                            {missing > 0 && <span className="text-signal">{missing} missing</span>}
                            {missing > 0 && upgrades > 0 && ' · '}
                            {upgrades > 0 && <span className="text-info">{upgrades} upgrade{upgrades === 1 ? '' : 's'}</span>}
                          </>
                        )}
                      </span>
                    </span>
                  </button>
                  {canWrite && !monitored && (
                    <Button variant="outline" size="sm" className="min-w-32" disabled={monitoring !== ''} aria-label={`Monitor missing episodes of ${item.metadata.title}`} onClick={() => void monitorMissing(item)} busy={monitoring === item.id}>
                      Monitor missing
                    </Button>
                  )}
                  {canWrite && (
                    <Button variant="ghost" size="sm" aria-label={`Search releases for ${item.metadata.title}`} onClick={() => showRelease({ series: item, target: { season: -1, episode: 0 } })}>
                      <SearchIcon data-icon="inline-start" />
                      <span className={cn('max-sm:sr-only', !monitored && 'sr-only')}>Search series</span>
                    </Button>
                  )}
                </div>
                <ul className="mt-2 ml-11">
                  {(open ? episodes : episodes.slice(0, 4)).map((episode) => {
                    const state = episodeState(episode)
                    return (
                      <li key={episode.id} className="flex min-h-10 items-center gap-3 text-[13px]">
                        <span className="figures w-14 shrink-0 text-xs text-muted-foreground">{episodeCode(episode)}</span>
                        <span className="min-w-0 flex-1 truncate">{episode.title || 'TBA'}</span>
                        <span className="figures shrink-0 text-xs text-muted-foreground max-sm:hidden">{formatDate(airDateValue(episode.airDate))}</span>
                        {showState && <span className="w-28 shrink-0 max-sm:hidden">{state.label !== 'Missing' && <StatusLabel state={state} className="text-xs font-medium" />}</span>}
                        {canWrite && (
                          <Button variant="ghost" size="icon-sm" aria-label={`Search releases for ${item.metadata.title} ${episodeCode(episode)}`} title="Search releases" onClick={() => showRelease({ series: item, target: { season: episode.season, episode: episode.number } })}>
                            <SearchIcon />
                          </Button>
                        )}
                      </li>
                    )
                  })}
                </ul>
                {episodes.length > 4 && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="mt-1 ml-8"
                    onClick={() =>
                      setExpanded((previous) => {
                        const next = new Set(previous)
                        if (open) next.delete(item.id)
                        else next.add(item.id)
                        return next
                      })
                    }
                  >
                    {open ? 'Show fewer' : `Show ${episodes.length - 4} more`}
                  </Button>
                )}
              </section>
            )
          })}
          {pending.length > 0 && <SkeletonRows rows={1} label="Loading more series" className="mt-4" />}
        </div>
      )}

      {release && (
        <ReleaseDialog
          key={release.key}
          open={release.open}
          active={active}
          seriesId={release.value.series.id}
          seriesTitle={release.value.series.metadata.title}
          target={release.value.target}
          episodes={details[release.value.series.id]?.episodes}
          onClose={hideRelease}
          onGrabbed={onGrabbed}
        />
      )}
    </div>
  )
}

function dayLabel(at: number) {
  const days = Math.round((at - todayStart()) / 86_400_000)
  if (days === 0) return 'Today'
  if (days === 1) return 'Tomorrow'
  if (days === -1) return 'Yesterday'
  const sameYear = new Date(at).getFullYear() === new Date().getFullYear()
  return new Date(at).toLocaleDateString(undefined, { weekday: 'long', month: 'long', day: 'numeric', ...(sameYear ? {} : { year: 'numeric' }) })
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
  const [range, setRange] = useState<'upcoming' | 'recent'>('upcoming')
  const groups = useMemo(() => {
    const today = todayStart()
    const map = new Map<string, { at: number | null; entries: CalendarEntry[] }>()
    for (const entry of entries ?? []) {
      const at = airDateValue(entry.airDate)
      if (range === 'upcoming' ? at !== null && at < today : at === null || at >= today) continue
      const key = at === null ? 'tba' : String(at)
      const group = map.get(key) ?? { at, entries: [] }
      group.entries.push(entry)
      map.set(key, group)
    }
    const order = range === 'upcoming' ? 1 : -1
    return [...map.values()].sort((a, b) => (a.at === null ? 1 : b.at === null ? -1 : (a.at - b.at) * order))
  }, [entries, range])

  if (error) return <ErrorNote onRetry={onRetry}>{error}</ErrorNote>

  return (
    <div className="flex flex-col gap-6">
      <Toolbar>
        <Segmented
          label="Range"
          value={range}
          onChange={setRange}
          options={[
            { value: 'upcoming', label: 'Upcoming' },
            { value: 'recent', label: 'Recently aired' },
          ]}
        />
        <Button asChild variant="ghost" size="sm" className="ml-auto">
          <a href={tvApi.calendarIcsUrl()} download="constellarr-tv.ics">
            <CalendarIcon data-icon="inline-start" />
            Export
          </a>
        </Button>
      </Toolbar>
      {entries === null ? (
        <SkeletonRows rows={4} label="Loading air dates" />
      ) : groups.length === 0 ? (
        <EmptyState compact title={range === 'upcoming' ? 'Nothing scheduled' : 'Nothing aired recently'} description="Air dates come from each series’ metadata." />
      ) : (
        groups.map((group) => (
          <section key={group.at ?? 'tba'} className="space-y-2">
            <h3 className={cn('text-[14px] font-semibold', group.at === todayStart() && 'text-signal')}>{group.at === null ? 'Date to be announced' : dayLabel(group.at)}</h3>
            <List>
              {group.entries.map((entry) => {
                const state = episodeState(entry)
                return (
                  <ListRow
                    key={entry.id}
                    onClick={() => onOpenSeries(entry.seriesId)}
                    leading={<Poster title={entry.seriesTitle} src={entry.poster} kind="tv" width={32} className="h-12 w-8 rounded" />}
                    title={entry.seriesTitle || 'Untitled series'}
                    subtitle={`${episodeCode(entry)}${entry.title ? ` · ${entry.title}` : ''}`}
                    trailing={state.tone !== 'neutral' && state.tone !== 'faint' ? <StatusLabel state={state} className="text-xs font-medium" /> : undefined}
                    chevron
                  />
                )
              })}
            </List>
          </section>
        ))
      )}
    </div>
  )
}

function HistoryTab({ series, onOpenSeries }: { series: Series[]; onOpenSeries: (id: string) => void }) {
  const [seriesId, setSeriesId] = useState('all')
  const [entries, setEntries] = useState<TvHistoryEntry[] | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [reloadKey, setReloadKey] = useState(0)
  const [shown, setShown] = useState(50)

  useEffect(() => {
    const controller = new AbortController()
    const request = seriesId === 'all' ? tvApi.allHistory(controller.signal) : tvApi.history(seriesId, controller.signal)
    request
      .then((result) => {
        if (controller.signal.aborted) return
        setEntries(result)
        setError('')
      })
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
      .finally(() => !controller.signal.aborted && setLoading(false))
    return () => controller.abort()
  }, [seriesId, reloadKey])

  const titles = useMemo(() => new Map(series.map((item) => [item.id, item.metadata.title])), [series])
  const errored = series.filter((item) => item.error)
  const reload = () => {
    setLoading(true)
    setReloadKey((key) => key + 1)
  }

  return (
    <div className="flex flex-col gap-8">
      {errored.length > 0 && (
        <section className="max-w-4xl space-y-2">
          <h3 className="text-[14px] font-semibold">Needs attention</h3>
          <List>
            {errored.map((item) => (
              <ListRow
                key={item.id}
                onClick={() => onOpenSeries(item.id)}
                leading={<Poster title={item.metadata.title} src={item.metadata.poster} kind="tv" width={32} className="h-12 w-8 rounded" />}
                title={item.metadata.title || 'Untitled'}
                subtitle={<span className="text-destructive">{failureText(item.error)}</span>}
                wrap
                chevron
              />
            ))}
          </List>
        </section>
      )}

      <section className="max-w-4xl space-y-3">
        <Toolbar>
          <Select aria-label="Series" className="min-w-0 flex-1 sm:w-64 sm:flex-none" value={seriesId} onChange={(event) => {
            setSeriesId(event.target.value)
            setShown(50)
            setLoading(true)
          }}>
            <option value="all">All series</option>
            {series.map((item) => (
              <option key={item.id} value={item.id}>
                {item.metadata.title || 'Untitled series'}
              </option>
            ))}
          </Select>
          <Button variant="ghost" size="icon" aria-label="Refresh history" title="Refresh history" disabled={loading} onClick={reload}>
            <RefreshCwIcon className={cn(loading && 'animate-spin motion-reduce:animate-none')} />
          </Button>
        </Toolbar>
        {error ? (
          <ErrorNote onRetry={reload}>{error}</ErrorNote>
        ) : entries === null ? (
          <SkeletonRows rows={5} label="Loading history" />
        ) : entries.length === 0 ? (
          <EmptyState compact title="No history yet" description="Grabs, imports, and renames show up here." />
        ) : (
          <List className={cn('transition-opacity duration-200', loading && 'opacity-60')}>
            {entries.slice(0, shown).map((entry) => {
              const title = titles.get(entry.seriesId)
              const event = historyEvent(entry)
              return (
                <ListRow
                  key={entry.id}
                  onClick={title !== undefined ? () => onOpenSeries(entry.seriesId) : undefined}
                  title={event.tone === 'text-destructive' ? failureText(event.item) : event.item}
                  subtitle={
                    <>
                      <span className={event.tone}>{event.label}</span>
                      {seriesId === 'all' && entry.type !== 'added' && ` · ${title ?? 'Removed series'}`}
                    </>
                  }
                  trailing={
                    <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)} className="figures text-xs">
                      {formatAge(entry.createdAt)}
                    </time>
                  }
                />
              )
            })}
          </List>
        )}
        {entries !== null && entries.length > shown && (
          <Button variant="ghost" size="sm" className="self-start" onClick={() => setShown(shown + 50)}>
            Show more
          </Button>
        )}
      </section>
    </div>
  )
}

export function TVPage({ active }: { active: boolean }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.libraryWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)
  const canReadSubtitles = can('subtitles.read')
  const subtitles = useWantedSubtitles('episode', canReadSubtitles)
  const [series, setSeries] = useState<Series[] | null>(null)
  const [profiles, setProfiles] = useState<MovieProfile[]>([])
  const [config, setConfig] = useState<TvConfig | null>(null)
  const [calendar, setCalendar] = useState<CalendarEntry[] | null>(null)
  const [calendarError, setCalendarError] = useState('')
  const [details, setDetails] = useState<Record<string, Series>>({})
  const [loadError, setLoadError] = useState('')
  const [setupError, setSetupError] = useState('')
  const [tab, setTab] = useState<Tab>('library')
  const [detail, showDetail, hideDetail] = useDialog<string>()
  const [detailError, setDetailError] = useState('')
  const [dialog, showDialog, hideDialog] = useDialog<'add' | 'scan'>()
  const [watched, setWatched] = useState<string[]>([])
  const controller = useRef<AbortController | null>(null)
  const requestId = useRef(0)
  const detailIdRef = useRef<string | null>(null)
  const wantedIdsRef = useRef<string[]>([])
  const watchTimers = useRef<number[]>([])
  const listScroll = useRef(0)

  const loadDetails = useCallback(async (ids: string[], signal?: AbortSignal) => {
    const unique = [...new Set(ids)].filter(Boolean).slice(0, detailFetchLimit)
    if (unique.length === 0) return []
    const results = await Promise.allSettled(unique.map((id) => tvApi.detail(id, signal)))
    if (signal?.aborted) return []
    setDetails((previous) => {
      const next = { ...previous }
      results.forEach((result) => {
        if (result.status !== 'fulfilled') return
        const current = next[result.value.id]
        next[result.value.id] = { ...current, ...result.value, episodes: result.value.episodes ?? [] }
      })
      return next
    })
    // Callers that need to retry failed series get the ids the detail call could not load.
    return unique.filter((_, index) => results[index].status === 'rejected')
  }, [])

  // The library and open details poll; calendar, profiles, and settings change rarely and load on demand.
  const reload = useCallback(async () => {
    controller.current?.abort()
    const request = new AbortController()
    controller.current = request
    const id = ++requestId.current
    // Capture visible episodes before the new summary can remove them from Wanted.
    const ids = [detailIdRef.current, ...wantedIdsRef.current].filter((value): value is string => Boolean(value))
    try {
      const list = await tvApi.list(request.signal)
      if (request.signal.aborted || requestId.current !== id) return
      setSeries(list)
      setLoadError('')
      if (ids.length > 0) await loadDetails(ids, request.signal)
    } catch (cause) {
      if (requestId.current === id && !request.signal.aborted) setLoadError(errorMessage(cause))
    }
  }, [loadDetails])

  const loadSetup = useCallback(async () => {
    const [calendarResult, profilesResult, configResult] = await Promise.allSettled([
      tvApi.calendar(),
      // Profiles and TV configuration sit behind settings.read; resolved stand-ins avoid a 403 fetch.
      canReadSettings ? moviesApi.profiles() : Promise.resolve([] as MovieProfile[]),
      canReadSettings ? tvApi.config() : Promise.resolve(null),
    ])
    if (calendarResult.status === 'fulfilled') {
      setCalendar(calendarResult.value)
      setCalendarError('')
    } else setCalendarError(errorMessage(calendarResult.reason))
    if (profilesResult.status === 'fulfilled') setProfiles(profilesResult.value)
    if (configResult.status === 'fulfilled') setConfig(configResult.value)
    const failedSettings = [profilesResult, configResult].find((result) => result.status === 'rejected')
    setSetupError(failedSettings ? errorMessage(failedSettings.reason) : '')
  }, [canReadSettings])

  const live = useMemo(
    () =>
      (series ?? []).some((item) => activeStatuses.has(normalizeStatus(item.status))) ||
      Object.values(details).some((item) => (item.episodes ?? []).some((episode) => activeStatuses.has(normalizeStatus(episode.status)))),
    [series, details],
  )
  const pollMs = live || watched.length > 0 ? 5000 : 60000

  // The page stays mounted while hidden; poll only on the TV route and pause when the tab is backgrounded.
  useEffect(() => {
    if (!active) return
    const tick = () => document.visibilityState === 'visible' && void reload()
    const wake = () => {
      if (document.visibilityState !== 'visible') return
      void reload()
      void loadSetup()
    }
    tick()
    const timer = window.setInterval(tick, pollMs)
    document.addEventListener('visibilitychange', wake)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', wake)
      controller.current?.abort()
    }
  }, [active, pollMs, reload, loadSetup])

  useEffect(() => {
    if (!active) return
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetches settle
    void loadSetup()
    const refresh = () => {
      void reload()
      void loadSetup()
    }
    window.addEventListener('tv-changed', refresh)
    return () => window.removeEventListener('tv-changed', refresh)
  }, [active, reload, loadSetup])

  useEffect(() => () => watchTimers.current.forEach((timer) => window.clearTimeout(timer)), [])

  // Episode details are fetched for series that can contribute wanted rows, not the whole library.
  useEffect(() => {
    if (!active || tab !== 'wanted' || series === null) {
      wantedIdsRef.current = []
      return
    }
    const ids = series.filter(seriesNeedsAttention).map((item) => item.id)
    const fresh = ids.some((id) => !wantedIdsRef.current.includes(id))
    wantedIdsRef.current = ids
    if (fresh) void loadDetails(ids)
  }, [active, tab, series, loadDetails])

  const watchSeries = useCallback((id: string) => {
    setWatched((previous) => (previous.includes(id) ? previous : [...previous, id]))
    watchTimers.current.push(window.setTimeout(() => setWatched((previous) => previous.filter((item) => item !== id)), 5 * 60_000))
  }, [])

  // The sheet falls back to the list item while episodes load, so a failed fetch must say so instead of loading forever.
  const loadDetail = useCallback(
    async (id: string) => {
      const failed = await loadDetails([id])
      if (detailIdRef.current === id) setDetailError(failed.length > 0 ? 'Could not load the episodes.' : '')
    },
    [loadDetails],
  )

  // The library stays mounted under the series page, so going back returns to the same scroll position.
  const showSeries = useCallback(
    (id: string) => {
      hideDialog()
      if (detailIdRef.current === null) listScroll.current = window.scrollY
      window.scrollTo(0, 0)
      showDetail(id)
      detailIdRef.current = id
      setDetailError('')
      void loadDetail(id)
    },
    [hideDialog, showDetail, loadDetail],
  )

  const closeSeries = useCallback(() => {
    if (detailIdRef.current === null) return
    hideDetail()
    detailIdRef.current = null
    requestAnimationFrame(() => window.scrollTo(0, listScroll.current))
  }, [hideDetail])

  // #tv-shows?open=<id> opens that series once the library has loaded.
  const { opened, close: closeLink } = useItemLink({
    route: 'tv-shows',
    ids: useMemo(() => series?.map((item) => item.id) ?? null, [series]),
    fetch: async (id) => (await loadDetails([id])).length === 0,
    open: showSeries,
    close: () => closeSeries(),
    missing: () => toast('That series is no longer in the library', { tone: 'error' }),
  })
  const openSeries = useCallback(
    (id: string) => {
      opened(id)
      showSeries(id)
    },
    [opened, showSeries],
  )

  const addSeries = useCallback(
    async (input: AddSeriesInput) => {
      const created = await tvApi.add(input)
      setSeries((list) => (list ? [created, ...list.filter((item) => item.id !== created.id)] : [created]))
      void loadSetup()
      return created
    },
    [loadSetup],
  )

  const saveSeries = useCallback(async (updated: Series) => {
    const saved = await tvApi.update(updated.id, updated)
    const merge = (current: Series | undefined) => ({ ...current, ...saved, episodes: saved.episodes ?? current?.episodes })
    setSeries((list) => list?.map((item) => (item.id === saved.id ? merge(item) : item)) ?? list)
    setDetails((previous) => ({ ...previous, [saved.id]: merge(previous[saved.id]) }))
    return saved
  }, [])

  const removeSeries = useCallback(async (id: string, deleteFiles: boolean) => {
    await tvApi.remove(id, deleteFiles)
    setSeries((list) => list?.filter((item) => item.id !== id) ?? list)
    setDetails((previous) => Object.fromEntries(Object.entries(previous).filter(([key]) => key !== id)))
  }, [])

  const monitorMissing = useCallback(
    async (item: Series) => {
      await saveSeries({ ...item, monitored: true, monitorMode: 'missing' })
      await loadDetails([item.id])
    },
    [saveSeries, loadDetails],
  )

  const bulkEdit = useCallback(async (input: BulkSeriesInput) => {
    const updated = new Map((await tvApi.bulk(input)).map((item) => [item.id, item]))
    setSeries((list) => list?.map((item) => updated.get(item.id) ?? item) ?? list)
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
  const errorCount = (series ?? []).filter((item) => item.error).length
  const detailSeries = detail?.open ? (details[detail.value] ?? (series ?? []).find((item) => item.id === detail.value) ?? null) : null

  const tabs = [
    { id: 'library' as Tab, label: 'Library', count: series?.length },
    { id: 'wanted' as Tab, label: 'Wanted', count: wantedCount + (canReadSubtitles ? subtitles.total : 0), tone: 'warning' as const },
    { id: 'calendar' as Tab, label: 'Calendar' },
    { id: 'history' as Tab, label: 'History', count: errorCount, tone: 'destructive' as const },
    ...(canReadSettings ? [{ id: 'profiles' as Tab, label: 'Profiles' }] : []),
  ]
  // A tab can disappear when permissions change; fall back instead of rendering an empty panel.
  const activeTab = tabs.some((item) => item.id === tab) ? tab : 'library'
  const panel = (id: Tab) => tabPanelProps('tv', id, activeTab === id)
  const empty = series !== null && series.length === 0

  let content: ReactNode
  if (series === null) {
    content = loadError ? (
      <ErrorNote onRetry={() => void reload()}>Could not load the TV library. {loadError}</ErrorNote>
    ) : (
      <div className="flex flex-col gap-4" aria-busy="true">
        <Skeleton className="h-11 w-full max-w-md" />
        <Skeleton className="h-9 w-full max-w-xl" />
        <SkeletonPosters label="Loading TV library" />
      </div>
    )
  } else {
    content = (
      <>
        {!empty && <Tabs label="TV sections" idBase="tv" items={tabs} value={activeTab} onChange={setTab} />}
        <div {...panel('library')}>
          <LibraryView series={series} profiles={profiles} roots={roots} nextAirdates={nextAirdates} canWrite={canWrite} onOpen={openSeries} onBulk={bulkEdit} onAdd={() => showDialog('add')} onScan={canReadSettings ? () => showDialog('scan') : undefined} />
        </div>
        <div {...panel('wanted')}>
          {activeTab === 'wanted' && <WantedTab active={active} series={series} details={details} canWrite={canWrite} onOpenSeries={openSeries} onGrabbed={watchSeries} onLoadDetails={loadDetails} onMonitor={monitorMissing} onSearched={() => void reload()} subtitles={canReadSubtitles ? subtitles : undefined} releaseCount={wantedCount} />}
        </div>
        <div {...panel('calendar')}>
          {activeTab === 'calendar' && <CalendarTab entries={calendar} error={calendarError} onRetry={() => void loadSetup()} onOpenSeries={openSeries} />}
        </div>
        <div {...panel('history')}>{activeTab === 'history' && <HistoryTab series={series} onOpenSeries={openSeries} />}</div>
        {/* Profiles stay mounted so an unsaved draft survives a tab switch. */}
        <div {...panel('profiles')}>
          {canReadSettings && <QualityProfilesTab profiles={profiles} canWrite={canWriteSettings} onChanged={() => void loadSetup()} />}
        </div>
      </>
    )
  }

  return (
    <div>
      {detail && detailSeries && (
        <SeriesDetail
          key={detail.key}
          active={active}
          series={detailSeries}
          episodesError={detailError}
          profiles={profiles}
          roots={roots}
          canWrite={canWrite}
          canReadSettings={canReadSettings}
          canReadSubtitles={canReadSubtitles}
          onClose={() => {
            closeSeries()
            closeLink()
          }}
          onSave={saveSeries}
          onReload={() => loadDetail(detailSeries.id)}
          onRemove={removeSeries}
          onGrabbed={watchSeries}
        />
      )}
      <div hidden={Boolean(detailSeries)} className="flex flex-col gap-6">
        <PageHeader
          title="TV Shows"
        />

        {loadError && series !== null && <ErrorNote onRetry={() => void reload()}>Could not refresh the TV library. {loadError}</ErrorNote>}
        {setupError && <ErrorNote onRetry={() => void loadSetup()}>Some TV settings could not be loaded. {setupError}</ErrorNote>}

        {content}

        {canWrite && dialog?.value === 'add' && (
          <AddSeriesDialog
            key={dialog.key}
            open={dialog.open}
            active={active}
            profiles={profiles}
            roots={roots}
            library={series ?? []}
            canReadSettings={canReadSettings}
            onClose={hideDialog}
            onAdded={addSeries}
            onOpenSeries={openSeries}
          />
        )}

        {canWrite && canReadSettings && dialog?.value === 'scan' && (
          <ScanDialog key={dialog.key} open={dialog.open} active={active} series={series ?? []} roots={roots} onClose={hideDialog} onImported={mergeImported} />
        )}
      </div>
    </div>
  )
}

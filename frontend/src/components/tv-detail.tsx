import { useEffect, useRef, useState } from 'react'
import { CaptionsIcon, CheckIcon, ChevronRightIcon, EllipsisIcon, EyeIcon, EyeOffIcon, FileDownIcon, FilePenIcon, RefreshCwIcon, SearchIcon, Trash2Icon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Rating } from '@/components/ui/media'
import { Menu, MenuItem } from '@/components/ui/menu'
import { NumberInput } from '@/components/ui/number-input'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { StatusLabel } from '@/components/ui/status'
import { useDialog } from '@/components/tv-dialog'
import { readRouteQuery } from '@/lib/navigation'
import { List, ListRow } from '@/components/ui/list'
import { torrentCopyNote } from '@/components/movies-model'
import { DeleteFilesOption } from '@/components/movies-shared'
import { ReleaseDialog } from '@/components/tv-release-dialog'
import { SubtitleProfileSelect } from '@/components/subtitle-languages'
import { subtitleProfileName, subtitlesApi, useSubtitleProfiles, useSubtitleUpdates, type SubtitleEpisodeState } from '@/lib/subtitles-api'
import { TitleSubtitleDialog } from '@/components/subtitles-detail'
import { variantText } from '@/components/subtitles-ui'
import { useAuth } from '@/lib/auth-context'
import { TitlePage, type TitleTab } from '@/components/title-page'
import { failureText } from '@/components/torrents-shared'
import { errorMessage } from '@/lib/api'
import { seasonsLabel, useLive } from '@/lib/discovery-api'
import { formatAge, formatBytes } from '@/lib/format'
import {
  airDateValue,
  bestFile,
  episodeCode,
  episodeState,
  fileName,
  folderLabel,
  formatDate,
  formatDateTime,
  historyEvent,
  monitorLabel,
  monitorModes,
  monitorValue,
  seasonLabel,
  seriesLibraryLabel,
  seriesStateKey,
  seriesStates,
  splitList,
  strings,
  tagsOf,
} from '@/components/tv-shared'
import {
  tvApi,
  type Episode,
  type MonitorInput,
  type MovieFile,
  type MovieProfile,
  type RenameResult,
  type RootFolder,
  type Series,
  type Target,
  type TvHistoryEntry,
} from '@/lib/tv-api'
import { cn } from 'cn'

type Settings = Partial<Pick<Series, 'monitored' | 'monitorMode' | 'monitoredSeasons' | 'autoDownload' | 'profileId' | 'subtitleProfileId' | 'rootId' | 'tags'>>

function MonitorToggle({ state, label, disabled, onToggle }: { state: boolean | 'mixed'; label: string; disabled: boolean; onToggle: () => void }) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-pressed={state}
      aria-label={label}
      title={state === true ? `${label}: on` : `${label}: off`}
      disabled={disabled}
      onClick={onToggle}
      className={cn('shrink-0 disabled:opacity-100', state === true ? 'text-foreground' : state === 'mixed' ? 'text-muted-foreground' : 'text-faint-foreground')}
    >
      {state === false ? <EyeOffIcon /> : <EyeIcon />}
    </Button>
  )
}

// Subtitle languages an episode has, then the wanted ones it still lacks.
function EpisodeSubtitles({ state }: { state: SubtitleEpisodeState }) {
  const present = [...new Set([...state.embedded, ...state.sidecars].filter((item) => item.language).map((item) => item.language.toUpperCase()))]
  const missing = state.wanted.filter((row) => row.status === 'wanted')
  const codes = [...new Set(missing.map((row) => row.language.toUpperCase()))]
  if (present.length + missing.length === 0) return null
  return (
    <>
      {present.length > 0 && <span title={[...state.embedded, ...state.sidecars].map(variantText).join(', ')}> · CC {present.join(' ')}</span>}
      {missing.length > 0 && <span className="text-signal" title={`Missing: ${missing.map(variantText).join(', ')}`}> · {codes.join(' ')} missing</span>}
    </>
  )
}

function EpisodeRow({
  seriesId,
  episode,
  canWrite,
  canReadSubtitles,
  subtitles,
  onToggle,
  onSearch,
  onSubtitles,
  onRemove,
  onDeleteFile,
}: {
  seriesId: string
  episode: Episode
  canWrite: boolean
  canReadSubtitles: boolean
  subtitles?: SubtitleEpisodeState
  onToggle: () => void
  onSearch: () => void
  onSubtitles: () => void
  onRemove: () => Promise<unknown>
  onDeleteFile: (file: MovieFile) => Promise<unknown>
}) {
  const [removing, setRemoving] = useState(false)
  const actions = useRef<HTMLButtonElement>(null)
  const file = bestFile(episode)
  const state = episodeState(episode)
  const code = episodeCode(episode)
  const name = `${code} ${episode.title || ''}`.trim()
  const facts = [formatDate(airDateValue(episode.airDate)), file?.quality, file ? formatBytes(file.size) : '']
  // The eye already says unmonitored and the quality says downloaded, so neither repeats as text.
  const showState = state.label !== 'Downloaded' && state.label !== 'Unmonitored'
  return (
    <li className="flex min-h-14 items-center gap-1 py-1.5 pr-1 pl-0.5 sm:gap-2">
      <MonitorToggle state={episode.monitored} label={`Monitor ${code}`} disabled={!canWrite} onToggle={onToggle} />
      <span className="figures w-6 shrink-0 text-right text-[13px] text-muted-foreground">{episode.number}</span>
      <div className="min-w-0 flex-1 pl-2">
        <p className={cn('truncate text-[13.5px] font-medium', (!episode.title || (!episode.monitored && !file)) && 'text-muted-foreground')}>{episode.title || 'TBA'}</p>
        <p className="figures mt-0.5 truncate text-xs text-muted-foreground max-sm:whitespace-normal">
          {showState && <StatusLabel state={state} className="mr-2 font-medium sm:hidden" />}
          {facts.filter(Boolean).join(' · ')}
          {episode.lastSearchAt && !file && <span className="max-sm:hidden"> · searched {formatAge(episode.lastSearchAt)}</span>}
          {file && subtitles && <EpisodeSubtitles state={subtitles} />}
          {(episode.rating ?? 0) > 0 && <span className="ml-2 max-sm:hidden"><Rating value={episode.rating} /></span>}
        </p>
        {episode.error && <p className="mt-0.5 text-xs text-destructive">{failureText(episode.error)}</p>}
      </div>
      {showState && <StatusLabel state={state} className="w-32 shrink-0 text-xs font-medium max-sm:hidden" />}
      {file ? (
        <>
          <Menu
            trigger={
              <Button ref={actions} variant="ghost" size="icon-sm" aria-label={`Actions for ${name}`} title="More actions">
                <EllipsisIcon />
              </Button>
            }
          >
            {canWrite && (
              <MenuItem onSelect={onSearch}>
                <SearchIcon />
                Search releases
              </MenuItem>
            )}
            <MenuItem href={tvApi.fileUrl(seriesId, file.path)} download>
              <FileDownIcon />
              Download file
            </MenuItem>
            {canReadSubtitles && (
              <MenuItem onSelect={onSubtitles}>
                <CaptionsIcon />
                Subtitles
              </MenuItem>
            )}
            {canWrite && (
              <MenuItem destructive onSelect={() => setRemoving(true)}>
                <Trash2Icon />
                Delete file…
              </MenuItem>
            )}
          </Menu>
          <ConfirmDialog
            open={removing}
            onOpenChange={setRemoving}
            returnFocus={actions}
            title="Permanently delete this file?"
            description={`${fileName(file.path)} (${formatBytes(file.size)}) and its subtitles are erased from disk. This cannot be undone. Every episode in the file stays listed but is no longer monitored, so it is not downloaded again on its own. ${torrentCopyNote}`}
            confirmLabel="Delete file"
            onConfirm={() => onDeleteFile(file)}
          />
        </>
      ) : canWrite && episode.manual ? (
        <>
          <Menu
            trigger={
              <Button ref={actions} variant="ghost" size="icon-sm" aria-label={`Actions for ${name}`} title="More actions">
                <EllipsisIcon />
              </Button>
            }
          >
            <MenuItem onSelect={onSearch}>
              <SearchIcon />
              Search releases
            </MenuItem>
            <MenuItem destructive onSelect={() => setRemoving(true)}>
              <Trash2Icon />
              Remove episode…
            </MenuItem>
          </Menu>
          <ConfirmDialog
            open={removing}
            onOpenChange={setRemoving}
            returnFocus={actions}
            title={`Remove ${code}?`}
            description="This episode was added by hand and has no file. You can add it again later."
            confirmLabel="Remove"
            onConfirm={onRemove}
          />
        </>
      ) : canWrite ? (
        <Button variant="ghost" size="icon-sm" aria-label={`Search releases for ${name}`} title="Search releases" onClick={onSearch}>
          <SearchIcon />
        </Button>
      ) : (
        <span className="w-8 shrink-0" />
      )}
    </li>
  )
}

function Season({
  season,
  episodes,
  open,
  canWrite,
  onOpenChange,
  onMonitor,
  onSearch,
  onSearchSubtitles,
  children,
}: {
  season: number
  episodes: Episode[]
  open: boolean
  canWrite: boolean
  onOpenChange: (open: boolean) => void
  onMonitor: (monitored: boolean) => void
  onSearch: () => void
  onSearchSubtitles?: () => void
  children: React.ReactNode
}) {
  const label = seasonLabel(season)
  const downloaded = episodes.filter((episode) => bestFile(episode)).length
  const wanted = episodes.filter((episode) => episodeState(episode).label === 'Missing').length
  const monitored = episodes.filter((episode) => episode.monitored).length
  const state = monitored === episodes.length ? true : monitored === 0 ? false : 'mixed'
  const listId = `tv-season-${season}`
  return (
    <section className="border-b border-border">
      <div className="flex min-h-13 items-center gap-1 pr-1 pl-0.5 sm:gap-2">
        <MonitorToggle state={state} label={`Monitor ${label}`} disabled={!canWrite} onToggle={() => onMonitor(state !== true)} />
        <button
          type="button"
          aria-expanded={open}
          aria-controls={listId}
          onClick={() => onOpenChange(!open)}
          className="group flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-md pl-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ChevronRightIcon aria-hidden="true" className={cn('size-4 shrink-0 text-faint-foreground transition-transform duration-200 group-hover:text-foreground', open && 'rotate-90')} />
          <span className="text-[15px] font-semibold">{label}</span>
          <span className="figures text-[13px] text-muted-foreground">
            {downloaded} of {episodes.length}
          </span>
          {wanted > 0 && <span className="figures text-[13px] text-signal">· {wanted} missing</span>}
        </button>
        {canWrite && (
          <Button variant="ghost" size="sm" aria-label={`Search releases for ${label}`} onClick={onSearch}>
            <SearchIcon data-icon="inline-start" />
            <span className="max-sm:sr-only">Search</span>
          </Button>
        )}
        {onSearchSubtitles && downloaded > 0 && (
          <Menu
            trigger={
              <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${label}`} title="More actions">
                <EllipsisIcon />
              </Button>
            }
          >
            <MenuItem onSelect={onSearchSubtitles}>
              <CaptionsIcon />
              Search missing subtitles
            </MenuItem>
          </Menu>
        )}
      </div>
      {open && (
        <ul id={listId} className="divide-y divide-border border-t border-border">
          {children}
        </ul>
      )}
    </section>
  )
}

// The backend lists every file, including ones whose name already matches.
const changed = (result: RenameResult) => (result.files ?? []).filter((file) => file.from !== file.to)

function RenameDialog({ open, seriesId, onClose, onRenamed }: { open: boolean; seriesId: string; onClose: () => void; onRenamed: () => void }) {
  const [preview, setPreview] = useState<RenameResult | null>(null)
  const [error, setError] = useState('')
  const [applying, setApplying] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    tvApi
      .rename(seriesId, true)
      .then((result) => !controller.signal.aborted && setPreview(result))
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [seriesId])

  const apply = async () => {
    setApplying(true)
    setError('')
    try {
      const count = changed(await tvApi.rename(seriesId, false)).length
      toast(count > 0 ? `Renamed ${count} file${count === 1 ? '' : 's'}` : 'Nothing needed renaming', { tone: 'success' })
      onRenamed()
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setApplying(false)
    }
  }

  const files = preview ? changed(preview) : []
  return (
    <DialogShell
      open={open}
      size="md"
      title="Rename files"
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {preview && files.length === 0 ? 'Close' : 'Cancel'}
          </Button>
          {(preview === null || files.length > 0) && (
            <Button disabled={applying || files.length === 0} onClick={() => void apply()} className="min-w-32" busy={applying}>
              {files.length > 0 ? `Rename ${files.length} file${files.length === 1 ? '' : 's'}` : 'Rename'}
            </Button>
          )}
        </>
      }
    >
      {error && <ErrorNote className="mb-4">{error}</ErrorNote>}
      {preview === null ? (
        !error && (
          <div role="status" aria-busy="true" className="space-y-3">
            <span className="sr-only">Checking files</span>
            <Skeleton className="h-3.5 w-4/5" />
            <Skeleton className="h-3.5 w-3/5" />
          </div>
        )
      ) : files.length === 0 ? (
        <p className="text-[13.5px] text-muted-foreground">Every file already matches the template.</p>
      ) : (
        <ul className="divide-y divide-border text-[13px] [overflow-wrap:anywhere]">
          {files.map((file, index) => (
            <li key={`${file.from}-${index}`} className="py-2.5 first:pt-0" title={`${file.from}\n→ ${file.to}`}>
              <p>{fileName(file.to)}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">from {fileName(file.from) === fileName(file.to) ? file.from : fileName(file.from)}</p>
            </li>
          ))}
        </ul>
      )}
    </DialogShell>
  )
}

export function SeriesDetail({
  active,
  series: stored,
  episodesError,
  profiles,
  roots,
  canWrite,
  canReadSettings,
  canReadSubtitles,
  onClose,
  onSave,
  onReload,
  onRemove,
  onGrabbed,
}: {
  active: boolean
  series: Series
  episodesError: string
  profiles: MovieProfile[]
  roots: RootFolder[]
  canWrite: boolean
  canReadSettings: boolean
  canReadSubtitles: boolean
  onClose: () => void
  onSave: (series: Series) => Promise<Series>
  onReload: () => Promise<unknown>
  onRemove: (id: string, deleteFiles: boolean) => Promise<void>
  onGrabbed: (id: string) => void
}) {
  const [pending, setPending] = useState<Settings>({})
  const [overrides, setOverrides] = useState<Record<string, boolean>>({})
  const [openSeasons, setOpenSeasons] = useState<Record<number, boolean>>({})
  // A link with &releases=1, such as Interactive search, opens the release picker for the whole series, or for requested &seasons=2,3.
  const [requested] = useState(() => (readRouteQuery().get('seasons') ?? '').split(',').filter(Boolean).map(Number))
  const [release, showRelease, hideRelease] = useDialog<Target>(canWrite && readRouteQuery().has('releases') ? { season: requested[0] ?? -1, episode: 0 } : undefined)
  const [rename, showRename, hideRename] = useDialog<true>()
  const [refreshing, setRefreshing] = useState(false)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [manual, setManual] = useState<{ season: number | null; number: number | null; title: string; airDate: string }>({ season: 1, number: null, title: '', airDate: '' })
  const [manualBusy, setManualBusy] = useState(false)
  const [manualError, setManualError] = useState('')
  const [history, setHistory] = useState<TvHistoryEntry[] | null>(null)
  const [historyError, setHistoryError] = useState('')
  const [historyAll, setHistoryAll] = useState(false)
  const [historyKey, setHistoryKey] = useState(0)
  const [tab, setTab] = useState<TitleTab>('overview')
  const [removing, setRemoving] = useState(false)
  const subtitleProfiles = useSubtitleProfiles(canReadSettings)
  const canWriteSubtitles = useAuth().can('subtitles.write')
  const [subtitleEpisode, setSubtitleEpisode] = useState<string | null>(null)
  // One request covers every episode; it follows imports and downloads through the series' own changes.
  const showSubtitles = canReadSubtitles && stored.downloaded > 0 && tab === 'library'
  const subtitleState = useLive(`series-subtitles-${stored.id}-${stored.updatedAt}-${stored.downloaded}-${showSubtitles}`, async (signal) =>
    showSubtitles ? new Map((await subtitlesApi.series(stored.id, signal)).map((item) => [item.videoId, item])) : null,
  )
  useSubtitleUpdates(showSubtitles, subtitleState.reload)

  // Optimistic edits stay on screen until the saved series or reloaded episodes replace them.
  const series = { ...stored, ...pending }
  const episodes = (stored.episodes ?? []).map((episode) => (episode.id in overrides ? { ...episode, monitored: overrides[episode.id] } : episode))
  const seasons = [...new Set(episodes.map((episode) => episode.season))].sort((a, b) => (a === 0 ? 1 : b === 0 ? -1 : a - b))
  const latestSeason = seasons.filter((season) => season > 0).at(-1) ?? seasons[0]

  // Refetch history when the series changes underneath us (grabs, imports, refreshes, renames).
  useEffect(() => {
    const controller = new AbortController()
    tvApi
      .history(stored.id, controller.signal)
      .then((entries) => {
        if (controller.signal.aborted) return
        setHistory(entries)
        setHistoryError('')
      })
      .catch((cause) => !controller.signal.aborted && setHistoryError(errorMessage(cause)))
    return () => controller.abort()
  }, [stored.id, stored.updatedAt, stored.lastRefreshAt, stored.downloaded, historyKey])

  const save = async (changes: Settings, message: string, subject: string) => {
    setPending((previous) => ({ ...previous, ...changes }))
    try {
      await onSave({ ...series, ...changes })
      if ('monitorMode' in changes) await onReload()
      toast(message, { tone: 'success' })
    } catch (cause) {
      toast(`Couldn’t update ${subject}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setPending((previous) => Object.fromEntries(Object.entries(previous).filter(([key]) => !(key in changes))))
    }
  }

  const monitor = async (targets: Episode[], monitored: boolean, input: Omit<MonitorInput, 'monitored'>, subject: string) => {
    const ids = targets.map((episode) => episode.id)
    setOverrides((previous) => ({ ...previous, ...Object.fromEntries(ids.map((id) => [id, monitored])) }))
    try {
      await tvApi.monitor(stored.id, { ...input, monitored })
      await onReload()
    } catch (cause) {
      toast(`Couldn’t change monitoring for ${subject}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setOverrides((previous) => Object.fromEntries(Object.entries(previous).filter(([id]) => !ids.includes(id))))
    }
  }

  const searchSubtitles = async (season?: number) => {
    try {
      const { queued } = await subtitlesApi.searchMissing({ seriesId: stored.id, season })
      toast(queued > 0 ? `Searching for ${queued} missing subtitle${queued === 1 ? '' : 's'}.` : 'No subtitles are missing.')
    } catch (cause) {
      toast(`Couldn’t search for subtitles: ${errorMessage(cause)}`, { tone: 'error' })
    }
  }

  const refresh = async () => {
    setRefreshing(true)
    try {
      await tvApi.refresh(stored.id)
      await onReload()
      setHistoryKey((key) => key + 1)
      toast('Metadata refreshed', { tone: 'success' })
    } catch (cause) {
      toast(`Couldn’t refresh metadata: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setRefreshing(false)
    }
  }

  const addEpisode = async () => {
    const { season, number } = manual
    if (season === null || season < 0 || !Number.isInteger(season)) return setManualError('Enter a season of 0 or more (0 is specials).')
    if (number === null || number < 1 || !Number.isInteger(number)) return setManualError('Enter an episode number of 1 or more.')
    setManualBusy(true)
    setManualError('')
    try {
      await tvApi.addEpisode(stored.id, { season, number, title: manual.title.trim() || undefined, airDate: manual.airDate || undefined })
      setManual({ season, number: null, title: '', airDate: '' })
      await onReload()
      setOpenSeasons((previous) => ({ ...previous, [season]: true }))
      toast(`Added ${seasonLabel(season)} episode ${number}`, { tone: 'success' })
    } catch (cause) {
      setManualError(errorMessage(cause))
    } finally {
      setManualBusy(false)
    }
  }

  const metadata = series.metadata
  const title = metadata.title || 'Untitled'
  const seasonCount = metadata.totalSeasons && metadata.totalSeasons > 0 ? metadata.totalSeasons : seasons.filter((season) => season > 0).length
  const state = seriesStates[seriesStateKey(series)]
  const mode = monitorValue(series)
  // Seasons approved through requests are part of what the series monitors, on top of its mode.
  const approved = mode === 'off' ? [] : (series.monitoredSeasons ?? [])
  const scope = !approved.length ? monitorLabel(mode) : mode === 'none' ? seasonsLabel(approved) : `${monitorLabel(mode)} and ${seasonsLabel(approved).toLowerCase()}`
  const shownHistory = historyAll ? (history ?? []) : (history ?? []).slice(0, 5)

  const inLibrary = seriesLibraryLabel(series)
  const primary = inLibrary ? (
    <Button onClick={() => setTab('library')} className="figures">
      <CheckIcon data-icon="inline-start" />
      {inLibrary}
    </Button>
  ) : canWrite ? (
    <Button onClick={() => showRelease({ season: -1, episode: 0 })}>
      <SearchIcon data-icon="inline-start" />
      Search releases
    </Button>
  ) : (
    <StatusLabel state={state} className="text-[13px] font-medium" />
  )
  const menu = (
    <>
      {canWrite && (
        <MenuItem onSelect={() => showRelease({ season: -1, episode: 0 })}>
          <SearchIcon />
          Search releases
        </MenuItem>
      )}
      {canWriteSubtitles && stored.downloaded > 0 && (
        <MenuItem onSelect={() => void searchSubtitles()}>
          <CaptionsIcon />
          Search missing subtitles
        </MenuItem>
      )}
      {canWrite && (
        <MenuItem onSelect={() => void refresh()} disabled={refreshing}>
          <RefreshCwIcon />
          Refresh metadata
        </MenuItem>
      )}
      {canWrite && (
        <MenuItem onSelect={() => showRename(true)}>
          <FilePenIcon />
          Rename files…
        </MenuItem>
      )}
      {canWrite && (
        <MenuItem destructive onSelect={() => setRemoving(true)}>
          <Trash2Icon />
          Remove series…
        </MenuItem>
      )}
    </>
  )

  const library = (
    <div className="grid gap-x-10 gap-y-8 lg:grid-cols-[minmax(0,1fr)_minmax(18rem,24rem)]">
      <div className="flex min-w-0 flex-col gap-4">
        {series.error && <ErrorNote>{failureText(series.error)}</ErrorNote>}
        <p className="flex flex-wrap items-center gap-3">
          <StatusLabel state={state} className="text-[15px] font-semibold" />
          <span className="figures text-[13px] text-muted-foreground">{series.total > 0 ? `${series.downloaded} of ${series.total} episodes` : 'No episodes listed'}{seasonCount > 0 && ` · ${seasonCount} season${seasonCount === 1 ? '' : 's'}`}</span>
        </p>
        <section aria-label="Episodes">
          {stored.episodes == null && episodesError ? (
            <ErrorNote onRetry={() => void onReload()}>{episodesError}</ErrorNote>
          ) : stored.episodes == null ? (
            <div role="status" aria-busy="true" className="divide-y divide-border">
              <span className="sr-only">Loading episodes</span>
              {Array.from({ length: 6 }, (_, index) => (
                <div key={index} className="flex h-14 items-center gap-4 pl-3">
                  <Skeleton className="size-4 rounded-full" />
                  <Skeleton className="h-3.5 w-2/5" />
                </div>
              ))}
            </div>
          ) : episodes.length === 0 ? (
            <EmptyState compact title="No episodes yet" description="Refresh metadata to fetch the episode list, or add episodes by hand." />
          ) : (
            seasons.map((season) => {
              const list = episodes.filter((episode) => episode.season === season).sort((a, b) => a.number - b.number)
              return (
                <Season
                  key={season}
                  season={season}
                  episodes={list}
                  open={openSeasons[season] ?? season === latestSeason}
                  canWrite={canWrite}
                  onOpenChange={(open) => setOpenSeasons((previous) => ({ ...previous, [season]: open }))}
                  onMonitor={(monitored) => void monitor(list, monitored, { season }, seasonLabel(season))}
                  onSearch={() => showRelease({ season, episode: 0 })}
                  onSearchSubtitles={canWriteSubtitles ? () => void searchSubtitles(season) : undefined}
                >
                  {list.map((episode) => (
                    <EpisodeRow
                      key={episode.id}
                      seriesId={stored.id}
                      episode={episode}
                      canWrite={canWrite}
                      canReadSubtitles={canReadSubtitles}
                      subtitles={subtitleState.data?.get(episode.id)}
                      onSubtitles={() => setSubtitleEpisode(episode.id)}
                      onToggle={() => void monitor([episode], !episode.monitored, { episodeIds: [episode.id] }, episodeCode(episode))}
                      onSearch={() => showRelease({ season: episode.season, episode: episode.number })}
                      onRemove={async () => {
                        await tvApi.removeEpisode(stored.id, episode.id)
                        await onReload()
                        toast(`Removed ${episodeCode(episode)}`, { tone: 'success' })
                      }}
                      onDeleteFile={async (file) => {
                        await tvApi.deleteFile(stored.id, file)
                        await onReload()
                        toast(`Deleted ${fileName(file.path)}`)
                      }}
                    />
                  ))}
                </Season>
              )
            })
          )}
          {canWrite && (
            <Disclosure title="Add an episode" className="border-t-0">
              <form
                className="grid grid-cols-2 gap-3 sm:grid-cols-[5rem_5rem_minmax(0,1fr)_10rem_auto] sm:items-end"
                onSubmit={(event) => {
                  event.preventDefault()
                  void addEpisode()
                }}
              >
                <NumberInput aria-label="Season" placeholder="Season" min={0} value={manual.season} onChange={(season) => setManual({ ...manual, season })} />
                <NumberInput aria-label="Episode" placeholder="Episode" min={1} value={manual.number} onChange={(number) => setManual({ ...manual, number })} />
                <Input aria-label="Episode title" placeholder="Title (optional)" className="col-span-2 sm:col-span-1" value={manual.title} onChange={(event) => setManual({ ...manual, title: event.target.value })} />
                <Input aria-label="Air date" type="date" className="col-span-2 sm:col-span-1" value={manual.airDate} onChange={(event) => setManual({ ...manual, airDate: event.target.value })} />
                <Button type="submit" variant="outline" className="col-span-2 min-w-20 sm:col-span-1" busy={manualBusy}>
                  Add
                </Button>
                {manualError && <p role="alert" className="col-span-full text-xs text-destructive">{manualError}</p>}
              </form>
            </Disclosure>
          )}
        </section>

      </div>
      <aside className="flex min-w-0 flex-col gap-8">
        <section className="space-y-2">
          <SectionHeader title="Settings" />
          <dl className="divide-y divide-border">
            <MetaRow label="Keep up to date" className={cn(canWrite && 'items-center')}>
              {canWrite ? (
                <Select
                  aria-label="Monitoring"
                  className="w-full max-w-64"
                  value={approved.length ? 'seasons' : mode}
                  onChange={(event) => {
                    const value = event.target.value
                    // A chosen mode replaces the approved seasons, as a bulk edit does.
                    void save(value === 'off' ? { monitored: false } : { monitored: true, monitorMode: value, monitoredSeasons: [] }, value === 'off' ? 'Monitoring turned off' : `Monitoring ${monitorLabel(value).toLowerCase()}`, 'monitoring')
                  }}
                >
                  {approved.length > 0 && <option value="seasons" hidden>Monitor {scope.toLowerCase()}</option>}
                  <option value="off">Unmonitored</option>
                  {monitorModes.filter((item) => item.value !== 'none' || mode === 'none').map((item) => (
                    <option key={item.value} value={item.value}>
                      Monitor {item.label.toLowerCase()}
                    </option>
                  ))}
                </Select>
              ) : mode === 'off' ? (
                'Unmonitored'
              ) : (
                `Monitoring ${scope.toLowerCase()}`
              )}
            </MetaRow>
            <MetaRow label="Download automatically" className={cn(canWrite && 'items-center')}>
              {canWrite ? (
                <Switch
                  label={<span className="sr-only">Download automatically</span>}
                  className="justify-start"
                  checked={series.monitored && series.autoDownload !== false}
                  disabled={!series.monitored}
                  onChange={(autoDownload) => void save({ autoDownload }, autoDownload ? 'Automatic downloads on' : 'Automatic downloads off', 'automatic downloads')}
                />
              ) : series.monitored && series.autoDownload !== false ? (
                'On'
              ) : (
                'Off'
              )}
            </MetaRow>
            {canReadSettings && (
              <MetaRow label="Quality profile" className={cn(canWrite && 'items-center')}>
                {canWrite ? (
                  <Select aria-label="Quality profile" className="w-full max-w-64" value={series.profileId} onChange={(event) => void save({ profileId: event.target.value }, 'Quality profile updated', 'quality profile')}>
                    {!series.profileId && <option value="">Default</option>}
                    {profiles.map((profile) => (
                      <option key={profile.id} value={profile.id}>
                        {profile.name}
                      </option>
                    ))}
                  </Select>
                ) : (
                  profiles.find((profile) => profile.id === series.profileId)?.name || 'Default'
                )}
              </MetaRow>
            )}
            {canReadSettings && (
              <MetaRow label="Subtitles" className={cn(canWrite && 'items-center')}>
                {canWrite ? (
                  <SubtitleProfileSelect aria-label="Subtitles" className="max-w-64" value={series.subtitleProfileId ?? ''} profiles={subtitleProfiles} onChange={(subtitleProfileId) => void save({ subtitleProfileId }, 'Subtitle languages updated', 'subtitle languages')} />
                ) : (
                  subtitleProfileName(series.subtitleProfileId, subtitleProfiles)
                )}
              </MetaRow>
            )}
            {canReadSettings && (
              <MetaRow label="Root folder" className={cn(canWrite && 'items-center')}>
                {canWrite ? (
                  <Select aria-label="Root folder" title={roots.find((root) => root.id === series.rootId)?.path} className="w-full max-w-64" value={series.rootId} onChange={(event) => void save({ rootId: event.target.value }, 'Root folder updated', 'root folder')}>
                    {!series.rootId && <option value="">Default</option>}
                    {roots.map((root) => (
                      <option key={root.id || root.path} value={root.id}>
                        {folderLabel(root.path)}
                      </option>
                    ))}
                  </Select>
                ) : (
                  roots.find((root) => root.id === series.rootId)?.path || 'Default'
                )}
              </MetaRow>
            )}
            <MetaRow label="Tags" className={cn(canWrite && 'items-center')}>
              {canWrite ? (
                <Input
                  key={tagsOf(series).join(',')}
                  aria-label="Tags"
                  placeholder="Add tags, comma separated"
                  className="max-w-64"
                  defaultValue={tagsOf(series).join(', ')}
                  onKeyDown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
                  onBlur={(event) => {
                    const tags = splitList(event.target.value)
                    if (tags.join(',') !== tagsOf(series).join(',')) void save({ tags }, 'Tags updated', 'tags')
                  }}
                />
              ) : (
                tagsOf(series).join(', ') || 'None'
              )}
            </MetaRow>
            <MetaRow label="Languages">{strings(metadata.languages).join(', ') || 'Unknown'}</MetaRow>
            <MetaRow label="Added">{formatDate(Date.parse(series.addedAt) || null)}</MetaRow>
            <MetaRow label="Metadata">{series.lastRefreshAt ? `Refreshed ${formatAge(series.lastRefreshAt)}` : 'Never refreshed'}</MetaRow>
          </dl>
        </section>

        <section className="space-y-2">
          <SectionHeader title="History" />
          {historyError ? (
            <ErrorNote>{historyError}</ErrorNote>
          ) : history === null ? (
            <div role="status" aria-busy="true" className="space-y-3 py-2">
              <span className="sr-only">Loading history</span>
              <Skeleton className="h-3.5 w-3/4" />
              <Skeleton className="h-3.5 w-1/2" />
            </div>
          ) : history.length === 0 ? (
            <p className="py-2 text-[13px] text-muted-foreground">Nothing has happened to this series yet.</p>
          ) : (
            <>
              <List>
                {shownHistory.map((entry) => {
                  const event = historyEvent(entry)
                  return (
                    <ListRow
                      key={entry.id}
                      title={<span title={entry.message}>{event.tone === 'text-destructive' ? failureText(event.item) : event.item}</span>}
                      subtitle={<span className={event.tone}>{event.label}</span>}
                      trailing={
                        <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)} className="figures text-xs">
                          {formatAge(entry.createdAt)}
                        </time>
                      }
                    />
                  )
                })}
              </List>
              {history.length > 5 && (
                <Button variant="ghost" size="sm" className="-ml-2" onClick={() => setHistoryAll(!historyAll)}>
                  {historyAll ? 'Show less' : `Show all ${history.length}`}
                </Button>
              )}
            </>
          )}
        </section>

        {canWrite && (
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" onClick={() => void refresh()} busy={refreshing}>
              Refresh metadata
            </Button>
            <Button variant="outline" size="sm" onClick={() => showRename(true)}>
              Rename files…
            </Button>
            <Button variant="destructive" size="sm" onClick={() => setRemoving(true)}>
              Remove series…
            </Button>
          </div>
        )}
      </aside>
    </div>
  )

  return (
    <>
      <TitlePage kind="tv" id={stored.id} metadata={metadata} section="TV shows" primary={primary} request={{ allowed: stored.total === 0 || stored.downloaded < stored.total, seasons }} menu={menu} library={library} tab={tab} onTab={setTab} onBack={onClose} />
      <TitleSubtitleDialog target={subtitleEpisode ? { kind: 'episode', id: subtitleEpisode, mode: 'detail' } : null} onClose={() => setSubtitleEpisode(null)} onChanged={subtitleState.reload} />
      <ConfirmDialog
        open={removing}
        onOpenChange={(open) => {
          setRemoving(open)
          setDeleteFiles(false)
        }}
        title={`Remove ${title}?`}
        description={
          <>
            It leaves your library, stops all monitoring, and cancels its unfinished downloads.
            <DeleteFilesOption checked={deleteFiles} onChange={setDeleteFiles} />
          </>
        }
        confirmLabel={deleteFiles ? 'Remove and delete' : 'Remove'}
        onConfirm={async () => {
          await onRemove(stored.id, deleteFiles)
          toast(`Removed ${title}`)
          onClose()
        }}
      />
      {release && (
        <ReleaseDialog
          key={release.key}
          open={release.open}
          active={active}
          seriesId={stored.id}
          seriesTitle={title}
          target={release.value}
          seasons={requested.includes(release.value.season) ? requested : undefined}
          episodes={stored.episodes}
          onClose={hideRelease}
          onGrabbed={(id) => {
            setHistoryKey((key) => key + 1)
            onGrabbed(id)
          }}
        />
      )}
      {rename && (
        <RenameDialog
          key={rename.key}
          open={rename.open}
          seriesId={stored.id}
          onClose={hideRename}
          onRenamed={() => {
            setHistoryKey((key) => key + 1)
            void onReload()
          }}
        />
      )}
    </>
  )
}

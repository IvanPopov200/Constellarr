import { useCallback, useEffect, useRef, useState } from 'react'
import { Dialog } from 'radix-ui'
import { CaptionsIcon, ChevronRightIcon, EllipsisIcon, EyeIcon, EyeOffIcon, FileDownIcon, SearchIcon, Trash2Icon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { MediaHero, Rating } from '@/components/ui/media'
import { Menu, MenuItem } from '@/components/ui/menu'
import { NumberInput } from '@/components/ui/number-input'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { StatusLabel } from '@/components/ui/status'
import { useDialog } from '@/components/tv-dialog'
import { List, ListRow } from '@/components/ui/list'
import { ReleaseDialog } from '@/components/tv-release-dialog'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { failureText } from '@/components/torrents-shared'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import {
  airDateValue,
  bestFile,
  episodeCode,
  episodeState,
  episodeSubtitleHref,
  fileName,
  folderLabel,
  formatDate,
  formatDateTime,
  historyEvent,
  monitorLabel,
  monitorModes,
  monitorValue,
  seasonLabel,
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
  type MovieProfile,
  type RenameResult,
  type RootFolder,
  type Series,
  type Target,
  type TvHistoryEntry,
} from '@/lib/tv-api'
import { cn } from 'cn'

type Settings = Partial<Pick<Series, 'monitored' | 'monitorMode' | 'profileId' | 'rootId' | 'tags'>>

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

function EpisodeRow({
  seriesId,
  episode,
  canWrite,
  canReadSubtitles,
  onToggle,
  onSearch,
  onRemove,
}: {
  seriesId: string
  episode: Episode
  canWrite: boolean
  canReadSubtitles: boolean
  onToggle: () => void
  onSearch: () => void
  onRemove: () => Promise<unknown>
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
          {(episode.rating ?? 0) > 0 && <span className="ml-2 max-sm:hidden"><Rating value={episode.rating} /></span>}
        </p>
        {episode.error && <p className="mt-0.5 text-xs text-destructive">{failureText(episode.error)}</p>}
      </div>
      {showState && <StatusLabel state={state} className="w-32 shrink-0 text-xs font-medium max-sm:hidden" />}
      {file ? (
        <Menu
          trigger={
            <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${name}`} title="More actions">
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
            <MenuItem href={episodeSubtitleHref(episode.id)}>
              <CaptionsIcon />
              Subtitles
            </MenuItem>
          )}
        </Menu>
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
  children,
}: {
  season: number
  episodes: Episode[]
  open: boolean
  canWrite: boolean
  onOpenChange: (open: boolean) => void
  onMonitor: (monitored: boolean) => void
  onSearch: () => void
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
const changed = (result: RenameResult) => result.files.filter((file) => file.from !== file.to)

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

export function SeriesDetailDialog({
  open,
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
  open: boolean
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
  const [release, showRelease, hideRelease] = useDialog<Target>()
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
  const [pinned, setPinned] = useState(false)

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

  // A compact title bar takes over once the hero scrolls away; the dialog portal mounts late, so observe from a ref callback.
  const watchHero = useCallback((node: HTMLDivElement | null) => {
    if (!node) return
    const observer = new IntersectionObserver(([entry]) => setPinned(!entry.isIntersecting && entry.boundingClientRect.top < 100))
    observer.observe(node)
    return () => observer.disconnect()
  }, [])

  const metadata = series.metadata
  const title = metadata.title || 'Untitled'
  const seasonCount = metadata.totalSeasons && metadata.totalSeasons > 0 ? metadata.totalSeasons : seasons.filter((season) => season > 0).length
  const state = seriesStates[seriesStateKey(series)]
  const mode = monitorValue(series)
  const shownHistory = historyAll ? (history ?? []) : (history ?? []).slice(0, 5)

  return (
    <DialogShell open={active && open} variant="sheet" size="lg" title={title} onClose={onClose} header={false} bodyClassName="p-0">
      <div
        inert={!pinned}
        className={cn(
          'sticky top-0 z-30 -mb-13 flex h-13 items-center gap-3 border-b border-border bg-popover pr-3 pl-5 transition-[opacity,transform] duration-200 ease-out motion-reduce:transition-none',
          pinned ? 'opacity-100' : 'pointer-events-none -translate-y-1 opacity-0',
        )}
      >
        <p className="min-w-0 flex-1 truncate text-[15px] font-semibold">{title}</p>
        <Dialog.Close asChild>
          <Button variant="ghost" size="icon-sm" aria-label="Close">
            <XIcon />
          </Button>
        </Dialog.Close>
      </div>

      <MediaHero
        title={title}
        poster={metadata.poster}
        kind="tv"
        meta={
          <>
            {metadata.year > 0 && <span>{metadata.year}</span>}
            {seasonCount > 0 && <span>{seasonCount} season{seasonCount === 1 ? '' : 's'}</span>}
            {(metadata.rating ?? 0) > 0 && <span><Rating value={metadata.rating} /></span>}
            {metadata.certification && <span className="max-sm:hidden">{metadata.certification}</span>}
            {strings(metadata.genres).length > 0 && <span className="max-sm:hidden">{strings(metadata.genres).slice(0, 3).join(', ')}</span>}
          </>
        }
        badges={
          <>
            {state.tone !== 'neutral' && state.tone !== 'faint' && <StatusLabel state={state} className="text-[13px] font-medium" />}
            <span className="figures text-[13px] text-muted-foreground">
              {series.total > 0 ? `${series.downloaded} of ${series.total} episodes` : 'No episodes listed'}
            </span>
          </>
        }
        actions={
          <>
            {canWrite ? (
              <>
                <Button onClick={() => showRelease({ season: -1, episode: 0 })}>
                  <SearchIcon data-icon="inline-start" />
                  Search releases
                </Button>
                <Select
                  aria-label="Monitoring"
                  className="w-full sm:w-56"
                  value={mode}
                  onChange={(event) => {
                    const value = event.target.value
                    void save(value === 'off' ? { monitored: false } : { monitored: true, monitorMode: value }, value === 'off' ? 'Monitoring turned off' : `Monitoring ${monitorLabel(value).toLowerCase()}`, 'monitoring')
                  }}
                >
                  <option value="off">Unmonitored</option>
                  {monitorModes.filter((item) => item.value !== 'none' || mode === 'none').map((item) => (
                    <option key={item.value} value={item.value}>
                      Monitor {item.label.toLowerCase()}
                    </option>
                  ))}
                </Select>
              </>
            ) : (
              <span className="text-[13px] text-muted-foreground">{mode === 'off' ? 'Unmonitored' : `Monitoring ${monitorLabel(mode).toLowerCase()}`}</span>
            )}
            <OpenInJellyfin kind="tv" id={stored.id} />
          </>
        }
      >
        {metadata.plot}
      </MediaHero>
      <div aria-hidden="true" ref={watchHero} />

      <div className="space-y-10 px-5 pt-4 pb-10 sm:px-6">
        {series.error && <ErrorNote>{failureText(series.error)}</ErrorNote>}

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
                >
                  {list.map((episode) => (
                    <EpisodeRow
                      key={episode.id}
                      seriesId={stored.id}
                      episode={episode}
                      canWrite={canWrite}
                      canReadSubtitles={canReadSubtitles}
                      onToggle={() => void monitor([episode], !episode.monitored, { episodeIds: [episode.id] }, episodeCode(episode))}
                      onSearch={() => showRelease({ season: episode.season, episode: episode.number })}
                      onRemove={async () => {
                        await tvApi.removeEpisode(stored.id, episode.id)
                        await onReload()
                        toast(`Removed ${episodeCode(episode)}`, { tone: 'success' })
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

        <section className="space-y-2">
          <SectionHeader title="Details" />
          <dl className="divide-y divide-border">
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
            <MetaRow label="Cast">{strings(metadata.cast).join(', ') || 'Unknown'}</MetaRow>
            <MetaRow label="Languages">{strings(metadata.languages).join(', ') || 'Unknown'}</MetaRow>
            <MetaRow label="IMDb">
              {metadata.imdbId ? (
                <a href={`https://www.imdb.com/title/${encodeURIComponent(metadata.imdbId)}/`} target="_blank" rel="noreferrer" className="font-mono text-xs underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground">
                  {metadata.imdbId}
                </a>
              ) : (
                'Offline series'
              )}
            </MetaRow>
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
          <section className="flex flex-wrap gap-2 border-t border-border pt-6">
            <Button variant="outline" size="sm" onClick={() => void refresh()} className="min-w-38" busy={refreshing}>
              Refresh metadata
            </Button>
            <Button variant="outline" size="sm" onClick={() => showRename(true)}>
              Rename files…
            </Button>
            <ConfirmDialog
              trigger={
                <Button variant="destructive" size="sm" className="sm:ml-auto" onClick={() => setDeleteFiles(false)}>
                  Remove series…
                </Button>
              }
              title={`Remove ${title}?`}
              description={
                <>
                  It leaves your library and stops all monitoring. Files stay on disk unless you choose otherwise.
                  <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
                    <CheckboxInput checked={deleteFiles} onChange={(event) => setDeleteFiles(event.target.checked)} />
                    Also move its files to .recycle
                  </label>
                </>
              }
              confirmLabel="Remove"
              onConfirm={async () => {
                await onRemove(stored.id, deleteFiles)
                toast(`Removed ${title}`)
                onClose()
              }}
            />
          </section>
        )}
      </div>

      {release && (
        <ReleaseDialog
          key={release.key}
          open={release.open}
          active={active}
          seriesId={stored.id}
          seriesTitle={title}
          target={release.value}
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
    </DialogShell>
  )
}

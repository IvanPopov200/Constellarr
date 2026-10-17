import { useEffect, useState } from 'react'
import {
  BookmarkIcon,
  CalendarPlusIcon,
  CaptionsIcon,
  CheckIcon,
  ChevronRightIcon,
  CircleAlertIcon,
  FileDownIcon,
  HistoryIcon,
  InfoIcon,
  PencilIcon,
  RefreshCwIcon,
  SaveIcon,
  SearchIcon,
  Settings2Icon,
  Trash2Icon,
  TvIcon,
  XIcon,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Checkbox, Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MediaHero, Rating } from '@/components/ui/media'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { EpisodeProgress, HistoryBadge, SeriesStatusBadge, StatusBadge } from '@/components/tv-ui'
import { ReleaseDialog } from '@/components/tv-release-dialog'
import { errorMessage } from '@/lib/api'
import { formatAge, formatBytes } from '@/lib/format'
import {
  activeStatuses,
  airDateValue,
  availableFiles,
  bestFile,
  episodeCode,
  episodeSubtitleHref,
  formatDate,
  formatDateTime,
  isAired,
  monitorModeHint,
  monitorModeLabel,
  monitorModes,
  normalizeStatus,
  ratingText,
  seasonLabel,
  splitList,
  strings,
  tagsOf,
} from '@/components/tv-shared'
import {
  tvApi,
  type Episode,
  type MovieProfile,
  type RenameResult,
  type RootFolder,
  type Series,
  type Target,
  type TvHistoryEntry,
} from '@/lib/tv-api'
import { cn } from 'cn'

function EpisodeStatus({ episode }: { episode: Episode }) {
  const file = bestFile(episode)
  const status = normalizeStatus(episode.status)
  const showStatus = status !== '' && (!file || status === 'cutoff-unmet' || activeStatuses.has(status))
  return (
    <>
      {file && <Badge variant="success">{file.quality || 'Downloaded'}</Badge>}
      {showStatus && <StatusBadge status={status} />}
      {!file && !status && <Badge variant="neutral">{isAired(episode) ? 'Missing' : 'Upcoming'}</Badge>}
    </>
  )
}

function MonitorButton({
  monitored,
  busy,
  disabled,
  label,
  title,
  onToggle,
}: {
  monitored: boolean
  busy: boolean
  disabled: boolean
  label: string
  title?: string
  onToggle: () => void
}) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-pressed={monitored}
      aria-label={label}
      title={title ?? label}
      disabled={disabled || busy}
      onClick={onToggle}
      className={cn('shrink-0', monitored && 'text-section hover:text-section')}
    >
      {busy ? <Spinner className="text-current" /> : <BookmarkIcon className={cn(monitored && 'fill-current')} />}
    </Button>
  )
}

function EpisodeRow({
  seriesId,
  episode,
  canWrite,
  canReadSubtitles,
  pending,
  onToggle,
  onSearch,
}: {
  seriesId: string
  episode: Episode
  canWrite: boolean
  canReadSubtitles: boolean
  pending: boolean
  onToggle: (episode: Episode, monitored: boolean) => void
  onSearch: (target: Target) => void
}) {
  const file = bestFile(episode)
  const airAt = airDateValue(episode.airDate)
  const code = episodeCode(episode)
  const name = `${code} ${episode.title || 'episode'}`
  return (
    <li className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:items-center sm:gap-3 sm:px-4">
      <div className="flex min-w-0 flex-1 items-start gap-2">
        <MonitorButton
          monitored={episode.monitored}
          busy={pending}
          disabled={!canWrite}
          label={`Download ${code} automatically when a release matches`}
          onToggle={() => onToggle(episode, !episode.monitored)}
        />
        <span className="mt-[7px] w-[3.75rem] shrink-0 font-mono text-xs text-muted-foreground">{code}</span>
        <div className="min-w-0 flex-1 py-1">
          <p className="text-[13px] leading-snug font-medium break-words">{episode.title || 'Untitled episode'}</p>
          <p className="mt-0.5 flex flex-wrap items-center gap-x-2.5 text-xs text-muted-foreground tabular-nums">
            <span>{airAt === null ? 'Air date unknown' : formatDate(airAt)}</span>
            <Rating value={episode.rating} />
            {file && <span className="font-mono">{formatBytes(file.size)}</span>}
            {episode.lastSearchAt && <span>Searched {formatAge(episode.lastSearchAt)}</span>}
          </p>
          {episode.error && <p className="text-xs text-destructive">{episode.error}</p>}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-1.5 pl-[calc(2rem+0.5rem)] sm:justify-end sm:pl-0">
        <EpisodeStatus episode={episode} />
        {file && (
          <Button asChild size="icon-sm" variant="ghost">
            <a href={tvApi.fileUrl(seriesId, file.path)} download aria-label={`Download ${name} file`} title={file.path}>
              <FileDownIcon />
            </a>
          </Button>
        )}
        {file && canReadSubtitles && (
          <Button asChild size="icon-sm" variant="ghost">
            <a href={episodeSubtitleHref(episode.id)} aria-label={`Subtitles for ${name}`} title={`Open subtitles for ${name}`}>
              <CaptionsIcon />
            </a>
          </Button>
        )}
        {canWrite && (
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label={`Search releases for ${name}`}
            title="Search releases"
            onClick={() => onSearch({ season: episode.season, episode: episode.number })}
          >
            <SearchIcon />
          </Button>
        )}
      </div>
    </li>
  )
}

export function SeriesDetailDialog({
  active,
  series,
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
  onChanged,
}: {
  active: boolean
  series: Series
  profiles: MovieProfile[]
  roots: RootFolder[]
  canWrite: boolean
  canReadSettings: boolean
  canReadSubtitles: boolean
  onClose: () => void
  onSave: (series: Series) => Promise<Series>
  onReload: () => void
  onRemove: (id: string, deleteFiles: boolean) => Promise<void>
  onGrabbed: (id: string) => void
  onChanged: () => void
}) {
  const [form, setForm] = useState(() => ({
    monitored: series.monitored,
    monitorMode: series.monitorMode || 'all',
    profileId: series.profileId,
    rootId: series.rootId,
    tags: tagsOf(series).join(', '),
  }))
  const [saving, setSaving] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [renaming, setRenaming] = useState<'preview' | 'apply' | null>(null)
  const [renameResult, setRenameResult] = useState<RenameResult | null>(null)
  const [removing, setRemoving] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState(false)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [releaseTarget, setReleaseTarget] = useState<Target | null>(null)
  const [manual, setManual] = useState({ season: '0', number: '', title: '', airDate: '' })
  const [manualBusy, setManualBusy] = useState(false)
  const [pendingEpisodes, setPendingEpisodes] = useState<Set<string>>(new Set())
  const [monitorBusy, setMonitorBusy] = useState('')
  const [seasonToggled, setSeasonToggled] = useState<Record<number, boolean>>({})
  const [history, setHistory] = useState<TvHistoryEntry[] | null>(null)
  const [historyError, setHistoryError] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const savedForm = {
    monitored: series.monitored,
    monitorMode: series.monitorMode || 'all',
    profileId: series.profileId,
    rootId: series.rootId,
    tags: tagsOf(series).join(', '),
  }
  const dirty =
    form.monitored !== savedForm.monitored ||
    form.monitorMode !== savedForm.monitorMode ||
    form.profileId !== savedForm.profileId ||
    form.rootId !== savedForm.rootId ||
    form.tags !== savedForm.tags

  // Polling refreshes keep arriving; never discard an unsaved monitoring edit.
  useEffect(() => {
    if (dirty) return
    // eslint-disable-next-line react-hooks/set-state-in-effect -- only replaces a clean form after a refresh
    setForm({
      monitored: series.monitored,
      monitorMode: series.monitorMode || 'all',
      profileId: series.profileId,
      rootId: series.rootId,
      tags: tagsOf(series).join(', '),
    })
  }, [series, dirty])

  useEffect(() => {
    const controller = new AbortController()
    tvApi
      .history(series.id, controller.signal)
      .then((entries) => {
        if (!controller.signal.aborted) setHistory(entries)
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setHistoryError(errorMessage(cause))
      })
    return () => controller.abort()
  }, [series.id])

  const episodes = series.episodes ?? []
  const seasons = [...new Set(episodes.map((episode) => episode.season))].sort((a, b) => a - b)
  // The newest regular season opens first; specials only open by themselves when nothing else exists.
  const latestSeason = seasons.filter((season) => season > 0).at(-1) ?? seasons[0]

  const save = async () => {
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const saved = await onSave({
        ...series,
        monitored: form.monitored,
        monitorMode: form.monitorMode,
        profileId: form.profileId,
        rootId: form.rootId,
        tags: splitList(form.tags),
      })
      setForm({
        monitored: saved.monitored,
        monitorMode: saved.monitorMode || 'all',
        profileId: saved.profileId,
        rootId: saved.rootId,
        tags: tagsOf(saved).join(', '),
      })
      setNotice('Series settings saved.')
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
      await tvApi.refresh(series.id)
      onReload()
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
      const result = await tvApi.rename(series.id, preview)
      setRenameResult(result)
      if (!preview && result.applied) onChanged()
      setNotice(
        preview
          ? `${result.files.length} file(s) checked. Nothing changed yet.`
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
      await onRemove(series.id, deleteFiles)
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setRemoving(false)
    }
  }

  const toggleEpisode = async (episode: Episode, monitored: boolean) => {
    setPendingEpisodes((previous) => new Set(previous).add(episode.id))
    setError('')
    setNotice('')
    try {
      await tvApi.monitor(series.id, { episodeIds: [episode.id], monitored })
      onReload()
      setNotice(
        monitored
          ? `Downloading ${episodeCode(episode)} automatically when a release matches.`
          : `Stopped automatic downloads for ${episodeCode(episode)}.`,
      )
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setPendingEpisodes((previous) => {
        const next = new Set(previous)
        next.delete(episode.id)
        return next
      })
    }
  }

  const monitorScope = async (scope: number | null, monitored: boolean, key: string) => {
    setMonitorBusy(key)
    setError('')
    setNotice('')
    try {
      await tvApi.monitor(series.id, scope === null ? { monitored } : { season: scope, monitored })
      onReload()
      setNotice(
        `${monitored ? 'Downloading' : 'Stopped downloading'} ${
          scope === null ? 'every episode' : scope === 0 ? 'specials' : `season ${scope}`
        } automatically.`,
      )
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setMonitorBusy('')
    }
  }

  const addManualEpisode = async () => {
    const season = Number(manual.season)
    const number = Number(manual.number)
    if (!Number.isInteger(season) || season < 0) {
      setError('Enter a season number of 0 or more (0 is specials).')
      return
    }
    if (!Number.isInteger(number) || number <= 0) {
      setError('Enter an episode number of 1 or more.')
      return
    }
    setManualBusy(true)
    setError('')
    setNotice('')
    try {
      await tvApi.addEpisode(series.id, {
        season,
        number,
        title: manual.title.trim() || undefined,
        airDate: manual.airDate.trim() || undefined,
      })
      setManual({ season: String(season), number: '', title: '', airDate: '' })
      onReload()
      onChanged()
      setNotice(`Added ${seasonLabel(season)} episode ${number}.`)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setManualBusy(false)
    }
  }

  const metadata = series.metadata
  const genres = strings(metadata.genres)
  const seasonCount = metadata.totalSeasons && metadata.totalSeasons > 0 ? metadata.totalSeasons : seasons.filter((season) => season > 0).length
  const seasonEpisodes = (season: number) =>
    episodes.filter((episode) => episode.season === season).sort((a, b) => a.number - b.number)

  return (
    <DialogShell
      open={active}
      variant="sheet"
      size="lg"
      title={metadata.title || 'Series details'}
      onClose={onClose}
      bodyClassName="flex flex-col gap-8 sm:px-6"
      header={
        <MediaHero
          title={metadata.title || 'Untitled'}
          poster={metadata.poster}
          kind="tv"
          eyebrow="TV series"
          meta={
            <>
              <span>{metadata.year > 0 ? metadata.year : 'Year unknown'}</span>
              {seasonCount > 0 && (
                <span>
                  {seasonCount} season{seasonCount === 1 ? '' : 's'}
                </span>
              )}
              {ratingText(metadata.rating) && (
                <span title={metadata.votes > 0 ? `IMDb, ${metadata.votes.toLocaleString()} votes` : 'IMDb'}>
                  <Rating value={metadata.rating} />
                </span>
              )}
            </>
          }
          badges={
            <>
              <SeriesStatusBadge series={series} />
              <Badge variant={series.monitored ? 'info' : 'neutral'}>
                {series.monitored ? `Automatic downloads · ${monitorModeLabel(series.monitorMode || 'all')}` : 'Automatic downloads off'}
              </Badge>
              {metadata.certification && <Badge variant="outline">{metadata.certification}</Badge>}
              {genres.slice(0, 3).map((genre) => (
                <Badge key={genre} variant="outline">
                  {genre}
                </Badge>
              ))}
            </>
          }
          actions={
            canWrite && (
              <>
                <Button onClick={() => setReleaseTarget({ season: -1, episode: 0 })} aria-label={`Search releases for the whole ${metadata.title || 'series'}`}>
                  <SearchIcon data-icon="inline-start" />
                  Search whole series
                </Button>
                <Button variant="outline" disabled={refreshing} onClick={() => void refresh()}>
                  {refreshing ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
                  {refreshing ? 'Refreshing…' : 'Refresh metadata'}
                </Button>
              </>
            )
          }
        >
          {metadata.plot}
        </MediaHero>
      }
      footer={
        canWrite &&
        dirty && (
          <>
            <p role="status" className="mr-auto flex items-center gap-2 text-[13px] text-muted-foreground">
              <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />
              You have unsaved changes.
            </p>
            <Button variant="ghost" disabled={saving} onClick={() => setForm(savedForm)}>
              Discard
            </Button>
            <Button disabled={saving} onClick={() => void save()}>
              {saving ? <Spinner className="text-current" /> : <SaveIcon data-icon="inline-start" />}
              Save changes
            </Button>
          </>
        )
      }
    >
      {(error || notice) && (
        <div className="sticky -top-5 z-10 -mx-5 -mt-5 -mb-4 space-y-2 bg-popover px-5 pt-5 pb-3 sm:-mx-6 sm:px-6">
          {error && <ErrorNote>{error}</ErrorNote>}
          {notice && (
            <Callout
              tone="success"
              action={
                <Button variant="ghost" size="icon-xs" aria-label="Dismiss message" onClick={() => setNotice('')}>
                  <XIcon />
                </Button>
              }
            >
              {notice}
            </Callout>
          )}
        </div>
      )}
      {series.error && <Callout tone="danger">{series.error}</Callout>}

      <section className="space-y-4">
        <SectionHeader
          title="Episodes"
          action={
            canWrite && (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={monitorBusy !== ''}
                  aria-label="Download every episode of this series automatically"
                  onClick={() => void monitorScope(null, true, 'all')}
                >
                  {monitorBusy === 'all' ? <Spinner className="text-current" /> : <CheckIcon data-icon="inline-start" />}
                  Download all automatically
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={monitorBusy !== ''}
                  aria-label="Stop downloading every episode of this series automatically"
                  onClick={() => void monitorScope(null, false, 'none')}
                >
                  Stop all
                </Button>
              </>
            )
          }
        />
        <EpisodeProgress series={series} className="max-w-md" />

        {episodes.length === 0 ? (
          <EmptyState
            icon={TvIcon}
            title="No episodes yet"
            description="Refresh metadata to fetch the episode list, or add episodes manually below for specials and offline series."
          />
        ) : (
          <div className="space-y-3">
            {seasons.map((season) => {
              const list = seasonEpisodes(season)
              const downloaded = list.filter((episode) => availableFiles(episode).length > 0).length
              const wanted = list.filter((episode) => episode.monitored && availableFiles(episode).length === 0).length
              const allMonitored = list.every((episode) => episode.monitored)
              const open = seasonToggled[season] ?? season === latestSeason
              const listId = `tv-season-${series.id}-${season}`
              const label = seasonLabel(season)
              return (
                <Card key={season} className="gap-0 py-0">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-2 px-3 py-2 sm:gap-x-3 sm:px-4">
                    <button
                      type="button"
                      aria-expanded={open}
                      aria-controls={listId}
                      onClick={() => setSeasonToggled({ ...seasonToggled, [season]: !open })}
                      className="flex min-w-0 flex-1 basis-40 items-center gap-2 rounded-lg py-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                    >
                      <ChevronRightIcon aria-hidden="true" className={cn('size-4 shrink-0 text-muted-foreground transition-transform duration-200', open && 'rotate-90')} />
                      <span className="font-heading text-[15px] font-semibold">{label}</span>
                      <span className="text-xs text-muted-foreground tabular-nums">
                        {downloaded} / {list.length}
                      </span>
                    </button>
                    <ProgressBar
                      value={list.length > 0 ? (downloaded / list.length) * 100 : null}
                      tone="section"
                      size="sm"
                      label={`${downloaded} of ${list.length} ${label} episodes downloaded`}
                      className="hidden w-24 sm:block"
                    />
                    {wanted > 0 && <Badge variant="warning">{wanted} wanted</Badge>}
                    <div className="flex items-center gap-1">
                      {canWrite && season > 0 && (
                        <Button
                          size="xs"
                          variant="outline"
                          aria-label={`Search releases for ${label}`}
                          onClick={() => setReleaseTarget({ season, episode: 0 })}
                        >
                          <SearchIcon data-icon="inline-start" />
                          <span className="max-sm:sr-only">Search season</span>
                        </Button>
                      )}
                      {canWrite && (
                        <MonitorButton
                          monitored={allMonitored}
                          busy={monitorBusy === `season-${season}`}
                          disabled={monitorBusy !== ''}
                          label={`Download ${label} automatically`}
                          title={allMonitored ? `Stop downloading ${label} automatically` : `Search indexers and download ${label} automatically`}
                          onToggle={() => void monitorScope(season, !allMonitored, `season-${season}`)}
                        />
                      )}
                    </div>
                  </div>
                  {open && (
                    <ul id={listId} className="divide-y divide-border border-t border-border">
                      {list.map((episode) => (
                        <EpisodeRow
                          key={episode.id}
                          seriesId={series.id}
                          episode={episode}
                          canWrite={canWrite}
                          canReadSubtitles={canReadSubtitles}
                          pending={pendingEpisodes.has(episode.id)}
                          onToggle={(item, monitored) => void toggleEpisode(item, monitored)}
                          onSearch={setReleaseTarget}
                        />
                      ))}
                    </ul>
                  )}
                </Card>
              )
            })}
          </div>
        )}

        {canWrite && (
          <Disclosure
            icon={CalendarPlusIcon}
            title="Add an episode manually"
            description="For specials and offline series. Season 0 is the specials season."
          >
            <div className="grid gap-4 sm:grid-cols-4">
              <Field label="Season" htmlFor="tv-manual-season">
                <Input
                  id="tv-manual-season"
                  type="number"
                  min="0"
                  value={manual.season}
                  onChange={(event) => setManual({ ...manual, season: event.target.value })}
                />
              </Field>
              <Field label="Episode" htmlFor="tv-manual-number">
                <Input
                  id="tv-manual-number"
                  type="number"
                  min="1"
                  value={manual.number}
                  onChange={(event) => setManual({ ...manual, number: event.target.value })}
                />
              </Field>
              <Field label="Title" htmlFor="tv-manual-title" className="sm:col-span-2">
                <Input id="tv-manual-title" value={manual.title} onChange={(event) => setManual({ ...manual, title: event.target.value })} />
              </Field>
              <Field label="Air date" htmlFor="tv-manual-airdate" className="sm:col-span-2">
                <Input
                  id="tv-manual-airdate"
                  type="date"
                  value={manual.airDate}
                  onChange={(event) => setManual({ ...manual, airDate: event.target.value })}
                />
              </Field>
              <div className="flex items-end justify-end sm:col-span-2">
                <Button variant="outline" disabled={manualBusy} onClick={() => void addManualEpisode()}>
                  {manualBusy ? <Spinner className="text-current" /> : <CalendarPlusIcon data-icon="inline-start" />}
                  Add episode
                </Button>
              </div>
            </div>
          </Disclosure>
        )}
      </section>

      <section className="space-y-4">
        <SectionHeader title="Downloads and organization" description="How Constellarr finds and files this series." />
        {canWrite ? (
          <div className="space-y-4">
            <div className="well space-y-4 p-4">
              <Switch
                id="tv-detail-monitored"
                label="Download automatically"
                description={
                  form.monitored
                    ? 'Constellarr searches indexers and downloads releases for this series.'
                    : 'Off: nothing is searched or downloaded. Missing episodes wait in Wanted until you choose a release.'
                }
                checked={form.monitored}
                onChange={(monitored) => setForm({ ...form, monitored })}
              />
              {form.monitored && (
                <Field label="Episodes to download" htmlFor="tv-detail-mode" hint={monitorModeHint(form.monitorMode)} className="sm:max-w-sm">
                  <Select
                    id="tv-detail-mode"
                    className="w-full"
                    value={form.monitorMode}
                    onChange={(event) => setForm({ ...form, monitorMode: event.target.value })}
                  >
                    {monitorModes.map((mode) => (
                      <option key={mode.value} value={mode.value}>
                        {mode.label}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
            </div>
            <Disclosure icon={Settings2Icon} title="Quality profile, root folder, and tags">
              <div className="grid gap-4 sm:grid-cols-2">
                {canReadSettings && (
                  <Field label="Quality profile" htmlFor="tv-detail-profile">
                    <Select
                      id="tv-detail-profile"
                      className="w-full"
                      value={form.profileId}
                      onChange={(event) => setForm({ ...form, profileId: event.target.value })}
                    >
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
                  <Field label="Root folder" htmlFor="tv-detail-root">
                    <Select
                      id="tv-detail-root"
                      className="w-full"
                      value={form.rootId}
                      onChange={(event) => setForm({ ...form, rootId: event.target.value })}
                    >
                      <option value="">Default</option>
                      {roots.map((root) => (
                        <option key={root.id || root.path} value={root.id}>
                          {root.path}
                        </option>
                      ))}
                    </Select>
                  </Field>
                )}
                <Field label="Tags" htmlFor="tv-detail-tags" hint="Comma separated." className="sm:col-span-2">
                  <Input id="tv-detail-tags" value={form.tags} placeholder="kids, anime" onChange={(event) => setForm({ ...form, tags: event.target.value })} />
                </Field>
              </div>
              {!canReadSettings ? (
                <p className="mt-4 flex items-center gap-2 text-xs text-muted-foreground">
                  <InfoIcon aria-hidden="true" className="size-4 shrink-0" />
                  The current root folder and quality profile stay as configured on the server.
                </p>
              ) : (
                (profiles.length === 0 || roots.length === 0) && (
                  <p className="mt-4 flex items-center gap-2 text-xs text-warning">
                    <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0" />
                    {roots.length === 0 ? (
                      <span>
                        Add a TV root folder in{' '}
                        <a href="#storage" className="underline underline-offset-4">
                          Storage & Paths
                        </a>
                        .
                      </span>
                    ) : (
                      'Create a shared quality profile in the Profiles tab.'
                    )}
                  </p>
                )
              )}
            </Disclosure>
          </div>
        ) : (
          <dl className="well divide-y divide-border px-4">
            <MetaRow label="Automatic downloads">{form.monitored ? 'On' : 'Off'}</MetaRow>
            <MetaRow label="Episodes to download">{monitorModeLabel(series.monitorMode || 'all')}</MetaRow>
            <MetaRow label="Quality profile">
              {profiles.find((profile) => profile.id === series.profileId)?.name || (series.profileId ? 'Configured profile' : 'Default')}
            </MetaRow>
            <MetaRow label="Root folder">
              {roots.find((root) => root.id === series.rootId)?.path || (series.rootId ? 'Configured root folder' : 'Default')}
            </MetaRow>
            <MetaRow label="Tags">{tagsOf(series).join(', ') || 'None'}</MetaRow>
            <p className="py-2 text-xs text-muted-foreground">Editing series settings requires library write access.</p>
          </dl>
        )}
      </section>

      <Disclosure icon={InfoIcon} title="Series details" description="Cast, languages, and catalog information.">
        <dl className="divide-y divide-border">
          <MetaRow label="IMDb ID">
            <span className="font-mono text-xs">{metadata.imdbId || 'None (offline series)'}</span>
          </MetaRow>
          <MetaRow label="Cast">{strings(metadata.cast).join(', ') || 'Unknown'}</MetaRow>
          <MetaRow label="Languages">{strings(metadata.languages).join(', ') || 'Unknown'}</MetaRow>
          <MetaRow label="Tags">{tagsOf(series).join(', ') || 'None'}</MetaRow>
          <MetaRow label="Added">{formatDate(Date.parse(series.addedAt) || null)}</MetaRow>
          <MetaRow label="Metadata">{series.lastRefreshAt ? `Refreshed ${formatAge(series.lastRefreshAt)}` : 'Not refreshed yet'}</MetaRow>
        </dl>
      </Disclosure>

      <Disclosure icon={HistoryIcon} title={`History${history !== null && history.length > 0 ? ` (${history.length})` : ''}`}>
        {historyError ? (
          <ErrorNote>{historyError}</ErrorNote>
        ) : history === null ? (
          <LoadingState>Loading history…</LoadingState>
        ) : history.length === 0 ? (
          <p className="text-[13px] text-muted-foreground">No history for this series yet.</p>
        ) : (
          <ul className="-my-1 divide-y divide-border">
            {history.map((entry) => (
              <li key={entry.id} className="flex flex-wrap items-start gap-x-3 gap-y-1 py-2.5">
                <div className="w-28 shrink-0 pt-0.5">
                  <HistoryBadge type={entry.type} />
                </div>
                <span className="min-w-0 flex-1 basis-48 text-[13px] break-words">{entry.message}</span>
                <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)} className="text-xs text-muted-foreground">
                  {formatAge(entry.createdAt)}
                </time>
              </li>
            ))}
          </ul>
        )}
      </Disclosure>

      {canWrite && (
        <section className="space-y-4">
          <SectionHeader title="Maintenance" description="Rename imported files to your naming template, or remove the series from the catalog." />
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={renaming !== null} onClick={() => void runRename(true)}>
              {renaming === 'preview' ? <Spinner className="text-current" /> : <PencilIcon data-icon="inline-start" />}
              Rename preview
            </Button>
            {!confirmRemove && (
              <Button variant="destructive" aria-expanded={confirmRemove} onClick={() => setConfirmRemove(true)}>
                <Trash2Icon data-icon="inline-start" />
                Remove from catalog
              </Button>
            )}
          </div>

          {confirmRemove && (
            <Callout
              tone="danger"
              title={`Remove ${metadata.title || 'this series'} from the catalog?`}
              action={
                <>
                  <Button variant="outline" size="sm" autoFocus onClick={() => setConfirmRemove(false)}>
                    Cancel
                  </Button>
                  <Button
                    variant="destructive"
                    size="sm"
                    disabled={removing}
                    aria-label={`Remove ${metadata.title || 'series'} from the catalog`}
                    onClick={() => void remove()}
                  >
                    {removing ? <Spinner className="text-current" /> : <Trash2Icon data-icon="inline-start" />}
                    Remove
                  </Button>
                </>
              }
            >
              <p>Imported files stay on disk unless you recycle them.</p>
              <Checkbox className="mt-2" label="Move episode files to .recycle" checked={deleteFiles} onChange={setDeleteFiles} />
            </Callout>
          )}

          {renameResult && (
            <div className="well space-y-3 p-4">
              <p className="text-sm font-semibold">{renameResult.applied ? 'Renamed files' : 'Rename preview, nothing changed yet'}</p>
              {renameResult.files.length === 0 ? (
                <p className="text-xs text-muted-foreground">No files to rename.</p>
              ) : (
                <ul className="space-y-2 font-mono text-xs">
                  {renameResult.files.map((file, index) => (
                    <li key={`${file.from}-${index}`} className="break-all">
                      <span className="text-muted-foreground">{file.from}</span>
                      <span className="text-faint-foreground"> → </span>
                      <span>{file.to}</span>
                    </li>
                  ))}
                </ul>
              )}
              {!renameResult.applied && renameResult.files.length > 0 && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={renaming !== null}
                  aria-label={`Rename ${renameResult.files.length} series files on disk`}
                  onClick={() => void runRename(false)}
                >
                  {renaming === 'apply' ? <Spinner className="text-current" /> : <CheckIcon data-icon="inline-start" />}
                  Apply rename
                </Button>
              )}
            </div>
          )}
        </section>
      )}

      {releaseTarget && (
        <ReleaseDialog
          key={`${releaseTarget.season}-${releaseTarget.episode}`}
          active={active}
          seriesId={series.id}
          seriesTitle={metadata.title}
          target={releaseTarget}
          onClose={() => setReleaseTarget(null)}
          onGrabbed={onGrabbed}
        />
      )}
    </DialogShell>
  )
}

import { useState } from 'react'
import { CaptionsIcon, CheckIcon, DownloadIcon, FileIcon, ListIcon, RefreshCwIcon, RotateCwIcon, SearchIcon, Trash2Icon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Callout, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MenuItem } from '@/components/ui/menu'
import { SectionHeader } from '@/components/ui/page'
import { StatusLabel } from '@/components/ui/status'
import { toast } from '@/components/ui/toast'
import { failureText, isMissingReleaseError } from '@/components/torrents-shared'
import { activeStates, bestFile, formatDate, formatDateTime, movieState, movieStatus, pluralize, splitList, strings, titleOf, torrentCopyNote, useLoad } from '@/components/movies-model'
import { MovieReleases } from '@/components/movies-releases'
import { DeleteFilesOption, ProfileSelect, RootSelect } from '@/components/movies-shared'
import { SubtitleProfileSelect } from '@/components/subtitle-languages'
import { TitleSubtitleDialog } from '@/components/subtitles-detail'
import { SubtitleTracks } from '@/components/subtitles-ui'
import { TitlePage, type TitleTab } from '@/components/title-page'
import { api, errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { useLive } from '@/lib/discovery-api'
import { formatAge, formatBytes } from '@/lib/format'
import { fileName } from '@/components/tv-shared'
import { moviesApi, type Movie, type MovieFile, type MovieProfile, type RenameResult, type RootFolder } from '@/lib/movies-api'
import { subtitlesApi, useSubtitleProfiles, useSubtitleUpdates } from '@/lib/subtitles-api'

export type DetailTab = TitleTab | 'releases' | 'subtitles'

const failedEvents = new Set(['download-failed', 'import-failed'])

function eventLabel(type: string) {
  const label = (type || 'event').replace(/[-_]/g, ' ')
  return label.charAt(0).toUpperCase() + label.slice(1)
}

// Resolution and HDR as the file name and quality describe them; Constellarr does not probe video.
function fileTraits(file: MovieFile) {
  const resolution = /(\d{3,4})p/i.exec(`${file.quality} ${file.path}`)?.[1]
  return [resolution === '2160' ? '4K' : resolution && `${resolution}p`, /\b(hdr10\+?|hdr|dv|dovi|dolby.?vision)\b/i.test(file.path) && 'HDR'].filter((trait): trait is string => Boolean(trait))
}

function Languages({ label, values }: { label: string; values: string[] }) {
  if (values.length === 0) return null
  return (
    <span className="flex items-center gap-1.5">
      {label}
      {[...new Set(values)].map((value) => <Badge key={value} variant="outline" className="uppercase">{value}</Badge>)}
    </span>
  )
}

export function MovieDetail({
  movie,
  profiles,
  roots,
  initialTab,
  onClose,
  onSave,
  onRemove,
  onMerge,
  onGrabbed,
}: {
  movie: Movie
  profiles: MovieProfile[]
  roots: RootFolder[]
  initialTab: DetailTab
  onClose: () => void
  onSave: (movie: Movie) => Promise<Movie>
  onRemove: (id: string, deleteFiles: boolean) => Promise<void>
  onMerge: (movie: Movie) => void
  onGrabbed: (id: string) => void
}) {
  const { can } = useAuth()
  const canWrite = can('library.write')
  const canReadSettings = can('settings.read')
  const canReadSubtitles = can('subtitles.read')
  const [tab, setTab] = useState<TitleTab>(initialTab === 'overview' ? 'overview' : 'library')
  const [choosing, setChoosing] = useState(initialTab === 'releases' && canWrite)
  const [saving, setSaving] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [renaming, setRenaming] = useState<'preview' | 'apply' | null>(null)
  const [rename, setRename] = useState<RenameResult | null>(null)
  const [removing, setRemoving] = useState(false)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [queueAction, setQueueAction] = useState(false)
  const [subtitlesOpen, setSubtitlesOpen] = useState(initialTab === 'subtitles' && canReadSubtitles)
  const subtitleProfiles = useSubtitleProfiles(canWrite && canReadSettings)
  const history = useLoad((signal) => moviesApi.history(movie.id, signal), `${movie.id}:${movie.updatedAt}:${movie.status}`)
  const files = movie.files ?? []
  const best = bestFile(movie)
  // Audio and subtitle languages come from the subtitle tools, which probe the main file when they can.
  const showSubtitles = Boolean(best && canReadSubtitles && tab === 'library')
  const media = useLive(`${movie.id}:${best?.path}:${movie.subtitleProfileId}:${showSubtitles}`, async (signal) => {
    if (!showSubtitles) return null
    return Promise.all([subtitlesApi.streams('movie', movie.id, signal).catch(() => []), subtitlesApi.detail('movie', movie.id, signal)])
  })
  useSubtitleUpdates(showSubtitles, media.reload)

  const state = movieState(movie)
  const title = titleOf(movie)
  const present = files.some((file) => !file.missing)
  const queued = (activeStates.has(state) || state === 'paused' || state === 'failed') && !!movie.jobId
  const queueLink = movie.jobProtocol === 'torrent' ? '#torrents' : '#usenet'
  const chooseRelease = () => {
    setTab('library')
    setChoosing(true)
  }

  const save = async (changes: Partial<Movie>, message: string) => {
    setSaving(true)
    try {
      await onSave({ ...movie, ...changes })
      toast(message, { tone: 'success' })
    } catch (cause) {
      toast(`Could not save. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  // Resume a paused download or retry a failed one, then show the movie's new state.
  const runQueueAction = async (action: 'resume' | 'retry') => {
    if (!movie.jobId) return
    setQueueAction(true)
    try {
      await (action === 'resume' ? api.resumeDownload(movie.jobId) : api.retryDownload(movie.jobId))
      onMerge(await moviesApi.get(movie.id))
    } catch (cause) {
      toast(`Could not ${action} the download. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setQueueAction(false)
    }
  }

  const searchSubtitles = async () => {
    try {
      const { queued } = await subtitlesApi.searchMissing({ movieId: movie.id })
      toast(queued > 0 ? `Searching for ${pluralize(queued, 'missing subtitle')}.` : 'No subtitles are missing.')
    } catch (cause) {
      toast(`Could not search for subtitles. ${errorMessage(cause)}`, { tone: 'error' })
    }
  }

  const refresh = async () => {
    setRefreshing(true)
    try {
      onMerge(await moviesApi.refresh(movie.id))
      toast('Metadata refreshed', { tone: 'success' })
    } catch (cause) {
      toast(`Could not refresh metadata. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setRefreshing(false)
    }
  }

  const runRename = async (preview: boolean) => {
    setRenaming(preview ? 'preview' : 'apply')
    try {
      const result = await moviesApi.rename(movie.id, preview)
      setRename(result)
      if (!preview) {
        onMerge(await moviesApi.get(movie.id))
        toast(result.applied ? `Renamed ${pluralize(result.files?.length ?? 0, 'file')}` : 'Nothing needed renaming', { tone: 'success' })
      }
    } catch (cause) {
      toast(`Could not rename. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setRenaming(null)
    }
  }

  const releaseLabel = state === 'upgrade' ? 'Find an upgrade' : state === 'failed' ? 'Choose another release' : 'Choose a release'
  const preferAnotherRelease = state === 'failed' && canWrite && isMissingReleaseError(movie.error)
  const primary =
    preferAnotherRelease ? (
      <Button onClick={chooseRelease}>
        <SearchIcon data-icon="inline-start" />
        Choose another release
      </Button>
    ) : (state === 'paused' || state === 'failed') && queued && can('downloads.write') ? (
      <Button busy={queueAction} onClick={() => void runQueueAction(state === 'paused' ? 'resume' : 'retry')}>
        {state === 'paused' ? 'Resume download' : 'Retry download'}
      </Button>
    ) : queued && state !== 'failed' && can('downloads.read') ? (
      <Button asChild>
        <a href={queueLink}><StatusLabel state={movieStatus(movie)} /></a>
      </Button>
    ) : present ? (
      <Button onClick={() => setTab('library')}>
        <CheckIcon data-icon="inline-start" />
        In library
      </Button>
    ) : canWrite ? (
      <Button onClick={chooseRelease}>
        <SearchIcon data-icon="inline-start" />
        {releaseLabel}
      </Button>
    ) : (
      <Badge variant="outline" className="h-9 px-3 text-[13px]"><StatusLabel state={movieStatus(movie)} /></Badge>
    )

  const menu = (
    <>
      {preferAnotherRelease && queued && can('downloads.write') && (
        <MenuItem onSelect={() => void runQueueAction('retry')} disabled={queueAction}>
          <RotateCwIcon />
          Retry same release
        </MenuItem>
      )}
      {canWrite && (
        <MenuItem onSelect={chooseRelease}>
          <SearchIcon />
          {releaseLabel}
        </MenuItem>
      )}
      {queued && can('downloads.read') && (
        <MenuItem href={queueLink}>
          <ListIcon />
          View in queue
        </MenuItem>
      )}
      {present && canReadSubtitles && (
        <MenuItem onSelect={() => setSubtitlesOpen(true)}>
          <CaptionsIcon />
          Subtitles
        </MenuItem>
      )}
      {present && can('subtitles.write') && (
        <MenuItem onSelect={() => void searchSubtitles()}>
          <SearchIcon />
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
        <MenuItem destructive onSelect={() => setRemoving(true)}>
          <Trash2Icon />
          Remove from catalog…
        </MenuItem>
      )}
    </>
  )

  const streams = media.data?.[0] ?? []
  const subtitles = media.data?.[1]
  const languages = (type: string) => streams.filter((stream) => stream.type === type && stream.language).map((stream) => stream.language)
  const library = (
    <div className="grid gap-x-10 gap-y-8 lg:grid-cols-[minmax(0,1fr)_minmax(18rem,24rem)]">
      <div className="flex min-w-0 flex-col gap-6">
        {state === 'failed' && movie.error && (
          <Callout
            tone="danger"
            title="Download failed"
            action={canWrite && !choosing ? <Button variant="outline" size="sm" onClick={chooseRelease}>Choose another release</Button> : undefined}
          >
            {failureText(movie.error)}
          </Callout>
        )}
        <section className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-border bg-card p-4 sm:p-5">
          <div className="min-w-0">
            <h2 className="flex items-center gap-2 text-[17px] font-semibold">
              <StatusLabel state={present ? { label: 'In your library', tone: 'success' } : movieStatus(movie)} />
            </h2>
            <p className="figures mt-1 text-[13px] text-muted-foreground">
              {best
                ? [...fileTraits(best), formatBytes(best.size), `added ${formatAge(best.importedAt || movie.addedAt)}`].join(' · ')
                : activeStates.has(state)
                  ? 'Downloading. The file appears here once it is imported.'
                  : state === 'paused'
                    ? 'Download paused. Resume it to continue.'
                    : state === 'searching'
                      ? 'Searching indexers for a release.'
                      : `No file yet. ${movie.lastSearchAt ? `Last searched ${formatAge(movie.lastSearchAt)}.` : 'Never searched.'}`}
            </p>
          </div>
          {canWrite && (
            <Button variant={choosing ? 'ghost' : 'outline'} onClick={() => setChoosing(!choosing)} aria-expanded={choosing}>
              {choosing ? 'Hide releases' : releaseLabel}
            </Button>
          )}
        </section>

        {/* A new file changes every release decision, so the list searches again after an import. */}
        {choosing && canWrite && <MovieReleases key={best?.path ?? ''} movie={movie} onGrabbed={onGrabbed} />}

        {files.length > 0 && (
          <section className="flex flex-col gap-3">
            <SectionHeader title={files.length > 1 ? 'Files' : 'File'} />
            {files.map((file) => (
              <div key={`${file.rootId}-${file.path}`} className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="font-medium">{file === best ? 'Main copy' : file.quality || 'Copy'}</p>
                  {fileTraits(file).map((trait) => <Badge key={trait} variant="outline">{trait}</Badge>)}
                  {file.missing && <Badge variant="destructive">Not found on disk</Badge>}
                  <div className="ml-auto flex items-center gap-1">
                    {!file.missing && (
                      <Button asChild variant="ghost" size="sm">
                        <a href={moviesApi.fileUrl(movie.id, file.path)} download>
                          <DownloadIcon data-icon="inline-start" />
                          Save to device
                        </a>
                      </Button>
                    )}
                    {canWrite && (
                      <ConfirmDialog
                        trigger={
                          <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive">
                            <Trash2Icon data-icon="inline-start" />
                            Delete file
                          </Button>
                        }
                        title="Permanently delete this file?"
                        description={`${fileName(file.path)} (${formatBytes(file.size)}) and its subtitles are erased from disk. This cannot be undone. ${title} stays in your library but is no longer monitored, so it is not downloaded again on its own. ${torrentCopyNote}`}
                        confirmLabel="Delete file"
                        onConfirm={async () => {
                          onMerge(await moviesApi.deleteFile(movie.id, file))
                          toast(`Deleted ${fileName(file.path)}`)
                        }}
                      />
                    )}
                  </div>
                </div>
                <dl className="grid grid-cols-3 gap-2 text-[13px]">
                  {[
                    ['Quality', file.quality || 'Unknown'],
                    ['Size', formatBytes(file.size)],
                    ['Added', formatDate(file.importedAt || null)],
                  ].map(([label, value]) => (
                    <div key={label} className="min-w-0 rounded-lg bg-foreground/[0.04] px-3 py-2">
                      <dt className="text-xs text-muted-foreground">{label}</dt>
                      <dd className="figures truncate font-medium">{value}</dd>
                    </div>
                  ))}
                </dl>
                {file === best && (
                  <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-[13px] text-muted-foreground empty:hidden">
                    <Languages label="Audio" values={languages('audio')} />
                  </div>
                )}
                <p className="flex items-start gap-2 border-t border-border pt-3 font-mono text-xs [overflow-wrap:anywhere] text-muted-foreground">
                  <FileIcon aria-hidden="true" className="mt-px size-3.5 shrink-0" />
                  {file.path}
                </p>
              </div>
            ))}
          </section>
        )}

        {present && canReadSubtitles && (
          <section className="flex flex-col gap-3">
            <SectionHeader
              title="Subtitles"
              action={
                <Button variant="outline" size="sm" onClick={() => setSubtitlesOpen(true)}>
                  <CaptionsIcon data-icon="inline-start" />
                  Manage subtitles
                </Button>
              }
            />
            {subtitles ? <SubtitleTracks detail={subtitles} streams={streams} /> : media.loading || media.stale ? <Skeleton className="h-10 w-full" /> : <p className="text-[13px] text-muted-foreground">Subtitles could not be loaded.</p>}
          </section>
        )}
      </div>

      <aside className="flex min-w-0 flex-col gap-8">
        <section className="flex flex-col gap-2">
          <SectionHeader title="History" />
          {history.error && !history.data ? (
            <ErrorNote onRetry={history.reload}>{history.error}</ErrorNote>
          ) : !history.data ? (
            <div role="status" aria-label="Loading history" className="space-y-3 py-2">
              <Skeleton className="h-3.5 w-3/5" />
              <Skeleton className="h-3 w-1/4" />
            </div>
          ) : history.data.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">Nothing has happened to this movie yet.</p>
          ) : (
            <ul className="divide-y divide-border">
              {history.data.slice(0, 20).map((entry) => (
                <li key={entry.id} className="py-2.5">
                  <p className="text-[13.5px] [overflow-wrap:anywhere]">{failedEvents.has(entry.type) ? failureText(entry.message.replace(/^(download|import) failed: /i, '')) : entry.message}</p>
                  <p className="mt-0.5 text-[12.5px] text-muted-foreground">
                    <span className={failedEvents.has(entry.type) ? 'text-destructive' : undefined}>{eventLabel(entry.type)}</span>
                    {' · '}
                    <time dateTime={entry.createdAt} title={formatDateTime(entry.createdAt)}>{formatAge(entry.createdAt)}</time>
                  </p>
                </li>
              ))}
            </ul>
          )}
        </section>

        {canWrite && (
          <section className="flex flex-col gap-4">
            <SectionHeader title="Settings" />
            <div className="flex flex-col gap-5 rounded-xl border border-border bg-card p-4">
              <Switch label="Monitored" description="List it in Wanted until it has a file." checked={movie.monitored} disabled={saving} onChange={(monitored) => void save({ monitored }, monitored ? `Monitoring ${title}` : `Stopped monitoring ${title}`)} />
              <Switch label="Keep up to date" description="Search in the background and download the best release, then upgrades up to the profile cutoff." checked={movie.monitored && movie.autoDownload} disabled={saving || !movie.monitored} onChange={(autoDownload) => void save({ autoDownload }, autoDownload ? 'Keeping it up to date' : 'Automatic downloads off')} />
              {canReadSettings && (
                <Field label="Quality" htmlFor="movie-profile">
                  <ProfileSelect id="movie-profile" value={movie.profileId} profiles={profiles} onChange={(profileId) => void save({ profileId }, 'Quality profile updated')} />
                </Field>
              )}
              {canReadSettings && (
                <Field label="Subtitles" htmlFor="movie-subtitles">
                  <SubtitleProfileSelect id="movie-subtitles" value={movie.subtitleProfileId} profiles={subtitleProfiles} onChange={(subtitleProfileId) => void save({ subtitleProfileId }, 'Subtitle languages updated')} />
                </Field>
              )}
              {canReadSettings && (
                <Field label="Root folder" htmlFor="movie-root">
                  <RootSelect id="movie-root" value={movie.rootId} roots={roots} onChange={(rootId) => void save({ rootId }, 'Root folder updated')} />
                </Field>
              )}
              <Field label="Tags" htmlFor="movie-tags" hint="Comma separated; saved when you leave the field.">
                <Input
                  id="movie-tags"
                  key={strings(movie.tags).join(',')}
                  defaultValue={strings(movie.tags).join(', ')}
                  placeholder="4k, kids"
                  onKeyDown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
                  onBlur={(event) => {
                    const tags = splitList(event.target.value)
                    if (tags.join(',') !== strings(movie.tags).join(',')) void save({ tags }, 'Tags updated')
                  }}
                />
              </Field>
              <Field label="Collection" htmlFor="movie-collection">
                <Input
                  id="movie-collection"
                  key={movie.collection}
                  defaultValue={movie.collection}
                  placeholder="The Matrix Collection"
                  onKeyDown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
                  onBlur={(event) => event.target.value.trim() !== movie.collection && void save({ collection: event.target.value.trim() }, 'Collection updated')}
                />
              </Field>
              <div className="flex flex-wrap gap-2 border-t border-border pt-4">
                <Button variant="outline" size="sm" busy={refreshing} onClick={() => void refresh()}>
                  <RefreshCwIcon data-icon="inline-start" />
                  Refresh metadata
                </Button>
                {present && (
                  <Button variant="outline" size="sm" disabled={renaming !== null} onClick={() => void runRename(true)} busy={renaming === 'preview'}>
                    Preview rename
                  </Button>
                )}
              </div>
              {rename &&
                (!rename.files?.length ? (
                  <p className="text-[13px] text-muted-foreground">File names already match the naming template.</p>
                ) : (
                  <div className="flex flex-col gap-2">
                    <ul className="divide-y divide-border font-mono text-xs">
                      {rename.files.map((item, index) => (
                        <li key={`${item.from}-${index}`} className="py-2 [overflow-wrap:anywhere]">
                          <span className="text-muted-foreground">{item.from}</span>
                          <span className="block text-foreground/90">→ {item.to}</span>
                        </li>
                      ))}
                    </ul>
                    {!rename.applied && (
                      <Button size="sm" className="self-start" disabled={renaming !== null} onClick={() => void runRename(false)} busy={renaming === 'apply'}>
                        Rename {pluralize(rename.files.length, 'file')}
                      </Button>
                    )}
                  </div>
                ))}
            </div>
            <Button variant="destructive" className="justify-between" onClick={() => setRemoving(true)}>
              Remove from catalog
              <Trash2Icon data-icon="inline-end" />
            </Button>
          </section>
        )}
      </aside>
    </div>
  )

  return (
    <>
      <TitlePage kind="movie" id={movie.id} metadata={movie.metadata} section="Movies" primary={primary} request={present ? undefined : { allowed: true }} menu={menu} library={library} tab={tab} onTab={setTab} onBack={onClose} />
      <TitleSubtitleDialog target={subtitlesOpen ? { kind: 'movie', id: movie.id, mode: 'detail' } : null} onClose={() => setSubtitlesOpen(false)} onChanged={media.reload} />
      <ConfirmDialog
        open={removing}
        onOpenChange={(open) => {
          setRemoving(open)
          setDeleteFiles(false)
        }}
        title={`Remove ${title}?`}
        description={
          <>
            It leaves the catalog, stops being monitored, and its unfinished downloads are cancelled.
            {files.length > 0 && <DeleteFilesOption checked={deleteFiles} onChange={setDeleteFiles} />}
          </>
        }
        confirmLabel={deleteFiles ? 'Remove and delete' : 'Remove'}
        onConfirm={async () => {
          await onRemove(movie.id, deleteFiles)
          toast(`Removed ${title}`)
          onClose()
        }}
      />
    </>
  )
}

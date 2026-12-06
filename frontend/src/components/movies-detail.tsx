import { Fragment, useState } from 'react'
import type { ReactNode } from 'react'
import { CaptionsIcon, DownloadIcon, RefreshCwIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogClose, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Callout, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Rating } from '@/components/ui/media'
import { MetaRow } from '@/components/ui/page'
import { Poster, thumbnailSrc } from '@/components/ui/poster'
import { Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { StatusLabel } from '@/components/ui/status'
import { toast } from '@/components/ui/toast'
import { failureText } from '@/components/torrents-shared'
import { activeStates, bestFile, formatDate, formatDateTime, movieState, movieStatus, pluralize, profileName, ratingValue, releasedTimestamp, runtimeText, splitList, startOfToday, strings, titleOf, useLoad } from '@/components/movies-model'
import { MovieReleases } from '@/components/movies-releases'
import { OpenInJellyfin } from '@/components/open-in-jellyfin'
import { MovieDialog, ProfileSelect, RootSelect } from '@/components/movies-shared'
import { api, errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { moviesApi, type Movie, type MovieProfile, type RenameResult, type RootFolder } from '@/lib/movies-api'

export type DetailTab = 'overview' | 'releases' | 'history' | 'settings'

const formOf = (movie: Movie) => ({
  monitored: movie.monitored,
  autoDownload: movie.autoDownload,
  profileId: movie.profileId,
  rootId: movie.rootId,
  tags: strings(movie.tags).join(', '),
  collection: movie.collection,
})

const failedEvents = new Set(['download-failed', 'import-failed'])

function eventLabel(type: string) {
  const label = (type || 'event').replace(/[-_]/g, ' ')
  return label.charAt(0).toUpperCase() + label.slice(1)
}

// Artwork-led header that scrolls away with the content; facts wrap with the separator kept on the line it follows.
function MovieHero({ movie, facts, actions }: { movie: Movie; facts: ReactNode[]; actions: ReactNode[] }) {
  const { poster, plot } = movie.metadata
  const title = titleOf(movie)
  return (
    <header className="relative isolate overflow-hidden">
      {poster && (
        <div aria-hidden="true" className="absolute inset-0 -z-10">
          <img src={thumbnailSrc(poster, 48) ?? undefined} alt="" className="size-full scale-110 object-cover object-[50%_25%] opacity-40 blur-3xl" />
          <div className="absolute inset-0 bg-popover/80" />
        </div>
      )}
      <div className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-4 gap-y-4 px-5 pt-5 pb-6 sm:grid-cols-[10rem_minmax(0,1fr)] sm:grid-rows-[auto_1fr] sm:gap-x-6 sm:px-6 sm:pt-6">
        <Poster src={poster} title={title} kind="movie" eager width={160} className="aspect-[2/3] self-start rounded-lg ring-1 ring-foreground/10 sm:row-span-2" />
        <div className="min-w-0 self-end pr-10 sm:self-start">
          {movie.collection && <p className="eyebrow mb-1">{movie.collection}</p>}
          <DialogTitle className="font-display text-[24px] leading-tight sm:text-[34px]">{title}</DialogTitle>
          <p className="mt-2 text-[13px] leading-relaxed text-muted-foreground">
            {facts.map((fact, index) => (
              <Fragment key={index}>
                {index > 0 && ' '}
                <span className="whitespace-nowrap">
                  {fact}
                  {index < facts.length - 1 && <span aria-hidden="true" className="text-faint-foreground">{'\u00a0·'}</span>}
                </span>
              </Fragment>
            ))}
          </p>
        </div>
        {(plot || actions.length > 0) && (
          <div className="col-span-2 min-w-0 sm:col-span-1 sm:col-start-2">
            {plot ? <DialogDescription className="line-clamp-4 max-w-2xl text-[13.5px] leading-relaxed text-foreground/80 sm:line-clamp-3">{plot}</DialogDescription> : <DialogDescription className="sr-only">{title}</DialogDescription>}
            {actions.length > 0 && <div className="mt-4 flex flex-wrap items-center gap-2 empty:hidden">{actions}</div>}
          </div>
        )}
        {!plot && actions.length === 0 && <DialogDescription className="sr-only">{title}</DialogDescription>}
      </div>
    </header>
  )
}

export function MovieDetail({
  movie,
  open,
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
  open: boolean
  profiles: MovieProfile[]
  roots: RootFolder[]
  initialTab: DetailTab
  onClose: () => void
  onSave: (movie: Movie) => Promise<Movie>
  onRemove: (id: string) => Promise<void>
  onMerge: (movie: Movie) => void
  onGrabbed: (id: string) => void
}) {
  const { can } = useAuth()
  const canWrite = can('library.write')
  const canReadSettings = can('settings.read')
  const [tab, setTab] = useState<DetailTab>(canWrite || initialTab !== 'releases' ? initialTab : 'overview')
  const [visited, setVisited] = useState(() => new Set([tab]))
  const [form, setForm] = useState(() => formOf(movie))
  const [saving, setSaving] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [renaming, setRenaming] = useState<'preview' | 'apply' | null>(null)
  const [rename, setRename] = useState<RenameResult | null>(null)
  const [confirmClose, setConfirmClose] = useState(false)
  const [queueAction, setQueueAction] = useState(false)
  const history = useLoad((signal) => moviesApi.history(movie.id, signal), `${movie.id}:${movie.updatedAt}:${movie.status}`)

  const state = movieState(movie)
  const metadata = movie.metadata
  const title = titleOf(movie)
  const files = movie.files ?? []
  const present = files.some((file) => !file.missing)
  const rating = ratingValue(movie)
  const dirty = JSON.stringify(form) !== JSON.stringify(formOf(movie))

  // Escape or X on the discard prompt means keep editing.
  const requestClose = () => (confirmClose ? setConfirmClose(false) : dirty ? setConfirmClose(true) : onClose())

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

  const show = (next: DetailTab) => {
    setTab(next)
    setVisited((previous) => new Set(previous).add(next))
  }

  const save = async () => {
    setSaving(true)
    try {
      const saved = await onSave({ ...movie, ...form, tags: splitList(form.tags), collection: form.collection.trim() })
      setForm(formOf(saved))
      toast('Movie settings saved', { tone: 'success' })
    } catch (cause) {
      toast(`Could not save. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  // Unsaved settings own the switch, so the shortcut is offered only while the form is clean.
  const toggleMonitored = async () => {
    setSaving(true)
    const starting = form
    try {
      const [saved] = await moviesApi.bulkEdit({ ids: [movie.id], monitored: !movie.monitored })
      onMerge(saved)
      // Edits made during the request win only for the fields they touched; the rest follows the server.
      const fresh = formOf(saved)
      setForm((draft) => {
        const merged = { ...fresh }
        for (const key of Object.keys(fresh) as (keyof typeof fresh)[]) {
          if (draft[key] !== starting[key]) Object.assign(merged, { [key]: draft[key] })
        }
        return merged
      })
      toast(saved.monitored ? `Monitoring ${title}` : `Stopped monitoring ${title}`, { tone: 'success' })
    } catch (cause) {
      toast(`Could not change monitoring. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSaving(false)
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
        toast(result.applied ? `Renamed ${pluralize(result.files.length, 'file')}` : 'Nothing needed renaming', { tone: 'success' })
      }
    } catch (cause) {
      toast(`Could not rename. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setRenaming(null)
    }
  }

  const tabs: TabItem<DetailTab>[] = [
    { id: 'overview', label: 'Overview' },
    ...(canWrite ? [{ id: 'releases' as const, label: 'Releases' }] : []),
    { id: 'history', label: 'History', count: history.data?.length },
    ...(canWrite ? [{ id: 'settings' as const, label: 'Settings' }] : []),
  ]
  const panel = (id: DetailTab) => tabPanelProps('movie-detail', id, tab === id)
  // A paused download still holds the movie, and an unmonitored movie with a file needs nothing.
  const wantsRelease = (['missing', 'failed', 'upgrade'].includes(state) || (state === 'unmonitored' && !present)) && tab !== 'releases'
  const queued = (activeStates.has(state) || state === 'paused' || state === 'failed') && !!movie.jobId
  const queueLink = movie.jobProtocol === 'torrent' ? '#torrents' : '#usenet'
  const facts = [
    metadata.year > 0 && <span className="figures">{metadata.year}</span>,
    runtimeText(movie),
    metadata.certification,
    rating !== null && <Rating value={rating} />,
    state !== 'downloaded' && <StatusLabel state={movieStatus(movie)} />,
  ].filter(Boolean)
  const actions = [
    (state === 'paused' || state === 'failed') && queued && can('downloads.write') && (
      <Button key="resume" busy={queueAction} onClick={() => void runQueueAction(state === 'paused' ? 'resume' : 'retry')}>
        {state === 'paused' ? 'Resume download' : 'Retry download'}
      </Button>
    ),
    canWrite && wantsRelease && <Button key="release" variant={state === 'failed' && queued ? 'outline' : undefined} onClick={() => show('releases')}>{state === 'upgrade' ? 'Find an upgrade' : state === 'failed' ? 'Choose another release' : 'Choose release'}</Button>,
    queued && state !== 'failed' && can('downloads.read') && (
      <Button key="queue" asChild variant={state === 'paused' ? 'outline' : undefined}>
        <a href={queueLink}>View in queue</a>
      </Button>
    ),
    present && can('subtitles.read') && (
      <Button key="subtitles" asChild variant="outline">
        <a
          href={`#subtitles?kind=movie&id=${encodeURIComponent(movie.id)}`}
          onClick={(event) => {
            if (!dirty) return onClose()
            event.preventDefault()
            setConfirmClose(true)
          }}
        >
          <CaptionsIcon data-icon="inline-start" />
          Subtitles
        </a>
      </Button>
    ),
    <OpenInJellyfin key="jellyfin" kind="movie" id={movie.id} />,
  ].filter(Boolean)

  return (
    <MovieDialog
      open={open}
      title={title}
      variant="sheet"
      size="lg"
      onClose={requestClose}
      // The close button floats over the sheet so it stays reachable after the hero scrolls away.
      header={
        <DialogClose asChild>
          <Button variant="ghost" size="icon" aria-label="Close" className="absolute top-2.5 right-3 z-20 rounded-full bg-black/45 text-foreground hover:bg-black/65 max-sm:top-0.5 max-sm:right-2 max-sm:size-11">
            <XIcon />
          </Button>
        </DialogClose>
      }
      footer={
        confirmClose ? (
          <>
            <p role="alert" className="mr-auto text-[13px] font-medium">Discard your changes?</p>
            <Button variant="ghost" autoFocus onClick={() => setConfirmClose(false)}>Keep editing</Button>
            <Button variant="destructive" onClick={onClose}>Discard</Button>
          </>
        ) : tab === 'settings' && dirty ? (
          <>
            <p role="status" className="mr-auto flex items-center gap-2 text-[13px] text-muted-foreground">
              <span aria-hidden="true" className="size-1.5 rounded-full bg-signal" />
              Unsaved changes
            </p>
            <Button variant="ghost" disabled={saving} onClick={() => setForm(formOf(movie))}>Discard</Button>
            <Button onClick={() => void save()} busy={saving}>
              Save
            </Button>
          </>
        ) : undefined
      }
      bodyClassName="p-0"
    >
      <MovieHero movie={movie} facts={facts} actions={actions} />
      <div className="sticky top-0 z-10 border-y border-border bg-popover px-5 pr-16 sm:px-6">
        <Tabs label="Movie sections" idBase="movie-detail" items={tabs} value={tab} onChange={show} className="border-b-0" />
      </div>
      <div className="px-5 pt-5 pb-8 sm:px-6">

        <div {...panel('overview')} className="space-y-8">
          {state === 'failed' && movie.error && (
            <Callout tone="danger" title="Download failed">
              {failureText(movie.error)}
            </Callout>
          )}
          {(files.length > 0 || state !== 'soon') && (
            <section>
              <h3 className="mb-1 text-[14px] font-semibold">{files.length > 1 ? 'Files' : 'File'}</h3>
              {files.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">
                  {activeStates.has(state)
                    ? 'Downloading. The file appears here once it is imported.'
                    : state === 'paused'
                      ? 'Download paused. Resume it to continue; the file appears here once it is imported.'
                      : state === 'searching'
                      ? 'Searching indexers for a release.'
                      : `No file yet. ${movie.lastSearchAt ? `Last searched ${formatAge(movie.lastSearchAt)}.` : 'Never searched.'}`}
                </p>
              ) : (
                <ul className="divide-y divide-border">
                  {files.map((file) => (
                    <li key={`${file.rootId}-${file.path}`} className="flex items-start gap-3 py-2.5">
                      <div className="min-w-0 flex-1">
                        <p className="flex flex-wrap gap-x-2 text-[13.5px]">
                          <span className="font-medium">{file.quality || 'Unknown quality'}</span>
                          <span className="text-muted-foreground">{formatBytes(file.size)}</span>
                          {file.missing ? <span className="text-destructive">Not found on disk</span> : file.importedAt && <span className="text-muted-foreground">Imported {formatAge(file.importedAt)}</span>}
                        </p>
                        <p className="mt-0.5 font-mono text-xs [overflow-wrap:anywhere] text-muted-foreground">{file.path}</p>
                      </div>
                      {!file.missing && (
                        <Button asChild variant="ghost" size="icon-sm" title="Download file">
                          <a href={moviesApi.fileUrl(movie.id, file.path)} download aria-label={`Download ${file.path}`}>
                            <DownloadIcon />
                          </a>
                        </Button>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </section>
          )}

          <section>
            <h3 className="mb-1 text-[14px] font-semibold">Details</h3>
            <dl className="grid divide-y divide-border sm:grid-cols-2 sm:gap-x-10 sm:divide-y-0">
              <MetaRow label={(releasedTimestamp(movie) ?? 0) >= startOfToday() ? 'Releases' : 'Released'}>{formatDate(releasedTimestamp(movie))}</MetaRow>
              {strings(metadata.genres).length > 0 && <MetaRow label="Genres">{strings(metadata.genres).join(', ')}</MetaRow>}
              {strings(metadata.directors).length > 0 && <MetaRow label="Director">{strings(metadata.directors).join(', ')}</MetaRow>}
              {strings(metadata.cast).length > 0 && <MetaRow label="Cast">{strings(metadata.cast).join(', ')}</MetaRow>}
              {strings(metadata.languages).length > 0 && <MetaRow label="Language">{strings(metadata.languages).join(', ')}</MetaRow>}
              {strings(metadata.countries).length > 0 && <MetaRow label="Country">{strings(metadata.countries).join(', ')}</MetaRow>}
              {metadata.imdbId && (
                <MetaRow label="IMDb">
                  <a href={`https://www.imdb.com/title/${encodeURIComponent(metadata.imdbId)}/`} target="_blank" rel="noreferrer" className="rounded-sm underline decoration-foreground/25 underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring">
                    {metadata.imdbId}
                  </a>
                  {metadata.votes > 0 && <span className="figures text-muted-foreground"> · {metadata.votes.toLocaleString()} votes</span>}
                </MetaRow>
              )}
              <MetaRow label="Monitoring">
                {movie.monitored ? 'Monitored' : 'Unmonitored'}
                {canWrite && !dirty && (
                  <Button variant="link" size="sm" className="ml-2 h-auto p-0 align-baseline" disabled={saving} onClick={() => void toggleMonitored()}>
                    {movie.monitored ? 'Stop monitoring' : 'Monitor'}
                  </Button>
                )}
              </MetaRow>
              {canReadSettings && <MetaRow label="Profile">{profileName(profiles, movie.profileId)}</MetaRow>}
              {canReadSettings && (
                <MetaRow label="Folder">
                  <span className="block truncate" title={roots.find((root) => root.id === movie.rootId)?.path}>{roots.find((root) => root.id === movie.rootId)?.path || 'Default'}</span>
                </MetaRow>
              )}
              {strings(movie.tags).length > 0 && <MetaRow label="Tags">{strings(movie.tags).join(', ')}</MetaRow>}
              <MetaRow label="Added">{formatDate(Date.parse(movie.addedAt) || null)}</MetaRow>
            </dl>
          </section>
        </div>

        {visited.has('releases') && canWrite && (
          <div {...panel('releases')}>
            {/* A new file changes every release decision, so the list searches again after an import. */}
            <MovieReleases key={bestFile(movie)?.path ?? ''} movie={movie} onGrabbed={onGrabbed} />
          </div>
        )}

        <div {...panel('history')}>
          {history.error && !history.data ? (
            <ErrorNote onRetry={history.reload}>{history.error}</ErrorNote>
          ) : !history.data ? (
            <div role="status" aria-label="Loading history" className="divide-y divide-border">
              {[0, 1, 2].map((item) => (
                <div key={item} className="space-y-2 py-3">
                  <Skeleton className="h-3.5 w-3/5" />
                  <Skeleton className="h-3 w-1/4" />
                </div>
              ))}
            </div>
          ) : history.data.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">Nothing has happened to this movie yet.</p>
          ) : (
            <ul className="divide-y divide-border">
              {history.data.map((entry) => (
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
        </div>

        {canWrite && (
          <div {...panel('settings')}>
            <form
              className="space-y-8"
              onSubmit={(event) => {
                event.preventDefault()
                if (dirty && !saving) void save()
              }}
            >
              <FieldGroup>
                <Switch id="detail-monitored" label="Monitored" description="List it in Wanted until it has a file." checked={form.monitored} onChange={(monitored) => setForm({ ...form, monitored })} />
                <Switch id="detail-auto" label="Download automatically" description="Search in the background and download the best release, then upgrades up to the profile cutoff." checked={form.monitored && form.autoDownload} disabled={!form.monitored} onChange={(autoDownload) => setForm({ ...form, autoDownload })} />
                <div className="grid gap-4 sm:grid-cols-2">
                  {canReadSettings && (
                    <Field label="Quality profile" htmlFor="detail-profile">
                      <ProfileSelect id="detail-profile" value={form.profileId} profiles={profiles} onChange={(profileId) => setForm({ ...form, profileId })} />
                    </Field>
                  )}
                  {canReadSettings && (
                    <Field label="Root folder" htmlFor="detail-root">
                      <RootSelect id="detail-root" value={form.rootId} roots={roots} onChange={(rootId) => setForm({ ...form, rootId })} />
                    </Field>
                  )}
                  <Field label="Tags" htmlFor="detail-tags" hint="Comma separated.">
                    <Input id="detail-tags" value={form.tags} placeholder="4k, kids" onChange={(event) => setForm({ ...form, tags: event.target.value })} />
                  </Field>
                  <Field label="Collection" htmlFor="detail-collection">
                    <Input id="detail-collection" value={form.collection} placeholder="The Matrix Collection" onChange={(event) => setForm({ ...form, collection: event.target.value })} />
                  </Field>
                </div>
                <button type="submit" hidden />
              </FieldGroup>

              {present && (
                <FieldGroup title="File names">
                  <div className="flex flex-wrap items-center gap-2">
                    <Button type="button" variant="outline" size="sm" disabled={renaming !== null} onClick={() => void runRename(true)} busy={renaming === 'preview'}>
                      Preview rename
                    </Button>
                    {rename && !rename.applied && rename.files.length > 0 && (
                      <Button type="button" size="sm" disabled={renaming !== null} onClick={() => void runRename(false)} busy={renaming === 'apply'}>
                        Rename {pluralize(rename.files.length, 'file')}
                      </Button>
                    )}
                  </div>
                  {rename && (rename.files.length === 0 ? (
                    <p className="text-[13px] text-muted-foreground">File names already match the naming template.</p>
                  ) : (
                    <ul className="divide-y divide-border font-mono text-xs">
                      {rename.files.map((item, index) => (
                        <li key={`${item.from}-${index}`} className="py-2 [overflow-wrap:anywhere]">
                          <span className="text-muted-foreground">{item.from}</span>
                          <span className="block text-foreground/90">→ {item.to}</span>
                        </li>
                      ))}
                    </ul>
                  ))}
                </FieldGroup>
              )}

              <FieldGroup title="Metadata">
                <div>
                  <Button type="button" variant="outline" size="sm" disabled={refreshing} onClick={() => void refresh()}>
                    {refreshing ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
                    Refresh metadata
                  </Button>
                </div>
              </FieldGroup>

              <FieldGroup title="Remove from catalog" description="Files on disk and running downloads are left alone.">
                <div>
                  <ConfirmDialog
                    title={`Remove ${title}?`}
                    description="It leaves the catalog and stops being monitored. Files on disk and running downloads are left alone."
                    confirmLabel="Remove"
                    onConfirm={async () => {
                      await onRemove(movie.id)
                      toast(`Removed ${title}`)
                      onClose()
                    }}
                    trigger={<Button type="button" variant="destructive" size="sm">Remove from catalog</Button>}
                  />
                </div>
              </FieldGroup>
            </form>
          </div>
        )}
      </div>
    </MovieDialog>
  )
}

import { useState } from 'react'
import { CaptionsIcon, DownloadIcon, RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Callout, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field, FieldGroup } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MediaHero, Rating } from '@/components/ui/media'
import { MetaRow } from '@/components/ui/page'
import { Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { activeStates, formatDate, formatDateTime, movieState, pluralize, profileName, ratingValue, releasedTimestamp, runtimeText, splitList, strings, titleOf, useLoad } from '@/components/movies-model'
import { MovieReleases } from '@/components/movies-releases'
import { MovieDialog, MovieStatus, ProfileSelect, RootSelect } from '@/components/movies-shared'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { formatAge, formatBytes } from '@/lib/format'
import { moviesApi, type Movie, type MovieProfile, type RenameResult, type RootFolder } from '@/lib/movies-api'

export type DetailTab = 'overview' | 'releases' | 'history' | 'settings'

const formOf = (movie: Movie) => ({
  monitored: movie.monitored,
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
  const history = useLoad((signal) => moviesApi.history(movie.id, signal), `${movie.id}:${movie.updatedAt}:${movie.status}`)

  const state = movieState(movie)
  const metadata = movie.metadata
  const title = titleOf(movie)
  const files = movie.files ?? []
  const present = files.some((file) => !file.missing)
  const rating = ratingValue(movie)
  const dirty = JSON.stringify(form) !== JSON.stringify(formOf(movie))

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
  const wantsRelease = ['missing', 'failed', 'paused', 'upgrade', 'unmonitored'].includes(state)

  return (
    <MovieDialog
      open={open}
      title={title}
      variant="sheet"
      size="lg"
      onClose={onClose}
      header={
        <MediaHero
          title={title}
          poster={metadata.poster}
          kind="movie"
          eyebrow={movie.collection || undefined}
          meta={
            <>
              {metadata.year > 0 && <span className="figures">{metadata.year}</span>}
              {runtimeText(movie) && <span>{runtimeText(movie)}</span>}
              {metadata.certification && <span>{metadata.certification}</span>}
              {rating !== null && <Rating value={rating} />}
              {state !== 'downloaded' && <MovieStatus movie={movie} />}
            </>
          }
          actions={
            <>
              {canWrite && wantsRelease && <Button onClick={() => show('releases')}>{state === 'upgrade' ? 'Find an upgrade' : state === 'failed' ? 'Choose another release' : 'Choose release'}</Button>}
              {activeStates.has(state) && can('downloads.read') && (
                <Button asChild variant="outline">
                  <a href="#usenet">View in queue</a>
                </Button>
              )}
              {present && can('subtitles.read') && (
                <Button asChild variant="outline">
                  <a href={`#subtitles?kind=movie&id=${encodeURIComponent(movie.id)}`} onClick={onClose}>
                    <CaptionsIcon data-icon="inline-start" />
                    Subtitles
                  </a>
                </Button>
              )}
              {canWrite && (
                <Button variant="ghost" disabled={refreshing} onClick={() => void refresh()} title="Refresh metadata" aria-label="Refresh metadata" className="max-sm:px-2.5">
                  {refreshing ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
                  <span className="max-sm:hidden">Refresh</span>
                </Button>
              )}
            </>
          }
        >
          {metadata.plot || undefined}
        </MediaHero>
      }
      footer={
        tab === 'settings' && dirty ? (
          <>
            <p role="status" className="mr-auto flex items-center gap-2 text-[13px] text-muted-foreground">
              <span aria-hidden="true" className="size-1.5 rounded-full bg-signal" />
              Unsaved changes
            </p>
            <Button variant="ghost" disabled={saving} onClick={() => setForm(formOf(movie))}>Discard</Button>
            <Button disabled={saving} onClick={() => void save()}>
              {saving && <Spinner className="text-current" />}
              Save
            </Button>
          </>
        ) : undefined
      }
      bodyClassName="pt-1"
    >
      <Tabs label="Movie sections" idBase="movie-detail" items={tabs} value={tab} onChange={show} className="mb-5" />

      <div {...panel('overview')} className="space-y-8">
        {state === 'failed' && movie.error && (
          <Callout tone="danger" title="Download failed">
            {movie.error}
          </Callout>
        )}
        <section>
          <h3 className="mb-1 text-[14px] font-semibold">{files.length > 1 ? 'Files' : 'File'}</h3>
          {files.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">
              No file yet. {movie.lastSearchAt ? `Last searched ${formatAge(movie.lastSearchAt)}.` : 'Never searched.'}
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
                    <p className="mt-0.5 font-mono text-xs break-all text-muted-foreground">{file.path}</p>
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

        <section>
          <h3 className="mb-1 text-[14px] font-semibold">Details</h3>
          <dl className="grid divide-y divide-border sm:grid-cols-2 sm:gap-x-10 sm:divide-y-0">
            <MetaRow label="Released">{formatDate(releasedTimestamp(movie))}</MetaRow>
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
            <MetaRow label="Monitoring">{movie.monitored ? 'Monitored' : 'Unmonitored'}</MetaRow>
            {canReadSettings && <MetaRow label="Profile">{profileName(profiles, movie.profileId)}</MetaRow>}
            {canReadSettings && <MetaRow label="Folder">{roots.find((root) => root.id === movie.rootId)?.path || 'Default'}</MetaRow>}
            {strings(movie.tags).length > 0 && <MetaRow label="Tags">{strings(movie.tags).join(', ')}</MetaRow>}
            <MetaRow label="Added">{formatDate(Date.parse(movie.addedAt) || null)}</MetaRow>
          </dl>
        </section>
      </div>

      {visited.has('releases') && canWrite && (
        <div {...panel('releases')}>
          <MovieReleases movie={movie} onGrabbed={onGrabbed} />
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
                <p className="text-[13.5px] [overflow-wrap:anywhere]">{entry.message}</p>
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
              <Switch id="detail-monitored" label="Monitored" description="Search for releases and download the best one automatically." checked={form.monitored} onChange={(monitored) => setForm({ ...form, monitored })} />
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
                  <Button type="button" variant="outline" size="sm" disabled={renaming !== null} onClick={() => void runRename(true)}>
                    {renaming === 'preview' && <Spinner className="text-current" />}
                    Preview rename
                  </Button>
                  {rename && !rename.applied && rename.files.length > 0 && (
                    <Button type="button" size="sm" disabled={renaming !== null} onClick={() => void runRename(false)}>
                      {renaming === 'apply' && <Spinner className="text-current" />}
                      Rename {pluralize(rename.files.length, 'file')}
                    </Button>
                  )}
                </div>
                {rename && (rename.files.length === 0 ? (
                  <p className="text-[13px] text-muted-foreground">File names already match the naming template.</p>
                ) : (
                  <ul className="divide-y divide-border font-mono text-xs">
                    {rename.files.map((item, index) => (
                      <li key={`${item.from}-${index}`} className="py-2 break-all">
                        <span className="text-muted-foreground">{item.from}</span>
                        <span className="block text-foreground/90">→ {item.to}</span>
                      </li>
                    ))}
                  </ul>
                ))}
              </FieldGroup>
            )}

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
    </MovieDialog>
  )
}

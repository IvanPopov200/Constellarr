import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { NumberInput } from '@/components/ui/number-input'
import { toast } from '@/components/ui/toast'
import { pluralize, splitList, strings, useLoad } from '@/components/movies-model'
import { MovieDialog, ProfileSelect, RootSelect } from '@/components/movies-shared'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { moviesApi, type MovieProfile, type RootFolder, type Watchlist } from '@/lib/movies-api'

const blank: Watchlist = { id: '', name: '', url: '', imdbIds: [], monitor: true, autoDownload: false, profileId: '', rootId: '', intervalHours: 24, lastSyncAt: null, error: '' }

export function WatchlistsTab({ profiles, roots, canWrite, onCatalogChanged }: { profiles: MovieProfile[]; roots: RootFolder[]; canWrite: boolean; onCatalogChanged: () => void }) {
  const { data: lists, error, reload } = useLoad((signal) => moviesApi.watchlists(signal))
  const [editing, setEditing] = useState<Watchlist | null>(null)
  const [syncing, setSyncing] = useState('')

  const sync = async (list: Watchlist) => {
    setSyncing(list.id)
    try {
      const result = await moviesApi.syncWatchlist(list.id)
      toast(`${list.name || 'Watchlist'} synced, ${result.added === 0 ? 'nothing new' : `${pluralize(result.added, 'movie')} added`}`, { tone: 'success' })
      if (result.added > 0) onCatalogChanged()
    } catch (cause) {
      toast(`Could not sync ${list.name || 'the watchlist'}. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setSyncing('')
      reload()
    }
  }

  if (error && !lists) return <ErrorNote onRetry={reload}>Could not load watchlists. {error}</ErrorNote>
  if (!lists) return <SkeletonRows rows={3} label="Loading watchlists" />

  const create = canWrite && (
    <Button variant="outline" size="sm" onClick={() => setEditing(blank)}>
      New watchlist
    </Button>
  )

  return (
    <div className="space-y-4">
      {lists.length === 0 ? (
        <EmptyState compact title="No watchlists" description="Follow an IMDb list and its movies are added to the catalog as it changes." action={create} />
      ) : (
        <>
          <div className="flex min-h-9 items-center justify-between gap-3">
            <p className="figures text-[13px] text-muted-foreground">{pluralize(lists.length, 'watchlist')}</p>
            {create}
          </div>
          <List>
            {lists.map((list) => (
              <ListRow
                key={list.id}
                title={list.name || 'Untitled watchlist'}
                subtitle={
                  list.error ? (
                    <span className="text-destructive" title={list.error}>Last sync failed: {list.error}</span>
                  ) : (
                    [pluralize(strings(list.imdbIds).length, 'title'), list.url && 'IMDb list', `every ${list.intervalHours}h`, list.lastSyncAt ? `synced ${formatAge(list.lastSyncAt)}` : 'never synced', !list.monitor ? 'unmonitored' : list.autoDownload && 'downloads automatically'].filter(Boolean).join(' · ')
                  )
                }
                onClick={canWrite ? () => setEditing(list) : undefined}
                chevron={canWrite}
                trailing={
                  canWrite && (
                    <Button variant="ghost" size="sm" className="w-[84px]" disabled={syncing !== ''} onClick={() => void sync(list)} busy={syncing === list.id}>
                      {list.error ? 'Retry' : 'Sync'}
                    </Button>
                  )
                }
              />
            ))}
          </List>
        </>
      )}

      {editing && (
        <WatchlistDialog
          list={editing}
          profiles={profiles}
          roots={roots}
          onClose={() => setEditing(null)}
          onSaved={(message) => {
            setEditing(null)
            toast(message, { tone: 'success' })
            reload()
          }}
        />
      )}
    </div>
  )
}

function WatchlistDialog({ list, profiles, roots, onClose, onSaved }: { list: Watchlist; profiles: MovieProfile[]; roots: RootFolder[]; onClose: () => void; onSaved: (message: string) => void }) {
  const [draft, setDraft] = useState({ ...list, interval: list.intervalHours as number | null, ids: strings(list.imdbIds).join('\n') })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [tried, setTried] = useState(false)
  const ids = splitList(draft.ids)
  const invalid = ids.filter((id) => !/^tt\d+$/.test(id))
  const problems = { name: !draft.name.trim() && 'Give the watchlist a name.', ids: invalid.length > 0 && `${pluralize(invalid.length, 'entry', 'entries')} not an IMDb ID: ${invalid.slice(0, 3).join(', ')}${invalid.length > 3 ? '…' : ''}`, interval: !draft.interval && 'Sync at least every hour.' }

  const save = async () => {
    setTried(true)
    if (Object.values(problems).some(Boolean)) return
    setBusy(true)
    setError('')
    try {
      const saved = await moviesApi.saveWatchlist({ ...list, name: draft.name.trim(), url: draft.url.trim(), imdbIds: ids, monitor: draft.monitor, autoDownload: draft.monitor && draft.autoDownload, profileId: draft.profileId, rootId: draft.rootId, intervalHours: draft.interval ?? 24 })
      onSaved(`Saved ${saved.name}`)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <MovieDialog
      title={list.id ? list.name || 'Edit watchlist' : 'New watchlist'}
      onClose={onClose}
      footer={
        <>
          {list.id && (
            <ConfirmDialog
              title={`Delete ${list.name || 'this watchlist'}?`}
              description="Movies it already added stay in the catalog."
              confirmLabel="Delete"
              onConfirm={async () => {
                await moviesApi.deleteWatchlist(list.id)
                onSaved(`Deleted ${list.name || 'watchlist'}`)
              }}
              trigger={<Button variant="ghost" className="mr-auto text-destructive hover:text-destructive">Delete</Button>}
            />
          )}
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button onClick={() => void save()} busy={busy}>
            Save
          </Button>
        </>
      }
    >
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault()
          if (!busy) void save()
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Name" htmlFor="watchlist-name" error={tried && problems.name}>
            <Input id="watchlist-name" value={draft.name} placeholder="Awards shortlist" autoFocus onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          </Field>
          <Field label="IMDb list URL" htmlFor="watchlist-url" hint="Optional.">
            <Input id="watchlist-url" type="url" value={draft.url} placeholder="https://www.imdb.com/list/ls…" onChange={(event) => setDraft({ ...draft, url: event.target.value })} />
          </Field>
        </div>
        <Field label="IMDb IDs" htmlFor="watchlist-ids" hint={`${pluralize(ids.length, 'ID')}. One per line or comma separated.`} error={(tried || invalid.length > 0) && problems.ids}>
          <Textarea id="watchlist-ids" value={draft.ids} rows={4} spellCheck={false} placeholder={'tt0111161\ntt0068646'} className="font-mono text-xs" onChange={(event) => setDraft({ ...draft, ids: event.target.value })} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Quality profile" htmlFor="watchlist-profile">
            <ProfileSelect id="watchlist-profile" value={draft.profileId} profiles={profiles} onChange={(profileId) => setDraft({ ...draft, profileId })} />
          </Field>
          <Field label="Root folder" htmlFor="watchlist-root">
            <RootSelect id="watchlist-root" value={draft.rootId} roots={roots} onChange={(rootId) => setDraft({ ...draft, rootId })} />
          </Field>
          <Field label="Sync every" htmlFor="watchlist-interval" error={tried && problems.interval}>
            <NumberInput id="watchlist-interval" min={1} suffix="hours" value={draft.interval} onChange={(interval) => setDraft({ ...draft, interval })} />
          </Field>
        </div>
        <Switch id="watchlist-monitor" label="Monitor new movies" description="Movies this list adds wait in Wanted until you choose a release or turn on automatic downloads." checked={draft.monitor} onChange={(monitor) => setDraft({ ...draft, monitor })} />
        <Switch id="watchlist-auto" label="Download automatically" description="Constellarr searches for and downloads the best release for each new movie." checked={draft.monitor && draft.autoDownload} disabled={!draft.monitor} onChange={(autoDownload) => setDraft({ ...draft, autoDownload })} />
        {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
        <button type="submit" hidden />
      </form>
    </MovieDialog>
  )
}

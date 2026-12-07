import { useEffect, useState } from 'react'
import { PlusIcon, SearchIcon } from 'lucide-react'
import { cardState } from '@/components/explore-card'
import { readStored, writeStored } from '@/components/movies-model'
import { ProfileSelect, RootSelect } from '@/components/movies-shared'
import { libraryHref } from '@/components/requests-media'
import { TitlePage } from '@/components/title-page'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { discoveryApi, useLive, type ExploreCard, type Permissions } from '@/lib/discovery-api'
import { exploreTitleOf } from '@/lib/navigation'

const monitorChoices = {
  movie: [
    { value: 'monitored', label: 'Monitored', hint: 'Listed in Wanted. Add waits for you to choose a release; Add and search downloads the best one now and keeps it up to date.' },
    { value: 'off', label: 'Not monitored', hint: 'Not listed in Wanted, and nothing downloads until you choose a release.' },
  ],
  tv: [
    { value: 'all', label: 'All episodes', hint: 'Every episode is wanted and downloads automatically as releases appear.' },
    { value: 'future', label: 'Future episodes', hint: 'Only episodes that have not aired yet are wanted and download automatically.' },
    { value: 'none', label: 'No episodes', hint: 'Nothing downloads until you choose a release.' },
  ],
}

type AddOptions = { monitor: string; profileId: string; rootId: string }

// Hero actions for a title outside the library: adders add, requesters request, and requested titles show where their request stands.
function Acquire({ kind, title, card, permissions, onUpdated }: { kind: 'movie' | 'tv'; title: string; card: ExploreCard; permissions: Permissions; onUpdated: (card: ExploreCard) => void }) {
  const { can } = useAuth()
  const storageKey = `constellarr.explore.add.${kind}`
  const [options, setOptions] = useState<AddOptions>(() => readStored(storageKey, { monitor: monitorChoices[kind][0].value, profileId: '', rootId: '' }))
  const [choosing, setChoosing] = useState(false)
  const [busy, setBusy] = useState('')
  const settings = useLive(`add-options-${permissions.libraryWrite}`, (signal) => (permissions.libraryWrite ? discoveryApi.addOptions(signal) : Promise.resolve(null)))
  const profiles = settings.data?.profiles ?? []
  const roots = (kind === 'movie' ? settings.data?.movieRoots : settings.data?.tvRoots) ?? []
  // Stale choices from another session fall back to the server defaults instead of failing the add.
  const profileId = profiles.some((profile) => profile.id === options.profileId) ? options.profileId : ''
  const rootId = roots.some((root) => root.id === options.rootId) ? options.rootId : ''
  const choice = monitorChoices[kind].find((item) => item.value === options.monitor) ?? monitorChoices[kind][0]
  const monitored = choice.value !== 'off' && choice.value !== 'none'

  const change = (patch: Partial<AddOptions>) => {
    const next = { ...options, ...patch }
    setOptions(next)
    writeStored(storageKey, next)
  }

  const run = async (mode: 'add' | 'search' | 'pick' | 'request') => {
    setBusy(mode)
    try {
      if (mode === 'request') {
        onUpdated({ ...card, ...(await discoveryApi.exploreAcquire({ mediaType: kind, tmdbId: card.tmdbId, action: 'request' })) })
        toast(`Requested ${title}.`, { tone: 'success' })
        return
      }
      const added = await discoveryApi.exploreAcquire({
        mediaType: kind, tmdbId: card.tmdbId, action: 'add', search: mode === 'search' ? 'auto' : 'manual',
        monitored, monitorMode: kind === 'tv' ? choice.value : undefined, profileId, rootId,
      })
      const base = libraryHref(kind, added.libraryId ?? '') || (kind === 'movie' ? '#movies' : '#tv-shows')
      const href = mode === 'pick' && added.libraryId ? `${base}&releases=1` : base
      // Future episodes have nothing to search for yet; automation picks them up as they air.
      const searching = choice.value === 'future' ? `Added ${title}; Constellarr will search as new episodes air.` : `Added ${title}; Constellarr is searching for a release.`
      const message = mode === 'search' ? searching : mode === 'pick' ? `Added ${title}. Choose a release.` : `Added ${title}.`
      const here = exploreTitleOf(window.location.hash)
      // Someone who moved on while the add ran stays where they are and can open the title from the toast.
      if (here?.kind !== kind || here.tmdbId !== card.tmdbId) {
        onUpdated({ ...card, ...added })
        toast(message, { tone: 'success', action: { label: 'Open', run: () => (window.location.hash = href) } })
        return
      }
      toast(message, { tone: 'success' })
      // The library page takes over this history entry, so Back still returns to Explore.
      window.location.replace(href)
    } catch (cause) {
      toast(`${title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy('')
    }
  }

  const state = cardState(card)
  if (state) {
    return (
      <>
        <Badge variant={state.variant}>{state.label}</Badge>
        {card.requestId && can('requests.read') && <Button asChild variant="outline" className="rounded-full"><a href="#requests">View request</a></Button>}
      </>
    )
  }
  if (!card.imdbId) return <p className="text-[13px] text-foreground/75">TMDB does not list an IMDb ID for this title yet, so it cannot be added.</p>
  if (!permissions.libraryWrite) {
    return permissions.requestsWrite ? <Button busy={busy === 'request'} onClick={() => void run('request')}>Request</Button> : null
  }

  const summary = [choice.label, profiles.find((profile) => profile.id === profileId)?.name ?? 'Default profile', roots.find((root) => root.id === rootId)?.path ?? 'Default folder']
  return (
    <>
      <Button busy={busy === 'search'} disabled={busy !== '' || !monitored} onClick={() => void run('search')}>
        <PlusIcon data-icon="inline-start" />
        Add and search
      </Button>
      <Button variant="outline" busy={busy === 'add'} disabled={busy !== ''} onClick={() => void run('add')}>
        Add
      </Button>
      <Button variant="outline" busy={busy === 'pick'} disabled={busy !== ''} onClick={() => void run('pick')}>
        <SearchIcon data-icon="inline-start" />
        Interactive search
      </Button>
      <p className="flex basis-full flex-wrap items-center gap-x-2 text-[13px] text-foreground/75">
        <span className="min-w-0 [overflow-wrap:anywhere]">{summary.join(' · ')}</span>
        <Button variant="link" size="xs" className="h-auto px-0 text-foreground" onClick={() => setChoosing(true)}>
          Change<span className="sr-only"> add options</span>
        </Button>
      </p>
      <DialogShell
        open={choosing}
        onClose={() => setChoosing(false)}
        title="Add options"
        description="Used by Add, Add and search, and Interactive search, and remembered for the next title."
        size="sm"
        footer={<Button onClick={() => setChoosing(false)}>Done</Button>}
      >
        <div className="flex flex-col gap-4">
          <Field label="Monitor" htmlFor="explore-monitor" hint={choice.hint}>
            <Select id="explore-monitor" className="w-full" value={choice.value} onChange={(event) => change({ monitor: event.target.value })}>
              {monitorChoices[kind].map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
            </Select>
          </Field>
          {settings.data && (
            <>
              <Field label="Quality profile" htmlFor="explore-profile">
                <ProfileSelect id="explore-profile" value={profileId} profiles={profiles} onChange={(value) => change({ profileId: value })} />
              </Field>
              <Field label="Root folder" htmlFor="explore-root">
                <RootSelect id="explore-root" value={rootId} roots={roots} onChange={(value) => change({ rootId: value })} />
              </Field>
            </>
          )}
        </div>
      </DialogShell>
    </>
  )
}

// A TMDB title's page in Explore; one already in the library opens its library page instead.
// onUpdated passes changes to the card on to the Explore rows behind the page.
export function ExploreTitle({ kind, tmdbId, onUpdated }: { kind: 'movie' | 'tv'; tmdbId: number; onUpdated: (card: ExploreCard) => void }) {
  const live = useLive(`explore-title-${kind}-${tmdbId}`, (signal) => discoveryApi.exploreTitle(kind, tmdbId, signal))
  const view = live.data
  const libraryId = view?.card.libraryId

  useEffect(() => {
    window.scrollTo(0, 0)
  }, [])
  useEffect(() => {
    if (libraryId) window.location.replace(libraryHref(kind, libraryId))
  }, [kind, libraryId])

  if (live.error) {
    return (
      <EmptyState
        compact
        title="This title could not be loaded"
        description={live.error}
        action={
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" onClick={live.reload}>Try again</Button>
            <Button asChild variant="ghost"><a href="#explore">Back to Explore</a></Button>
          </div>
        }
      />
    )
  }
  if (!view || libraryId) {
    return (
      <div role="status" aria-busy="true">
        <span className="sr-only">Loading title</span>
        <Skeleton className="-mx-4 h-[min(78svh,560px)] sm:mx-0 sm:aspect-[16/8] sm:h-auto sm:max-h-[75svh] sm:rounded-2xl lg:aspect-[21/9]" />
      </div>
    )
  }

  return (
    <TitlePage
      kind={kind}
      metadata={view.metadata}
      loaded={view}
      section="Explore"
      onBack={() => (window.location.hash = '#explore')}
      primary={
        <Acquire
          kind={kind}
          title={view.metadata.title || view.card.title}
          card={view.card}
          permissions={view.permissions}
          onUpdated={(card) => {
            live.update((current) => ({ ...current, card }))
            onUpdated(card)
          }}
        />
      }
    />
  )
}

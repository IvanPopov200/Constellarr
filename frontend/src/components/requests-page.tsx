import { useMemo, useState } from 'react'
import { cn } from 'cn'
import { addButtons, addOutcome, seasonChoices, useAddChoices, type AddMode } from '@/components/add-controls'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { List } from '@/components/ui/list'
import { PageHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { Tabs } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { MediaKind, Thumb } from '@/components/requests-shared'
import { StatusLabel } from '@/components/ui/status'
import { RequestDetailDialog } from '@/components/requests-detail-dialog'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { useEvents } from '@/lib/events'
import {
  discoveryApi,
  displayName,
  mediaTypeLabel,
  relativeAge,
  requestState,
  seasonsLabel,
  useLive,
  type ApproveInput,
  type MediaRequest,
} from '@/lib/discovery-api'

type Filter = 'review' | 'progress' | 'available' | 'closed' | 'all'

const settled = new Set(['unmonitored', 'removed', 'cancelled'])

// Approved titles that nothing will download any more are closed, so In progress only holds live work.
function bucket(request: MediaRequest): Filter {
  if (request.status === 'pending' || request.status === 'approving') return 'review'
  if (request.status === 'available') return 'available'
  return request.status === 'approved' && !settled.has(request.delivery.phase) ? 'progress' : 'closed'
}

const noPermissions = { approve: false, requestsWrite: false, libraryWrite: false }

export function RequestsPage() {
  const { user, can } = useAuth()
  const currentUserId = user?.id ?? null
  // Polling keeps approvals and delivery progress live without a refresh button.
  const { data, error, loading, reload, update } = useLive('requests', discoveryApi.listRequests, 5000)
  const [filter, setFilter] = useState<Filter | null>(null)
  const [typeFilter, setTypeFilter] = useState('')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const [declining, setDeclining] = useState<MediaRequest | null>(null)
  // The approval each request is running: approve, or the add mode.
  const [running, setRunning] = useState<Record<string, string>>({})

  const requests = useMemo(() => data?.requests ?? [], [data])
  // Any change to the request, such as someone else starting its approval, closes the form for good.
  const decliningRequest = requests.find((request) => request.id === declining?.id && request.updatedAt === declining.updatedAt && request.status === 'pending')
  useEvents((topic) => {
    if (topic === 'requests' || topic === 'resync') reload()
  })
  const types = data?.types ?? []
  const canApprove = Boolean(data?.canApprove)
  const permissions = data?.permissions ?? noPermissions
  const movieAdd = useAddChoices('movie', permissions.libraryWrite)
  const tvAdd = useAddChoices('tv', permissions.libraryWrite)
  const counts = useMemo(() => {
    const result: Record<Filter, number> = { review: 0, progress: 0, available: 0, closed: 0, all: requests.length }
    for (const request of requests) result[bucket(request)]++
    return result
  }, [requests])
  // Approvers land on their queue once the first list arrives; later changes never move the tab.
  if (filter === null && data) setFilter(canApprove && counts.review > 0 ? 'review' : 'all')
  const active = filter ?? 'all'

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase()
    // The server's newest-first order stands; a failed approval is marked on its row rather than moved.
    return requests.filter((request) => {
      if (active !== 'all' && bucket(request) !== active) return false
      if (typeFilter && request.mediaType !== typeFilter) return false
      if (!needle) return true
      return [request.title, request.userName, request.message, String(request.year)].some((value) => value.toLowerCase().includes(needle))
    })
  }, [requests, active, typeFilter, query])

  const addFor = (request: MediaRequest) => (request.mediaType !== 'tv' ? movieAdd : request.seasons?.length ? seasonChoices(tvAdd, request.seasons) : tvAdd)
  // Approves a request as an add from Explore would, with the remembered add choices; Interactive search opens the release list.
  async function approveAs(request: MediaRequest, mode: AddMode | 'approve', note?: string) {
    const add = addFor(request)
    // A retry sends nothing, so the stalled attempt resumes exactly as it was decided.
    const input: ApproveInput = request.status === 'approving' ? {} : mode === 'approve' ? { note } : { ...add.options, search: mode === 'search' ? 'auto' : 'manual', note }
    const approved = await discoveryApi.approveRequest(request.id, input)
    update((list) => ({ ...list, requests: (list.requests ?? []).map((item) => (item.id === approved.id ? approved : item)) }))
    reload()
    const deferred = approved.deferredSeasons ?? []
    if (deferred.length) {
      const one = deferred.length === 1
      toast(`${seasonsLabel(deferred)} couldn't load yet; ${one ? "it's" : "they're"} monitored, search ${one ? 'it' : 'them'} later from the series page.`)
    }
    if (mode === 'approve' || request.mediaType === 'music') {
      toast(`Approved ${request.title}`, { tone: 'success' })
      return
    }
    // Interactive search for a season request opens the releases of its seasons.
    const outcome = addOutcome(request.mediaType, approved.libraryId, mode, add.choice, request.title, request.seasons ?? undefined)
    if (mode === 'pick' && approved.libraryId) window.location.assign(outcome.href)
    toast(outcome.message, { tone: 'success', action: mode === 'pick' ? undefined : { label: 'Open', run: () => window.location.assign(outcome.href) } })
  }

  async function run(request: MediaRequest, mode: AddMode | 'approve') {
    setRunning((current) => ({ ...current, [request.id]: mode }))
    try {
      await approveAs(request, mode)
    } catch (cause) {
      toast(`${request.title} was not approved: ${errorMessage(cause)}`, { tone: 'error' })
      reload()
    } finally {
      setRunning((current) => Object.fromEntries(Object.entries(current).filter(([id]) => id !== request.id)))
    }
  }

  const waiting = (type: string) => canApprove && permissions.libraryWrite && requests.some((request) => request.mediaType === type && request.status === 'pending')

  const empty = !loading && !error && requests.length === 0
  const filtersActive = active !== 'all' || typeFilter !== '' || query !== ''

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Requests" description="Titles people asked for from Explore and title pages. Adding one approves it with your add options." />

      {error && <ErrorNote onRetry={reload}>{error}</ErrorNote>}

      {empty && (
        <EmptyState
          title={types.length === 0 ? 'Requests need a metadata provider' : 'No requests yet'}
          description={
            types.length === 0
              ? 'Connect a movie and TV metadata provider or the music library, then requests can search titles.'
              : 'Requests made from Explore and title pages wait here for review.'
          }
          action={
            types.length === 0 &&
            can('settings.read') && (
              <Button asChild variant="outline">
                <a href="#connections">Open Connections</a>
              </Button>
            )
          }
        />
      )}

      {!empty && (
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:border-b sm:border-border">
            <Tabs
              label="Filter by status"
              value={active}
              onChange={setFilter}
              className="sm:border-b-0"
              items={[
                { id: 'review', label: canApprove ? 'Needs review' : 'Pending', count: counts.review, tone: canApprove ? 'warning' : 'default' },
                { id: 'progress', label: 'In progress', count: counts.progress },
                { id: 'available', label: 'Available', count: counts.available },
                { id: 'closed', label: 'Closed', count: counts.closed },
                { id: 'all', label: 'All', count: counts.all },
              ]}
            />
            <div className="flex items-center gap-2 pb-3 sm:pb-0">
              <SearchInput value={query} onValueChange={setQuery} placeholder="Search" aria-label="Search requests" className="min-w-0 flex-1 sm:w-56 sm:flex-none" />
              {types.length > 1 && (
                <Select value={typeFilter} onChange={(event) => setTypeFilter(event.target.value)} aria-label="Filter by media type" className="w-32 shrink-0">
                  <option value="">All media</option>
                  {types.map((type) => (
                    <option key={type} value={type}>
                      {mediaTypeLabel(type)}
                    </option>
                  ))}
                </Select>
              )}
            </div>
          </div>

          {(waiting('movie') || waiting('tv')) && (
            <div className="flex flex-col gap-1 text-[13px] text-muted-foreground">
              {waiting('movie') && <p className="flex flex-wrap items-center gap-x-2"><span className="font-medium text-foreground">Movies</span>{movieAdd.summary}</p>}
              {waiting('tv') && <p className="flex flex-wrap items-center gap-x-2"><span className="font-medium text-foreground">Series</span>{tvAdd.summary}</p>}
            </div>
          )}
          {loading && <RequestsSkeleton />}
          {!loading && filtered.length === 0 && (
            <EmptyState
              compact
              title={active === 'review' && !typeFilter && !query ? 'Nothing waiting for review' : 'No requests match'}
              action={filtersActive && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setFilter('all')
                    setTypeFilter('')
                    setQuery('')
                  }}
                >
                  Show all requests
                </Button>
              )}
            />
          )}
          {filtered.length > 0 && (
            <List>
              {filtered.map((request) => (
                <RequestRow
                  key={request.id}
                  request={request}
                  requester={displayName(request.userId, request.userName, currentUserId, 'Unknown user')}
                  canApprove={canApprove}
                  canAdd={permissions.libraryWrite}
                  running={running[request.id] ?? ''}
                  monitored={addFor(request).monitored}
                  quiet={(active === 'review' && request.status === 'pending') || (active === 'available' && request.status === 'available')}
                  onOpen={() => setSelected(request.id)}
                  onRun={(mode) => void run(request, mode)}
                  onDecline={() => setDeclining(request)}
                />
              ))}
            </List>
          )}
        </div>
      )}

      {selected && (
        <RequestDetailDialog
          id={selected}
          initial={requests.find((request) => request.id === selected)}
          canApprove={canApprove}
          permissions={permissions}
          add={(request) => addFor(request)}
          onApprove={approveAs}
          onClose={() => setSelected(null)}
          onChanged={reload}
        />
      )}
      {decliningRequest && (
        <DeclineDialog
          request={decliningRequest}
          onClose={() => setDeclining(null)}
          onDeclined={() => {
            setDeclining(null)
            reload()
          }}
          onFailed={reload}
        />
      )}
      {movieAdd.editor}
      {tvAdd.editor}
    </div>
  )
}

function RequestRow({ request, requester, canApprove, canAdd, running, monitored, quiet, onOpen, onRun, onDecline }: {
  request: MediaRequest
  requester: string
  canApprove: boolean
  canAdd: boolean
  running: string
  monitored: boolean
  quiet: boolean
  onOpen: () => void
  onRun: (mode: AddMode | 'approve') => void
  onDecline: () => void
}) {
  const state = running ? { label: 'Approving', tone: 'signal' as const, live: true } : requestState(request, canApprove)
  // The status is left out where the tab already says it, such as Needs review in the review queue.
  const status = !quiet && <StatusLabel state={state} className="pointer-events-none text-[12.5px] font-medium" />
  // Music has no add choices, a stalled approval resumes with the choices it started with, and only library writers can search.
  const plain = !canAdd || request.mediaType === 'music' || request.status === 'approving'
  const actions = canApprove && (request.status === 'pending' || request.status === 'approving') && (
    <div className="pointer-events-auto relative z-10 mt-2.5 flex flex-wrap gap-2">
      {plain ? (
        <Button variant="outline" size="sm" busy={running === 'approve'} disabled={running !== ''} onClick={() => onRun('approve')}>
          {request.status === 'approving' ? 'Retry approval' : 'Approve'}
        </Button>
      ) : (
        addButtons(running, monitored, onRun, 'sm')
      )}
      {request.status === 'pending' && (
        <Button variant="ghost" size="sm" disabled={running !== ''} onClick={onDecline}>
          Decline
        </Button>
      )}
    </div>
  )
  return (
    <li className="relative grid grid-cols-[2.5rem_minmax(0,1fr)] items-center sm:grid-cols-[2.5rem_minmax(0,1fr)_auto] gap-x-3.5 px-4 py-3 transition-colors duration-150 hover:bg-foreground/[0.035] active:bg-foreground/[0.06] max-sm:pr-3">
      <button
        type="button"
        onClick={onOpen}
        aria-label={`${request.title}, ${state.label}`}
        className="absolute inset-0 z-0 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      />
      <Thumb src={request.poster} title={request.title} kind={request.mediaType} className="pointer-events-none w-10 self-start rounded-[5px]" />
      <div className="pointer-events-none min-w-0">
        <p className="flex min-w-0 items-baseline gap-2">
          <span className="truncate text-[14px] font-medium">{request.title}</span>
          {request.year > 0 && <span className="figures shrink-0 text-[13px] text-faint-foreground">{request.year}</span>}
        </p>
        <p className="mt-0.5 flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[12.5px] text-muted-foreground [&>*+*]:before:mr-1.5 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']">
          <MediaKind type={request.mediaType} />
          {request.mediaType === 'tv' && <span>{seasonsLabel(request.seasons)}</span>}
          <span className="truncate">{requester}</span>
          <span>{relativeAge(request.createdAt)}</span>
        </p>
        {request.message && <p className="mt-1 line-clamp-1 text-[13px] text-foreground/70">{request.message}</p>}
        {status && <div className="mt-1 sm:hidden">{status}</div>}
        {state.progress !== undefined && <ProgressBar value={state.progress} label={state.label} size="sm" className="mt-2 max-w-64" />}
        {state.detail && <p className={cn('mt-1 line-clamp-2 text-[12.5px]', state.tone === 'destructive' ? 'text-destructive' : 'text-muted-foreground')}>{state.detail}</p>}
        {actions}
      </div>
      <div className="flex items-center justify-end max-sm:hidden">{status}</div>
    </li>
  )
}

// Declining needs a reason, which the requester sees on the title page.
function DeclineDialog({ request, onClose, onDeclined, onFailed }: { request: MediaRequest; onClose: () => void; onDeclined: () => void; onFailed: () => void }) {
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submit = async () => {
    if (!reason.trim()) return
    setBusy(true)
    setError('')
    try {
      await discoveryApi.rejectRequest(request.id, reason.trim())
      toast(`Declined ${request.title}`, { tone: 'success' })
      onDeclined()
    } catch (cause) {
      setError(errorMessage(cause))
      // A conflict means the request moved on; the refreshed list closes the form.
      onFailed()
    } finally {
      setBusy(false)
    }
  }
  return (
    <DialogShell
      open
      onClose={onClose}
      title={`Decline ${request.title}?`}
      size="sm"
      footer={
        <>
          {error && <p role="alert" className="mr-auto basis-full text-[13px] text-destructive">{error}</p>}
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button variant="destructive" busy={busy} disabled={busy || !reason.trim()} onClick={() => void submit()}>Decline request</Button>
        </>
      }
    >
      <form
        onSubmit={(event) => {
          event.preventDefault()
          void submit()
        }}
      >
        <Field label="Reason for declining" htmlFor="decline-reason" hint="Shown to the requester.">
          <Input id="decline-reason" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} placeholder="Already in the library" autoFocus />
        </Field>
      </form>
    </DialogShell>
  )
}

function RequestsSkeleton() {
  return (
    <List role="status" aria-busy="true">
      <span className="sr-only">Loading requests</span>
      {[0, 1, 2, 3].map((row) => (
        <li key={row} className="flex items-center gap-3.5 px-4 py-3">
          <Skeleton className="aspect-[2/3] w-10 shrink-0 rounded-[5px]" />
          <div className="flex-1 space-y-2">
            <Skeleton className="h-3.5 w-48 max-w-full" />
            <Skeleton className="h-3 w-32 max-w-full" />
          </div>
        </li>
      ))}
    </List>
  )
}

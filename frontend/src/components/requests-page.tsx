import { useMemo, useRef, useState } from 'react'
import { Plus, Search } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { List } from '@/components/ui/list'
import { PageHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { Tabs } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { BusyLabel, MediaKind, Thumb } from '@/components/requests-shared'
import { StatusLabel } from '@/components/ui/status'
import { NewRequestDialog } from '@/components/requests-new-dialog'
import { RequestDetailDialog } from '@/components/requests-detail-dialog'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  discoveryApi,
  displayName,
  mediaTypeLabel,
  relativeAge,
  requestState,
  useLive,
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
  const [creating, setCreating] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)
  const [approving, setApproving] = useState<Set<string>>(new Set())
  const opener = useRef<HTMLElement | null>(null)

  const requests = useMemo(() => data?.requests ?? [], [data])
  const types = data?.types ?? []
  const canApprove = Boolean(data?.canApprove)
  const permissions = data?.permissions ?? noPermissions
  const canCreate = types.length > 0 && permissions.requestsWrite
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
    const failed = (request: MediaRequest) => requestState(request, canApprove).tone === 'destructive'
    const matches = requests.filter((request) => {
      if (active !== 'all' && bucket(request) !== active) return false
      if (typeFilter && request.mediaType !== typeFilter) return false
      if (!needle) return true
      return [request.title, request.userName, request.message, String(request.year)].some((value) => value.toLowerCase().includes(needle))
    })
    return [...matches.filter(failed), ...matches.filter((request) => !failed(request))]
  }, [requests, active, typeFilter, query, canApprove])

  // Dialogs unmount on close, so focus goes back to whatever opened them by hand.
  function open(show: () => void) {
    opener.current = document.activeElement as HTMLElement | null
    show()
  }
  function close(hide: () => void) {
    hide()
    window.setTimeout(() => opener.current?.focus())
  }

  async function approve(request: MediaRequest) {
    setApproving((current) => new Set(current).add(request.id))
    try {
      const approved = await discoveryApi.approveRequest(request.id, { monitored: true })
      update((list) => ({ ...list, requests: (list.requests ?? []).map((item) => (item.id === approved.id ? approved : item)) }))
      toast(`Approved ${request.title}`, { tone: 'success' })
    } catch (cause) {
      toast(`${request.title} was not approved: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setApproving((current) => {
        const next = new Set(current)
        next.delete(request.id)
        return next
      })
      reload()
    }
  }

  function created(request: MediaRequest, existing: boolean) {
    close(() => setCreating(false))
    update((list) => ({ ...list, requests: [request, ...(list.requests ?? []).filter((item) => item.id !== request.id)] }))
    reload()
    const message = !existing
      ? `Requested ${request.title}`
      : request.status === 'available'
        ? `${request.title} is already in the library`
        : `${request.title} was already requested`
    toast(message, { tone: existing ? 'default' : 'success', action: { label: 'View', run: () => open(() => setSelected(request.id)) } })
  }

  const empty = !loading && !error && requests.length === 0
  const filtersActive = active !== 'all' || typeFilter !== '' || query !== ''

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Requests"
        actions={
          canCreate && !empty && (
            <Button onClick={() => open(() => setCreating(true))}>
              <Plus data-icon="inline-start" />
              New request
            </Button>
          )
        }
      />

      {error && <ErrorNote onRetry={reload}>{error}</ErrorNote>}

      {empty && (
        <EmptyState
          title={types.length === 0 ? 'Requests need a metadata provider' : 'No requests yet'}
          description={
            types.length === 0
              ? 'Connect a movie and TV metadata provider or the music library, then requests can search titles.'
              : 'Ask for a movie, show, or album and follow it here until it is ready to watch.'
          }
          action={
            types.length === 0 ? (
              can('settings.read') && (
                <Button asChild variant="outline">
                  <a href="#connections">Open Connections</a>
                </Button>
              )
            ) : (
              canCreate && (
                <Button onClick={() => open(() => setCreating(true))}>
                  <Plus data-icon="inline-start" />
                  New request
                </Button>
              )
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
              <div className="relative min-w-0 flex-1 sm:w-56 sm:flex-none">
                <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
                <Input
                  type="search"
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  onKeyDown={(event) => event.key === 'Escape' && setQuery('')}
                  placeholder="Search"
                  aria-label="Search requests"
                  className="pl-9 pointer-coarse:h-11"
                />
              </div>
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
                  approving={approving.has(request.id)}
                  quiet={(active === 'review' && request.status === 'pending') || (active === 'available' && request.status === 'available')}
                  onOpen={() => open(() => setSelected(request.id))}
                  onApprove={() => void approve(request)}
                />
              ))}
            </List>
          )}
        </div>
      )}

      {creating && (
        <NewRequestDialog
          types={types}
          requests={requests}
          onClose={() => close(() => setCreating(false))}
          onCreated={created}
          onOpenExisting={(id) => {
            setCreating(false)
            setSelected(id)
          }}
        />
      )}
      {selected && (
        <RequestDetailDialog
          id={selected}
          initial={requests.find((request) => request.id === selected)}
          canApprove={canApprove}
          permissions={permissions}
          onClose={() => close(() => setSelected(null))}
          onChanged={reload}
        />
      )}
    </div>
  )
}

function RequestRow({ request, requester, canApprove, approving, quiet, onOpen, onApprove }: {
  request: MediaRequest
  requester: string
  canApprove: boolean
  approving: boolean
  quiet: boolean
  onOpen: () => void
  onApprove: () => void
}) {
  const state = approving ? { label: 'Approving', tone: 'signal' as const, live: true } : requestState(request, canApprove)
  const action = canApprove && !approving && (request.status === 'pending' || request.status === 'approving')
  // The status is left out where the tab already says it, such as Needs review in the review queue.
  const status = !quiet && <StatusLabel state={state} className="pointer-events-none text-[12.5px] font-medium" />
  return (
    <li className="relative grid grid-cols-[2.5rem_minmax(0,1fr)_auto] items-center gap-x-3.5 px-4 py-3 transition-colors duration-150 hover:bg-foreground/[0.035] active:bg-foreground/[0.06] max-sm:pr-3">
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
        <p className="mt-0.5 flex min-w-0 items-center gap-x-1.5 text-[12.5px] text-muted-foreground">
          <MediaKind type={request.mediaType} className="shrink-0" />
          <span aria-hidden="true" className="text-faint-foreground">·</span>
          <span className="truncate">{requester}</span>
          <span aria-hidden="true" className="text-faint-foreground">·</span>
          <span className="shrink-0">{relativeAge(request.createdAt)}</span>
        </p>
        {request.message && <p className="mt-1 line-clamp-1 text-[13px] text-foreground/70">{request.message}</p>}
        {status && <div className="mt-1 sm:hidden">{status}</div>}
        {state.progress !== undefined && <ProgressBar value={state.progress} label={state.label} size="sm" className="mt-2 max-w-64" />}
        {state.detail && <p className={cn('mt-1 line-clamp-2 text-[12.5px]', state.tone === 'destructive' ? 'text-destructive' : 'text-muted-foreground')}>{state.detail}</p>}
      </div>
      <div className="flex items-center justify-end gap-4">
        {status && <div className="max-sm:hidden">{status}</div>}
        {canApprove && (
          <div className="relative z-10 flex shrink-0 justify-end empty:max-sm:hidden sm:w-24">
            {(action || approving) && (
              <Button variant="outline" size="sm" disabled={approving} onClick={onApprove} className="w-24 pointer-coarse:h-11">
                <BusyLabel busy={approving}>{request.status === 'approving' ? 'Retry' : 'Approve'}</BusyLabel>
              </Button>
            )}
          </div>
        )}
      </div>
    </li>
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

import { useCallback, useEffect, useMemo, useState } from 'react'
import { ExternalLink, Inbox, Plus, RefreshCw, Search, SearchX, ThumbsUp } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Callout, EmptyState, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { PageHeader, Toolbar } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Segmented } from '@/components/ui/tabs'
import { Select } from '@/components/ui/select'
import { DeliveryProgress, MediaBadge, RequestStatusBadge } from '@/components/requests-shared'
import { libraryHref, posterAspect } from '@/components/requests-media'
import { NewRequestDialog } from '@/components/requests-new-dialog'
import { RequestDetailDialog } from '@/components/requests-detail-dialog'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  catalogLabel,
  discoveryApi,
  displayName,
  mediaTypeLabel,
  relativeAge,
  type MediaRequest,
  type RequestList,
} from '@/lib/discovery-api'
import { cn } from 'cn'

const statusFilters = [
  { value: 'open', label: 'Open' },
  { value: 'approved', label: 'Approved' },
  { value: 'available', label: 'Available' },
  { value: 'rejected', label: 'Rejected' },
  { value: 'all', label: 'All' },
] as const

type StatusFilter = (typeof statusFilters)[number]['value']

const openStatuses = new Set(['pending', 'approving', 'approved'])

function inFilter(status: string, filter: StatusFilter) {
  if (filter === 'all') return true
  return filter === 'open' ? openStatuses.has(status) : status === filter
}

export function RequestsPage() {
  const { user } = useAuth()
  const currentUserId = user?.id ?? null
  const [list, setList] = useState<RequestList | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [creating, setCreating] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)
  const [approving, setApproving] = useState('')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('open')
  const [typeFilter, setTypeFilter] = useState('')
  const [query, setQuery] = useState('')

  const reload = useCallback(async () => {
    try {
      const loaded = await discoveryApi.listRequests()
      setList(loaded)
      setError('')
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi
      .listRequests(controller.signal)
      .then((loaded) => {
        setList(loaded)
        setError('')
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [])

  const requests = useMemo(() => list?.requests ?? [], [list])
  const types = useMemo(() => list?.types ?? [], [list])
  const canApprove = Boolean(list?.canApprove)
  const permissions = list?.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false }
  const canCreate = types.length > 0 && permissions.requestsWrite

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return requests.filter((request) => {
      if (!inFilter(request.status, statusFilter)) return false
      if (typeFilter && request.mediaType !== typeFilter) return false
      if (!needle) return true
      const requester = displayName(request.userId, request.userName, currentUserId, 'Unknown user')
      const decider = displayName(request.decidedBy, request.decidedByName, currentUserId, 'Unknown user')
      return [request.title, request.providerId, request.userId, requester, decider, request.message].some((value) =>
        value.toLowerCase().includes(needle),
      )
    })
  }, [requests, statusFilter, typeFilter, query, currentUserId])

  const filterOptions = useMemo(
    () =>
      statusFilters.map(({ value, label }) => {
        const count = requests.filter((request) => inFilter(request.status, value)).length
        return { value, label: count > 0 ? `${label} ${count}` : label }
      }),
    [requests],
  )

  async function quickApprove(request: MediaRequest) {
    setApproving(request.id)
    setError('')
    setNotice('')
    try {
      await discoveryApi.approveRequest(request.id, { monitored: true })
      setNotice(`Approved and monitored ${request.title}. The library now searches for releases.`)
      await reload()
    } catch (cause) {
      setError(errorMessage(cause))
      await reload()
    } finally {
      setApproving('')
    }
  }

  function clearFilters() {
    setStatusFilter('all')
    setTypeFilter('')
    setQuery('')
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Discover"
        icon={Inbox}
        title="Requests"
        description={
          canApprove
            ? 'Review every request, then approve with the library destination or reject with a reason.'
            : 'Ask for a movie, show, or album and follow it until it is available in the library.'
        }
        actions={
          <>
            <Button variant="ghost" size="sm" onClick={() => void reload()} disabled={loading}>
              {loading ? <Spinner className="text-current" /> : <RefreshCw data-icon="inline-start" />}
              Refresh
            </Button>
            <Button size="sm" onClick={() => setCreating(true)} disabled={!canCreate}>
              <Plus data-icon="inline-start" />
              New request
            </Button>
          </>
        }
      />

      {error && <ErrorNote onRetry={() => void reload()}>{error}</ErrorNote>}
      {notice && <Callout tone="success">{notice}</Callout>}
      {types.length === 0 && !loading && !error && (
        <Callout tone="warning">No media type is configured yet. Connect a metadata provider or the music library first.</Callout>
      )}

      {(loading || requests.length > 0) && (
        <Toolbar className="gap-x-3 gap-y-2.5">
          <Segmented
            label="Filter by status"
            options={filterOptions}
            value={statusFilter}
            onChange={setStatusFilter}
            className="scrollbar-none max-w-full overflow-x-auto"
          />
          <div className="flex w-full flex-wrap items-center gap-2 sm:ml-auto sm:w-auto">
            <Select value={typeFilter} onChange={(event) => setTypeFilter(event.target.value)} aria-label="Filter by media type" className="pointer-coarse:h-11 w-full sm:w-36">
              <option value="">All media</option>
              {types.map((type) => (
                <option key={type} value={type}>
                  {mediaTypeLabel(type)}
                </option>
              ))}
            </Select>
            <div className="relative w-full sm:w-56">
              <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search requests"
                aria-label="Search requests"
                className="pl-9"
              />
            </div>
          </div>
        </Toolbar>
      )}

      {loading && requests.length === 0 && <RowsSkeleton />}
      {!loading && !error && requests.length === 0 && (
        <EmptyState
          icon={Inbox}
          title="No requests yet"
          description="Search for a title and the approver queue takes it from there."
          action={
            <Button size="sm" onClick={() => setCreating(true)} disabled={!canCreate}>
              <Plus data-icon="inline-start" />
              New request
            </Button>
          }
        />
      )}
      {!loading && requests.length > 0 && filtered.length === 0 && (
        <EmptyState
          compact
          icon={SearchX}
          title="No requests match these filters"
          action={
            <Button size="sm" variant="outline" onClick={clearFilters}>
              Show all requests
            </Button>
          }
        />
      )}

      {filtered.length > 0 && (
        <Card className="gap-0 py-0">
          <ul className="divide-y divide-border">
            {filtered.map((request) => (
              <RequestRow
                key={request.id}
                request={request}
                requester={displayName(request.userId, request.userName, currentUserId, 'Unknown user')}
                decider={displayName(request.decidedBy, request.decidedByName, currentUserId, 'Unknown user')}
                canApprove={canApprove}
                approving={approving === request.id}
                onOpen={() => setSelected(request.id)}
                onApprove={() => void quickApprove(request)}
              />
            ))}
          </ul>
        </Card>
      )}

      {creating && permissions.requestsWrite && (
        <NewRequestDialog
          types={types}
          onClose={() => setCreating(false)}
          onCreated={(request) => {
            setCreating(false)
            setNotice(`Request submitted: ${request.title}. It is now ${request.status === 'available' ? 'already available' : 'waiting for review'}.`)
            setSelected(request.id)
            void reload()
          }}
        />
      )}
      {selected && (
        <RequestDetailDialog
          id={selected}
          canApprove={canApprove}
          permissions={permissions}
          onClose={() => setSelected(null)}
          onChanged={() => { setNotice(''); void reload() }}
        />
      )}
    </div>
  )
}

function RequestRow({ request, requester, decider, canApprove, approving, onOpen, onApprove }: {
  request: MediaRequest
  requester: string
  decider: string
  canApprove: boolean
  approving: boolean
  onOpen: () => void
  onApprove: () => void
}) {
  const library = libraryHref(request.mediaType, request.libraryId)
  const showApprove = canApprove && request.status === 'pending'
  return (
    <li className="relative flex gap-3.5 px-4 py-3.5 transition-colors hover:bg-white/[0.025] sm:gap-4 sm:px-5">
      <Poster
        src={request.poster}
        title={request.title}
        kind={request.mediaType}
        className={cn('w-12 shrink-0 self-start rounded-md ring-1 ring-white/[0.08] sm:w-14', posterAspect(request.mediaType))}
      />
      <div className="min-w-0 flex-1 space-y-1.5">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h3 className="text-[14.5px] leading-snug font-semibold">
              <button
                type="button"
                onClick={onOpen}
                className="text-left outline-none after:absolute after:inset-0 hover:underline hover:decoration-white/30 hover:underline-offset-4 focus-visible:after:ring-2 focus-visible:after:ring-ring/60 focus-visible:after:ring-inset"
              >
                {request.title}
                {request.year > 0 && <span className="ml-2 font-normal text-muted-foreground tabular-nums">{request.year}</span>}
              </button>
            </h3>
            <p className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
              <MediaBadge type={request.mediaType} />
              <span aria-hidden="true">·</span>
              <span>{requester}</span>
              <span aria-hidden="true">·</span>
              <span>{relativeAge(request.createdAt)}</span>
            </p>
          </div>
          <RequestStatusBadge status={request.status} />
        </div>
        {request.message && <p className="line-clamp-2 text-[13px] leading-relaxed text-foreground/80">{request.message}</p>}
        {request.decisionNote && (
          <p className="text-xs leading-relaxed text-muted-foreground">
            {decider && <span className="font-semibold text-foreground/80">{decider}: </span>}
            {request.decisionNote}
          </p>
        )}
        {(request.status === 'approved' || request.status === 'available') && <DeliveryProgress delivery={request.delivery} className="max-w-md" />}
        {(showApprove || library) && (
          <div className="relative z-10 flex flex-wrap items-center gap-2 pt-1">
            {showApprove && (
              <Button
                size="sm"
                variant="outline"
                title="Approve with monitoring; open the request to pick a profile, root folder, or turn monitoring off."
                disabled={approving}
                onClick={onApprove}
              >
                {approving ? <Spinner className="text-current" /> : <ThumbsUp data-icon="inline-start" />}
                Approve
              </Button>
            )}
            {library && (
              <Button asChild size="sm" variant="ghost" className={cn(!showApprove && '-ml-3')}>
                <a href={library}>
                  <ExternalLink data-icon="inline-start" />
                  {catalogLabel(request.mediaType)}
                </a>
              </Button>
            )}
          </div>
        )}
      </div>
    </li>
  )
}

function RowsSkeleton() {
  return (
    <Card className="gap-0 py-0" aria-busy="true">
      <p role="status" className="sr-only">Loading requests…</p>
      <ul className="divide-y divide-border">
        {[0, 1, 2].map((row) => (
          <li key={row} className="flex gap-4 px-5 py-3.5">
            <Skeleton className="aspect-[2/3] w-14 shrink-0 rounded-md" />
            <div className="flex-1 space-y-2.5 pt-1">
              <Skeleton className="h-4 w-48 max-w-full" />
              <Skeleton className="h-3 w-64 max-w-full" />
              <Skeleton className="h-3 w-40 max-w-full" />
            </div>
          </li>
        ))}
      </ul>
    </Card>
  )
}

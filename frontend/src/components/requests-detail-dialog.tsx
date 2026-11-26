import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ArrowUpRight } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MediaHero } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { ProgressBar } from '@/components/ui/progress'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { BusyLabel } from '@/components/requests-shared'
import { StatusLabel } from '@/components/ui/status'
import { libraryHref, providerLink } from '@/components/requests-media'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  approverOptions,
  discoveryApi,
  displayName,
  mediaTypeLabel,
  relativeAge,
  requestState,
  sentence,
  useLive,
  type MediaRequest,
  type Permissions,
  type RequestComment,
  type RequestEvent,
} from '@/lib/discovery-api'

type Props = {
  id: string
  initial?: MediaRequest
  canApprove: boolean
  permissions: Permissions
  onClose: () => void
  onChanged: () => void
}

const monitorModes: Record<string, string> = {
  all: 'All episodes',
  future: 'Future episodes',
  missing: 'Missing episodes',
  existing: 'Existing episodes',
  first: 'First episode',
  latest: 'Latest episode',
}

const events: Record<string, { label: string; dot: string }> = {
  created: { label: 'Requested', dot: 'bg-faint-foreground' },
  're-requested': { label: 'Requested again', dot: 'bg-faint-foreground' },
  approving: { label: 'Approval started', dot: 'bg-signal' },
  approved: { label: 'Approved', dot: 'bg-foreground' },
  'library-added': { label: 'Added to the library', dot: 'bg-foreground' },
  'approve-failed': { label: 'Approval failed', dot: 'bg-destructive' },
  'approve-reverted': { label: 'Returned to review', dot: 'bg-destructive' },
  cancelled: { label: 'Cancelled', dot: 'bg-faint-foreground' },
  rejected: { label: 'Declined', dot: 'bg-faint-foreground' },
  available: { label: 'Available', dot: 'bg-success' },
}

const noOptions = { profiles: [], movieRoots: [], tvRoots: [] }

type TimelineItem = { kind: 'comment'; at: string; entry: RequestComment } | { kind: 'event'; at: string; entry: RequestEvent }

export function RequestDetailDialog({ id, initial, canApprove, permissions, onClose, onChanged }: Props) {
  const { user } = useAuth()
  const currentUserId = user?.id ?? null
  const { data: detail, error, reload, update } = useLive(`request-${id}`, (signal) => discoveryApi.request(id, signal), 5000)
  const { data: options } = useLive(`approver-options-${canApprove}`, (signal) => (canApprove ? approverOptions(signal) : Promise.resolve(noOptions)))
  const [busy, setBusy] = useState<'approve' | 'reject' | null>(null)
  const [sending, setSending] = useState<RequestComment | null>(null)
  const [actionError, setActionError] = useState('')
  const [commentError, setCommentError] = useState('')
  const [profileId, setProfileId] = useState('')
  const [rootId, setRootId] = useState('')
  const [monitored, setMonitored] = useState(true)
  const [monitorMode, setMonitorMode] = useState('')
  const [note, setNote] = useState('')
  const [rejecting, setRejecting] = useState(false)
  const [reason, setReason] = useState('')
  const [comment, setComment] = useState('')

  const request = detail?.request ?? initial
  const timeline = useMemo<TimelineItem[]>(
    () =>
      [
        ...(detail?.events ?? []).map((entry) => ({ kind: 'event' as const, at: entry.createdAt, entry })),
        ...[...(detail?.comments ?? []), ...(sending ? [sending] : [])].map((entry) => ({ kind: 'comment' as const, at: entry.createdAt, entry })),
      ].sort((a, b) => Date.parse(a.at) - Date.parse(b.at)),
    [detail, sending],
  )

  // The first Esc while declining steps back to the approval form; it runs before the dialog's own handler.
  useEffect(() => {
    if (!rejecting) return
    const back = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.stopPropagation()
      setRejecting(false)
    }
    window.addEventListener('keydown', back, true)
    return () => window.removeEventListener('keydown', back, true)
  }, [rejecting])

  async function decide(kind: 'approve' | 'reject') {
    if (!request || (kind === 'reject' && !reason.trim())) return
    setBusy(kind)
    setActionError('')
    try {
      if (kind === 'approve') {
        await discoveryApi.approveRequest(id, {
          profileId: profileId || undefined,
          rootId: rootId || undefined,
          monitored,
          monitorMode: request.mediaType === 'tv' && monitored ? monitorMode || undefined : undefined,
          note: note.trim() || undefined,
        })
      } else {
        await discoveryApi.rejectRequest(id, reason.trim())
      }
      toast(kind === 'approve' ? `Approved ${request.title}` : `Declined ${request.title}`, { tone: 'success' })
      onChanged()
      onClose()
    } catch (cause) {
      setActionError(errorMessage(cause))
      reload()
    } finally {
      setBusy(null)
    }
  }

  async function sendComment(event: FormEvent) {
    event.preventDefault()
    const body = comment.trim()
    if (!body || sending) return
    const draft = { id: -Date.now(), requestId: id, userId: currentUserId ?? '', userName: user?.name ?? '', body, createdAt: new Date().toISOString() }
    // Kept outside the polled detail so a poll landing mid-send cannot make it flicker.
    setSending(draft)
    setCommentError('')
    setComment('')
    try {
      const stored = await discoveryApi.comment(id, body)
      update((current) => ({ ...current, comments: [...(current.comments ?? []).filter((item) => item.id !== stored.id), stored] }))
    } catch (cause) {
      setComment(body)
      setCommentError(errorMessage(cause))
    } finally {
      setSending(null)
      reload()
    }
  }

  async function cancel() {
    await discoveryApi.cancelRequest(id)
    toast('Request cancelled')
    onChanged()
    onClose()
  }

  if (!request) {
    return (
      <DialogShell open onClose={onClose} variant="sheet" title="Request">
        {error ? <ErrorNote onRetry={reload}>{error}</ErrorNote> : <TimelineSkeleton />}
      </DialogShell>
    )
  }

  const state = requestState(request, canApprove)
  const library = libraryHref(request.mediaType, request.libraryId)
  const external = providerLink(request.mediaType, request.providerId)
  const canCancel = request.status === 'pending' && request.userId === currentUserId && permissions.requestsWrite
  const canDecide = canApprove && (request.status === 'pending' || request.status === 'approving')
  const requester = displayName(request.userId, request.userName, currentUserId, 'Unknown user')
  const requesterInline = requester === 'You' ? 'you' : requester
  const roots = request.mediaType === 'tv' ? options?.tvRoots : request.mediaType === 'movie' ? options?.movieRoots : []
  const delivered = request.delivery.done ?? 0

  const footer = canDecide && (
    <>
      {actionError && <p role="alert" className="mr-auto min-w-0 flex-1 basis-full text-[13px] text-destructive sm:basis-0">{actionError}</p>}
      {rejecting ? (
        <>
          <Button variant="ghost" disabled={busy !== null} onClick={() => setRejecting(false)}>
            Back
          </Button>
          <Button variant="destructive" disabled={busy !== null || !reason.trim()} onClick={() => void decide('reject')}>
            <BusyLabel busy={busy === 'reject'}>Decline request</BusyLabel>
          </Button>
        </>
      ) : (
        <>
          <Button
            variant="outline"
            disabled={busy !== null}
            onClick={() => {
              setActionError('')
              setRejecting(true)
            }}
          >
            Decline
          </Button>
          <Button disabled={busy !== null} onClick={() => void decide('approve')}>
            <BusyLabel busy={busy === 'approve'}>{request.status === 'approving' ? 'Retry approval' : 'Approve'}</BusyLabel>
          </Button>
        </>
      )}
    </>
  )

  return (
    <DialogShell
      open
      onClose={onClose}
      variant="sheet"
      title={request.title}
      footer={footer || undefined}
      bodyClassName="px-5 sm:px-6"
      header={
        <MediaHero
          title={request.title}
          poster={request.poster}
          kind={request.mediaType}
          square={request.mediaType === 'music'}
          eyebrow={`Requested by ${requesterInline} ${relativeAge(request.createdAt)}`}
          meta={
            <>
              <span>{mediaTypeLabel(request.mediaType)}</span>
              {request.year > 0 && <span className="figures">{request.year}</span>}
            </>
          }
          badges={<StatusLabel state={state} className="text-[13px] font-medium" />}
          actions={
            (library || external || canCancel) && (
              <>
                {library && (
                  <Button asChild size="sm" variant="outline">
                    <a href={library}>View in library</a>
                  </Button>
                )}
                {external && (
                  <Button asChild size="sm" variant="ghost" className={cn(!library && '-ml-2.5')}>
                    <a href={external.href} target="_blank" rel="noreferrer">
                      {external.label}
                      <ArrowUpRight data-icon="inline-end" />
                    </a>
                  </Button>
                )}
                {canCancel && (
                  <ConfirmDialog
                    trigger={<Button variant="destructive" size="sm">Cancel request</Button>}
                    title="Cancel this request?"
                    description={`${request.title} has not been approved yet, so nothing was downloaded. You can request it again later.`}
                    confirmLabel="Cancel request"
                    onConfirm={cancel}
                  />
                )}
              </>
            )
          }
        />
      }
    >
      <div className="space-y-8">
        {error && <ErrorNote onRetry={reload}>{error}</ErrorNote>}

        {(state.live || delivered > 0) && (state.progress !== undefined || request.delivery.total) && (
          <div className="space-y-2">
            <ProgressBar
              value={state.progress ?? (request.delivery.total ? (delivered / request.delivery.total) * 100 : null)}
              label={state.label}
              tone={state.live ? 'primary' : 'muted'}
            />
            {request.delivery.total ? (
              <p className="figures text-[12.5px] text-muted-foreground">
                {delivered} of {request.delivery.total} episodes downloaded
              </p>
            ) : null}
          </div>
        )}
        {state.detail && <Callout tone={state.tone === 'destructive' ? 'danger' : 'warning'}>{state.detail}</Callout>}

        {request.message && (
          <figure className="space-y-1.5">
            <figcaption className="eyebrow">{requester === 'You' ? 'Your note' : `Note from ${requester}`}</figcaption>
            <blockquote className="text-[14px] leading-relaxed break-words whitespace-pre-wrap">{request.message}</blockquote>
          </figure>
        )}

        {canDecide && rejecting && (
          <form
            onSubmit={(event) => {
              event.preventDefault()
              void decide('reject')
            }}
          >
            <Field label="Reason for declining" hint={`Shown to ${requesterInline}.`}>
              <Input value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} placeholder="Already in the library" autoFocus />
            </Field>
          </form>
        )}

        {canDecide && !rejecting && (
          <section className="space-y-4">
            {request.mediaType !== 'music' && <SectionHeader title="Add to library as" />}
            <div className="grid gap-4 sm:grid-cols-2">
              {request.mediaType !== 'music' && (
                <>
                  <Field label="Quality profile">
                    <Select value={profileId} onChange={(event) => setProfileId(event.target.value)}>
                      <option value="">Library default</option>
                      {options?.profiles.map((profile) => (
                        <option key={profile.id} value={profile.id}>
                          {profile.name}
                        </option>
                      ))}
                    </Select>
                  </Field>
                  <Field label="Folder">
                    <Select value={rootId} onChange={(event) => setRootId(event.target.value)}>
                      <option value="">Library default</option>
                      {roots?.map((root) => (
                        <option key={root.id} value={root.id}>
                          {root.path}
                        </option>
                      ))}
                    </Select>
                  </Field>
                </>
              )}
              <Field label="Note to the requester" className="sm:col-span-2">
                <Input value={note} onChange={(event) => setNote(event.target.value)} maxLength={500} placeholder="Optional" />
              </Field>
            </div>
            <Switch id="approve-monitored" label="Monitor and download" description={monitored ? undefined : 'The title is added but nothing is searched.'} checked={monitored} onChange={setMonitored} />
            {request.mediaType === 'tv' && monitored && (
              <Field label="Episodes">
                <Select value={monitorMode} onChange={(event) => setMonitorMode(event.target.value)} className="sm:w-64">
                  <option value="">Library default</option>
                  {Object.entries(monitorModes).map(([mode, label]) => (
                    <option key={mode} value={mode}>
                      {label}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
          </section>
        )}

        <section className="space-y-4">
          <SectionHeader title="Activity" />
          {!detail && !error && <TimelineSkeleton />}
          {detail && (
            <ol className="relative space-y-4 before:absolute before:top-3 before:bottom-3 before:left-3 before:w-px before:bg-border">
              {timeline.map((item) =>
                item.kind === 'comment' ? (
                  <CommentItem key={`comment-${item.entry.id}`} entry={item.entry} author={displayName(item.entry.userId, item.entry.userName, currentUserId, 'Unknown user')} />
                ) : (
                  <EventItem key={`event-${item.entry.id}`} entry={item.entry} actor={displayName(item.entry.actor, item.entry.actorName, currentUserId, '')} />
                ),
              )}
            </ol>
          )}
          {permissions.requestsWrite ? (
            <form className="flex items-start gap-2 pl-9" onSubmit={(event) => void sendComment(event)}>
              <div className="min-w-0 flex-1 space-y-1">
                <Input
                  value={comment}
                  onChange={(event) => setComment(event.target.value)}
                  maxLength={1000}
                  placeholder="Add a comment"
                  aria-label="Add a comment"
                  aria-invalid={commentError ? true : undefined}
                  className="pointer-coarse:h-11"
                />
                {commentError && <p role="alert" className="text-xs text-destructive">{commentError}</p>}
              </div>
              <Button type="submit" variant="outline" disabled={sending !== null || !comment.trim()} className="pointer-coarse:h-11">
                <BusyLabel busy={sending !== null}>Send</BusyLabel>
              </Button>
            </form>
          ) : (
            <p className="pl-9 text-[13px] text-muted-foreground">You can't comment on requests.</p>
          )}
        </section>
      </div>
    </DialogShell>
  )
}

function CommentItem({ entry, author }: { entry: RequestComment; author: string }) {
  const initial = (entry.userName || author).trim()[0]?.toUpperCase() ?? '?'
  return (
    <li className={cn('relative flex gap-3 transition-opacity', entry.id < 0 && 'opacity-60')}>
      <span aria-hidden="true" className="z-10 grid size-6 shrink-0 place-items-center rounded-full bg-accent text-[11px] font-semibold text-muted-foreground ring-4 ring-popover">
        {initial}
      </span>
      <div className="min-w-0 flex-1 pt-0.5">
        <p className="flex items-baseline justify-between gap-2 text-[12.5px]">
          <span className="font-medium">{author}</span>
          <span className="shrink-0 text-faint-foreground">{entry.id < 0 ? 'Sending…' : relativeAge(entry.createdAt)}</span>
        </p>
        <p className="mt-0.5 text-[13.5px] leading-relaxed break-words whitespace-pre-wrap">{entry.body}</p>
      </div>
    </li>
  )
}

function EventItem({ entry, actor }: { entry: RequestEvent; actor: string }) {
  const event = events[entry.action] ?? { label: entry.action, dot: 'bg-faint-foreground' }
  return (
    <li className="relative flex gap-3">
      <span aria-hidden="true" className="z-10 grid size-6 shrink-0 place-items-center rounded-full bg-popover">
        <span className={cn('size-2 rounded-full', event.dot)} />
      </span>
      <div className="min-w-0 flex-1 pt-[3px]">
        <p className="flex items-baseline justify-between gap-2 text-[12.5px] text-muted-foreground">
          <span>
            <span className="font-medium text-foreground">{event.label}</span>
            {actor && ` by ${actor === 'You' ? 'you' : actor}`}
          </span>
          <span className="shrink-0 text-faint-foreground">{relativeAge(entry.createdAt)}</span>
        </p>
        {entry.message && <p className="mt-0.5 text-[13px] leading-relaxed break-words text-foreground/75">{sentence(entry.message)}</p>}
      </div>
    </li>
  )
}

function TimelineSkeleton() {
  return (
    <div role="status" aria-busy="true" className="space-y-4">
      <span className="sr-only">Loading activity</span>
      {[0, 1, 2].map((row) => (
        <div key={row} className="flex gap-3">
          <Skeleton className="size-6 rounded-full" />
          <div className="flex-1 space-y-2 pt-1">
            <Skeleton className="h-3 w-40" />
            <Skeleton className="h-3 w-64 max-w-full" />
          </div>
        </div>
      ))}
    </div>
  )
}

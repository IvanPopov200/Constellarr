import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { ExternalLink, MessageSquare, Send, ShieldCheck, ThumbsDown, ThumbsUp, XCircle } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, LoadingState, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { MediaHero } from '@/components/ui/media'
import { SectionHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { DeliveryProgress, RequestStatusBadge } from '@/components/requests-shared'
import { libraryHref } from '@/components/requests-media'
import { Confirm } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  approverOptions,
  catalogLabel,
  discoveryApi,
  displayName,
  mediaTypeLabel,
  relativeAge,
  requestStatusLabel,
  type ApproverOptions,
  type Permissions,
  type RequestComment,
  type RequestDetail,
  type RequestEvent,
} from '@/lib/discovery-api'
import { cn } from 'cn'

type Props = {
  id: string
  canApprove: boolean
  permissions: Permissions
  onClose: () => void
  onChanged: () => void
}

const monitorModes = ['all', 'future', 'missing', 'existing', 'first', 'latest', 'none']

const monitorModeLabels: Record<string, string> = {
  all: 'All episodes',
  future: 'Future episodes',
  missing: 'Missing episodes',
  existing: 'Existing episodes',
  first: 'First episode',
  latest: 'Latest episode',
  none: 'No episodes',
}

const eventLabels: Record<string, string> = {
  created: 'Requested',
  approving: 'Started approval',
  approved: 'Approved',
  'library-added': 'Added to the library',
  'approve-failed': 'Approval failed',
  'approve-reverted': 'Approval reverted',
  cancelled: 'Cancelled',
  rejected: 'Rejected',
  available: 'Marked available',
}

const eventDots: Record<string, string> = {
  pending: 'bg-warning',
  approving: 'bg-info',
  approved: 'bg-info',
  available: 'bg-success',
  rejected: 'bg-destructive',
  cancelled: 'bg-faint-foreground',
}

type TimelineItem = { kind: 'comment'; at: string; entry: RequestComment } | { kind: 'event'; at: string; entry: RequestEvent }

export function RequestDetailDialog({ id, canApprove, permissions, onClose, onChanged }: Props) {
  const { user } = useAuth()
  const currentUserId = user?.id ?? null
  const [detail, setDetail] = useState<RequestDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState<'approve' | 'reject' | 'comment' | null>(null)
  const [options, setOptions] = useState<ApproverOptions>({ profiles: [], movieRoots: [], tvRoots: [] })
  const [profileId, setProfileId] = useState('')
  const [rootId, setRootId] = useState('')
  const [monitored, setMonitored] = useState(true)
  const [monitorMode, setMonitorMode] = useState('')
  const [note, setNote] = useState('')
  const [rejecting, setRejecting] = useState(false)
  const [reason, setReason] = useState('')
  const [comment, setComment] = useState('')

  const reload = useCallback(async () => {
    try {
      const loaded = await discoveryApi.request(id)
      setDetail(loaded)
      setError('')
    } catch (cause) {
      setError(errorMessage(cause))
    }
  }, [id])

  useEffect(() => {
    const controller = new AbortController()
    discoveryApi
      .request(id, controller.signal)
      .then((loaded) => {
        setDetail(loaded)
        setError('')
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [id])

  useEffect(() => {
    if (!canApprove) return
    const controller = new AbortController()
    approverOptions(controller.signal).then(setOptions).catch(() => undefined)
    return () => controller.abort()
  }, [canApprove])

  async function act(kind: 'approve' | 'reject' | 'comment') {
    setBusy(kind)
    setError('')
    setNotice('')
    try {
      if (kind === 'approve') {
        const monitoredNow = monitored
        await discoveryApi.approveRequest(id, {
          profileId: profileId || undefined,
          rootId: rootId || undefined,
          monitored: monitoredNow,
          monitorMode: monitorMode || undefined,
          note: note.trim() || undefined,
        })
        setNotice(
          monitoredNow
            ? 'Approved and monitored. The library now searches and imports this title.'
            : 'Approved without monitoring. Nothing is searched or imported until you monitor it.',
        )
        setRejecting(false)
      } else if (kind === 'reject') {
        await discoveryApi.rejectRequest(id, reason.trim())
        setNotice('Rejected. The requester can submit it again later.')
        setRejecting(false)
      } else {
        await discoveryApi.comment(id, comment.trim())
        setComment('')
        setNotice('Comment added.')
      }
      await reload()
      onChanged()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  // Only a pending request can be cancelled, so nothing has been downloaded or imported yet.
  async function cancel() {
    setError('')
    setNotice('')
    await discoveryApi.cancelRequest(id)
    setNotice('Request cancelled. Nothing was downloaded or imported.')
    await reload()
    onChanged()
  }

  const request = detail?.request
  const roots = options.movieRoots.length > 0 ? options.movieRoots : options.tvRoots
  const rootsForType = request?.mediaType === 'tv' ? (options.tvRoots.length > 0 ? options.tvRoots : roots) : roots
  const library = request ? libraryHref(request.mediaType, request.libraryId) : ''
  const canCancel = request?.status === 'pending' && request.userId === currentUserId && permissions.requestsWrite
  const canDecide = canApprove && (request?.status === 'pending' || request?.status === 'approving')
  const requester = request ? displayName(request.userId, request.userName, currentUserId, 'Unknown user') : ''
  const timeline = useMemo<TimelineItem[]>(
    () =>
      [
        ...(detail?.events ?? []).map((entry) => ({ kind: 'event' as const, at: entry.createdAt, entry })),
        ...(detail?.comments ?? []).map((entry) => ({ kind: 'comment' as const, at: entry.createdAt, entry })),
      ].sort((a, b) => Date.parse(a.at) - Date.parse(b.at)),
    [detail],
  )
  const hasComments = (detail?.comments ?? []).length > 0

  const hero = request && (
    <MediaHero
      title={request.title}
      poster={request.poster}
      kind={request.mediaType}
      square={request.mediaType === 'music'}
      eyebrow={`${mediaTypeLabel(request.mediaType)} request${request.year > 0 ? ` · ${request.year}` : ''}`}
      meta={<span>Requested by {requester}, {relativeAge(request.createdAt)}</span>}
      badges={
        <>
          <RequestStatusBadge status={request.status} />
          <Badge variant="neutral" className="font-mono">{request.providerId}</Badge>
        </>
      }
      actions={
        <>
          {library && (
            <Button asChild size="sm" variant="outline">
              <a href={library}>
                <ExternalLink data-icon="inline-start" />
                {catalogLabel(request.mediaType)}
              </a>
            </Button>
          )}
          {canCancel && (
            <Confirm
              trigger={
                <Button variant="destructive" size="sm" disabled={busy !== null}>
                  <XCircle data-icon="inline-start" />
                  Cancel request
                </Button>
              }
              title="Cancel this request?"
              description={`Withdraws your pending request for ${request.title}. It was never approved, so nothing is downloaded or imported, and the approver will no longer see it. You can submit it again later.`}
              confirmLabel="Cancel request"
              onConfirm={cancel}
            />
          )}
        </>
      }
    />
  )

  const decisionFooter = canDecide && (
    rejecting ? (
      <>
        <Button variant="ghost" size="sm" onClick={() => setRejecting(false)}>
          Keep pending
        </Button>
        <Button variant="destructive" size="sm" disabled={busy !== null || !reason.trim()} onClick={() => void act('reject')}>
          {busy === 'reject' ? <Spinner className="text-current" /> : <ThumbsDown data-icon="inline-start" />}
          Confirm rejection
        </Button>
      </>
    ) : (
      <>
        <Button variant="outline" size="sm" disabled={busy !== null} onClick={() => setRejecting(true)}>
          <ThumbsDown data-icon="inline-start" />
          Reject
        </Button>
        <Button size="sm" disabled={busy !== null} onClick={() => void act('approve')}>
          {busy === 'approve' ? <Spinner className="text-current" /> : <ThumbsUp data-icon="inline-start" />}
          {request?.status === 'approving' ? 'Retry approval' : 'Approve'}
        </Button>
      </>
    )
  )

  return (
    <DialogShell
      open
      onClose={onClose}
      variant="sheet"
      size="md"
      title={request?.title ?? 'Request'}
      description={request ? `${mediaTypeLabel(request.mediaType)} · requested by ${requester}` : 'Loading request'}
      header={hero || undefined}
      footer={decisionFooter || undefined}
    >
      <div className="space-y-7">
        {loading && <LoadingState>Loading the request…</LoadingState>}
        {error && <ErrorNote onRetry={() => void reload()}>{error}</ErrorNote>}
        {notice && <Callout tone="success">{notice}</Callout>}
        {request && (
          <>
            {request.message && (
              <figure className="space-y-1.5">
                <figcaption className="eyebrow">Note from {requester}</figcaption>
                <blockquote className="border-l-2 border-section/50 pl-3.5 text-[14px] leading-relaxed break-words whitespace-pre-wrap">{request.message}</blockquote>
              </figure>
            )}
            {request.decisionNote && (
              <Callout
                tone={request.status === 'rejected' ? 'danger' : 'info'}
                title={`${requestStatusLabel(request.status)}${request.decidedBy ? ` by ${displayName(request.decidedBy, request.decidedByName, currentUserId, 'Unknown user')}` : ''}`}
              >
                {request.decisionNote}
              </Callout>
            )}

            {canDecide && (
              <Card size="sm">
                <CardHeader>
                  <CardTitle>
                    <ShieldCheck aria-hidden="true" />
                    Approver decision
                  </CardTitle>
                  <CardDescription>Pick the destination, then approve or reject with a reason.</CardDescription>
                </CardHeader>
                <CardContent className="gap-4">
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label="Quality profile">
                      <Select value={profileId} onChange={(event) => setProfileId(event.target.value)} disabled={request.mediaType === 'music'} className="pointer-coarse:h-11">
                        <option value="">Library default</option>
                        {options.profiles.map((profile) => (
                          <option key={profile.id} value={profile.id}>
                            {profile.name}
                          </option>
                        ))}
                      </Select>
                    </Field>
                    <Field label="Root folder">
                      <Select value={rootId} onChange={(event) => setRootId(event.target.value)} disabled={request.mediaType === 'music'} className="pointer-coarse:h-11">
                        <option value="">Library default</option>
                        {rootsForType.map((root) => (
                          <option key={root.id} value={root.id}>
                            {root.path}
                          </option>
                        ))}
                      </Select>
                    </Field>
                    {request.mediaType === 'tv' && (
                      <Field label="Monitor mode" hint="Which episodes the library should look for.">
                        <Select value={monitorMode} onChange={(event) => setMonitorMode(event.target.value)} className="pointer-coarse:h-11">
                          <option value="">Library default (all)</option>
                          {monitorModes.map((mode) => (
                            <option key={mode} value={mode}>
                              {monitorModeLabels[mode] ?? mode}
                            </option>
                          ))}
                        </Select>
                      </Field>
                    )}
                    <Field label="Decision note" hint="Optional, plain text shown to the requester.">
                      <Input value={note} onChange={(event) => setNote(event.target.value)} maxLength={500} placeholder="Approved for the main library" />
                    </Field>
                  </div>
                  <Switch
                    id="approve-monitored"
                    label="Monitor this title"
                    description="Approved requests are monitored so the library searches for releases."
                    checked={monitored}
                    onChange={setMonitored}
                  />
                  {rejecting && (
                    <Field label="Rejection reason" hint="Required. Up to 500 characters.">
                      <Input value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} placeholder="Already in the library" autoFocus />
                    </Field>
                  )}
                </CardContent>
              </Card>
            )}

            <section className="space-y-3">
              <SectionHeader title="Delivery" />
              <div className="well space-y-2 p-4">
                <DeliveryProgress delivery={request.delivery} />
                <p className="text-xs text-muted-foreground">
                  {request.libraryId
                    ? 'Linked to a catalog entry in your library.'
                    : request.status === 'approved' || request.status === 'available'
                      ? 'Waiting for the library to link this request.'
                      : 'Not linked to the library yet.'}
                </p>
              </div>
            </section>

            <section className="space-y-4">
              <SectionHeader title="Activity" icon={MessageSquare} />
              <ol className="relative space-y-4 before:absolute before:top-2 before:bottom-2 before:left-3 before:w-px before:bg-border">
                {timeline.map((item) =>
                  item.kind === 'comment' ? (
                    <CommentItem key={`comment-${item.entry.id}`} entry={item.entry} author={displayName(item.entry.userId, item.entry.userName, currentUserId, 'Unknown user')} />
                  ) : (
                    <EventItem
                      key={`event-${item.entry.id}`}
                      entry={item.entry}
                      actor={displayName(item.entry.actor, item.entry.actorName, currentUserId, 'System')}
                      message={item.entry.message === request.decisionNote ? '' : item.entry.message}
                    />
                  ),
                )}
              </ol>
              {permissions.requestsWrite ? (
                <form
                  className="flex flex-wrap items-center gap-2 pl-9"
                  onSubmit={(event: FormEvent) => {
                    event.preventDefault()
                    if (comment.trim()) void act('comment')
                  }}
                >
                  <Input
                    value={comment}
                    onChange={(event) => setComment(event.target.value)}
                    maxLength={1000}
                    placeholder="Add a comment"
                    aria-label="Add a comment"
                    className="min-w-48 flex-1"
                  />
                  <Button type="submit" size="sm" variant="outline" disabled={busy !== null || !comment.trim()}>
                    {busy === 'comment' ? <Spinner className="text-current" /> : <Send data-icon="inline-start" />}
                    Comment
                  </Button>
                </form>
              ) : (
                <p className="pl-9 text-xs text-muted-foreground">Commenting needs the requests.write permission.</p>
              )}
              {!hasComments && <p className="pl-9 text-xs text-muted-foreground">No comments yet. Add context for the approver or the requester.</p>}
            </section>
          </>
        )}
      </div>
    </DialogShell>
  )
}

function initials(name: string) {
  return (name.trim()[0] ?? '?').toUpperCase()
}

function CommentItem({ entry, author }: { entry: RequestComment; author: string }) {
  return (
    <li className="relative flex gap-3">
      <span aria-hidden="true" className="z-10 grid size-6 shrink-0 place-items-center rounded-full bg-section/15 text-[11px] font-bold text-section ring-4 ring-popover">
        {initials(author)}
      </span>
      <div className="min-w-0 flex-1 rounded-xl bg-white/[0.04] px-3.5 py-2.5">
        <p className="flex items-baseline justify-between gap-2 text-xs text-muted-foreground">
          <span className="font-semibold text-foreground">{author}</span>
          <span>{relativeAge(entry.createdAt)}</span>
        </p>
        <p className="mt-1 text-[13px] leading-relaxed break-words whitespace-pre-wrap">{entry.body}</p>
      </div>
    </li>
  )
}

function EventItem({ entry, actor, message }: { entry: RequestEvent; actor: string; message: string }) {
  return (
    <li className="relative flex gap-3">
      <span aria-hidden="true" className="z-10 grid size-6 shrink-0 place-items-center rounded-full ring-4 ring-popover">
        <span className={cn('size-2 rounded-full', eventDots[entry.toStatus] ?? 'bg-faint-foreground')} />
      </span>
      <div className="min-w-0 flex-1 pt-0.5">
        <p className="flex items-baseline justify-between gap-2 text-xs text-muted-foreground">
          <span>
            <span className="font-semibold text-foreground/90">{eventLabels[entry.action] ?? entry.action}</span>{actor && ` by ${actor}`}
          </span>
          <span className="shrink-0">{relativeAge(entry.createdAt)}</span>
        </p>
        {message && <p className="mt-1 text-[13px] leading-relaxed break-words text-foreground/75">{message}</p>}
      </div>
    </li>
  )
}

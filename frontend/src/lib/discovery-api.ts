import { useCallback, useEffect, useEffectEvent, useState } from 'react'
import { errorMessage, request } from '@/lib/api'
import { moviesApi, type MovieProfile, type RootFolder, type Title } from '@/lib/movies-api'
import { tvApi } from '@/lib/tv-api'
import type { Status } from '@/components/ui/status'

const basePath = '/api/v1'

export type MediaType = 'movie' | 'tv' | 'music'

export type Permissions = { approve: boolean; requestsWrite: boolean; libraryWrite: boolean }

export type RequestStatus = 'pending' | 'approving' | 'approved' | 'rejected' | 'cancelled' | 'available'

export type Delivery = {
  phase: string
  available: boolean
  progress?: number
  done?: number
  total?: number
  jobId?: string
  message?: string
  attempts?: number
}

export type MediaRequest = {
  id: string
  userId: string
  userName: string
  mediaType: MediaType
  provider: string
  providerId: string
  title: string
  year: number
  poster: string
  status: RequestStatus
  message: string
  decisionNote: string
  decidedBy: string
  decidedByName: string
  decidedAt: string | null
  libraryId: string
  delivery: Delivery
  createdAt: string
  updatedAt: string
}

export type RequestEvent = {
  id: number
  requestId: string
  actor: string
  actorName: string
  action: string
  fromStatus: string
  toStatus: string
  message: string
  createdAt: string
}

export type RequestComment = {
  id: number
  requestId: string
  userId: string
  userName: string
  body: string
  createdAt: string
}

export type RequestList = {
  requests: MediaRequest[] | null
  types: MediaType[] | null
  canApprove: boolean
  permissions: Permissions | null
}

export type RequestDetail = {
  request: MediaRequest
  comments: RequestComment[] | null
  events: RequestEvent[] | null
  canApprove: boolean
  permissions: Permissions | null
}

export type CreateRequestInput = {
  mediaType: MediaType
  providerId: string
  title: string
  year: number
  poster?: string
  message?: string
}

export type DiscoverResult = { mediaType: MediaType; provider: string; providerId: string; title: string; year: number; poster: string }

export type ApproveInput = {
  profileId?: string
  rootId?: string
  monitored?: boolean
  monitorMode?: string
  note?: string
  search?: 'auto' | 'manual'
}

export type CalendarSourceKind = { id: string; mediaType: MediaType; available: boolean }

export type CalendarEntry = {
  id: string
  mediaType: MediaType
  source: string
  title: string
  subtitle: string
  date: string
  year: number
  poster: string
  libraryId: string
  status: string
  imdbId?: string
  season?: number
  episode?: number
  artist?: string
  episodeId?: string
  airsAt?: string
  error?: string
}

export type CalendarView = {
  entries: CalendarEntry[] | null
  sources: CalendarSourceKind[] | null
  from: string
  to: string
  truncated?: boolean
}

export type AISettingsView = {
  baseURL: string
  apiKey?: string
  model: string
  maxTokens: number
  temperature: number
  apiKeyConfigured: boolean
}

export type AITestResult = { ok: boolean; error?: string; models?: string[] }

export type RecommendationCandidate = {
  title: string
  mediaType: MediaType
  year: number
  reason: string
  provider: string
  providerId: string
  poster: string
  verified: boolean
  verification: string
  accepted: boolean
}

export type Recommendation = {
  id: string
  userId: string
  model: string
  mediaType: string
  input: { mediaType: string; useHistory: boolean; titles: string[] | null; genres: string[] | null; count: number }
  candidates: RecommendationCandidate[] | null
  warnings: string[] | null
  acceptedAt: string | null
  acceptedAction: string
  acceptedId: string
  createdAt: string
}

export type RecommendationList = {
  recommendations: Recommendation[] | null
  types: MediaType[] | null
  canApprove: boolean
  permissions: Permissions | null
}

export type RecommendationInput = {
  mediaType: string
  useHistory: boolean
  titles: string[]
  genres: string[]
  count: number
}

export type AcceptInput = {
  candidate: number
  action: 'request' | 'add'
  message?: string
  profileId?: string
  rootId?: string
  monitored?: boolean
  monitorMode?: string
}

export type AcceptResult = {
  action: string
  request?: MediaRequest
  libraryId?: string
  recommendation: Recommendation
}

export type CalendarQuery = {
  from?: string
  to?: string
  types?: MediaType[]
  sources?: string[]
}

function listValue<T>(value: T[] | null | undefined): T[] {
  return Array.isArray(value) ? value : []
}

function permissionValue(value: Permissions | null | undefined): Permissions {
  return {
    approve: Boolean(value?.approve),
    requestsWrite: Boolean(value?.requestsWrite),
    libraryWrite: Boolean(value?.libraryWrite),
  }
}

function calendarParams(query: CalendarQuery = {}) {
  const params = new URLSearchParams()
  if (query.from) params.set('from', query.from)
  if (query.to) params.set('to', query.to)
  if (query.types?.length) params.set('types', query.types.join(','))
  if (query.sources?.length) params.set('sources', query.sources.join(','))
  const encoded = params.toString()
  return encoded ? `?${encoded}` : ''
}

export const discoveryApi = {
  listRequests: async (signal?: AbortSignal, filter?: { user: string; type: MediaType; provider: string }): Promise<RequestList> => {
    const result = await request<RequestList>(filter ? `/requests?${new URLSearchParams(filter)}` : '/requests', { signal })
    return {
      requests: listValue(result?.requests),
      types: listValue(result?.types),
      canApprove: Boolean(result?.canApprove),
      permissions: permissionValue(result?.permissions),
    }
  },
  request: (id: string, signal?: AbortSignal) =>
    request<RequestDetail>(`/requests/${encodeURIComponent(id)}`, { signal }).then((detail) => ({
      ...detail,
      comments: listValue(detail.comments),
      events: listValue(detail.events),
      permissions: permissionValue(detail.permissions),
    })),
  createRequest: (input: CreateRequestInput) => request<MediaRequest>('/requests', { method: 'POST', body: input }),
  discover: (mediaType: MediaType, query: string, signal?: AbortSignal) =>
    request<{ results: DiscoverResult[] | null }>(`/requests/discover?type=${encodeURIComponent(mediaType)}&q=${encodeURIComponent(query)}`, { signal }),
  cancelRequest: (id: string) =>
    request<MediaRequest>(`/requests/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: {} }),
  approveRequest: (id: string, input: ApproveInput) =>
    request<MediaRequest>(`/requests/${encodeURIComponent(id)}/approve`, { method: 'POST', body: input }),
  rejectRequest: (id: string, reason: string) =>
    request<MediaRequest>(`/requests/${encodeURIComponent(id)}/reject`, { method: 'POST', body: { reason } }),
  comment: (id: string, body: string) =>
    request<RequestComment>(`/requests/${encodeURIComponent(id)}/comments`, { method: 'POST', body: { body } }),
  calendar: (query: CalendarQuery = {}, signal?: AbortSignal) =>
    request<CalendarView>(`/calendar${calendarParams(query)}`, { signal }).then((view) => ({
      ...view,
      entries: listValue(view.entries),
      sources: listValue(view.sources),
    })),
  calendarIcsUrl: (query: CalendarQuery = {}) => `${basePath}/calendar.ics${calendarParams(query)}`,
  explore: (region: string, signal?: AbortSignal) => request<Explore>(`/explore?region=${encodeURIComponent(region)}`, { signal }),
  title: (mediaType: 'movie' | 'tv', imdbId: string, signal?: AbortSignal) =>
    request<TitleView>(`/explore/title?type=${mediaType}&imdb=${encodeURIComponent(imdbId)}`, { signal }),
  exploreTitle: (mediaType: 'movie' | 'tv', tmdbId: number, signal?: AbortSignal) => request<TitleView>(`/explore/title?type=${mediaType}&tmdb=${tmdbId}`, { signal }),
  addOptions: (signal?: AbortSignal) => request<AddOptions>('/explore/add-options', { signal }),
  titleRows: (mediaType: 'movie' | 'tv', tmdbId: number, signal?: AbortSignal) => request<ExploreRow[]>(`/explore/title/rows?type=${mediaType}&tmdb=${tmdbId}`, { signal }),
  exploreAcquire: (input: ExploreAcquireInput) => request<ExploreCard>('/explore', { method: 'POST', body: input }),
  aiSettings: (signal?: AbortSignal) => request<AISettingsView>('/ai/config', { signal }),
  saveAISettings: (settings: AISettingsView) => request<AISettingsView>('/ai/config', { method: 'PUT', body: settings }),
  testAI: () => request<AITestResult>('/ai/test', { method: 'POST', body: {} }),
  aiModels: async (signal?: AbortSignal) => {
    const result = await request<{ models: string[] | null }>('/ai/models', { signal })
    return listValue(result?.models)
  },
  recommendations: async (signal?: AbortSignal): Promise<RecommendationList> => {
    const result = await request<RecommendationList>('/recommendations', { signal })
    return {
      recommendations: listValue(result?.recommendations),
      types: listValue(result?.types),
      canApprove: Boolean(result?.canApprove),
      permissions: permissionValue(result?.permissions),
    }
  },
  generate: (input: RecommendationInput) => request<Recommendation>('/recommendations', { method: 'POST', body: input }),
  accept: (id: string, input: AcceptInput) =>
    request<AcceptResult>(`/recommendations/${encodeURIComponent(id)}/accept`, { method: 'POST', body: input }),
}

// Approvers pick a profile and root from the movie and TV configuration, which stay owned by those pages.
export type ExploreCard = {
  mediaType: 'movie' | 'tv'
  tmdbId: number
  imdbId?: string
  title: string
  year?: number
  overview: string
  poster: string
  backdrop: string
  rating: number
  libraryId?: string
  libraryStatus?: string
  progress?: number
  requestId?: string
  requestStatus?: RequestStatus
  requestNote?: string
}

export type ExploreRow = { id: string; title: string; cards: ExploreCard[] }

// Adds follow the library defaults unless they name a profile, folder, or monitoring; manual adds leave the release to the caller.
export type ExploreAcquireInput = {
  mediaType: 'movie' | 'tv'
  tmdbId: number
  action: 'add' | 'request'
  profileId?: string
  rootId?: string
  monitored?: boolean
  monitorMode?: string
  search?: 'auto' | 'manual'
}

// TMDB extras for a title page; its related-title rows load separately, and rows TMDB could not fill are absent.
// metadata and card describe the title itself for Explore title pages, which have no library entry.
export type TitleView = {
  tmdbId: number
  metadata: Title
  card: ExploreCard
  tagline: string
  logo: string
  backdrop: string
  studio: string
  keywords: string[]
  trailers: { key: string; name: string; type: string }[]
  people: { id: number; name: string; role: string; photo: string }[]
  seasons: { number: number; name: string }[]
  permissions: Permissions
}

export type Explore = { rows: ExploreRow[]; region: string; permissions: Permissions }

export type AddOptions = { profiles: Pick<MovieProfile, 'id' | 'name'>[]; movieRoots: RootFolder[]; tvRoots: RootFolder[] }

export type ApproverOptions = { profiles: MovieProfile[]; movieRoots: RootFolder[]; tvRoots: RootFolder[] }

export async function approverOptions(signal?: AbortSignal): Promise<ApproverOptions> {
  const [profiles, movieConfig, tvConfig] = await Promise.all([
    moviesApi.profiles(signal).catch(() => []),
    moviesApi.config(signal).catch(() => null),
    tvApi.config(signal).catch(() => null),
  ])
  return {
    profiles,
    movieRoots: movieConfig?.rootFolders ?? [],
    tvRoots: tvConfig?.rootFolders ?? [],
  }
}

const requestBadges: Partial<Record<RequestStatus, { label: string; variant: 'success' | 'info' | 'warning' | 'neutral' }>> = {
  pending: { label: 'Requested', variant: 'warning' },
  approving: { label: 'Being added', variant: 'info' },
  approved: { label: 'Approved', variant: 'info' },
  available: { label: 'Available', variant: 'success' },
  rejected: { label: 'Declined', variant: 'neutral' },
}

// How the caller's own request for a title reads on its Explore card and title page; an approving request with a note failed to add.
export const requestBadge = (card: Pick<ExploreCard, 'requestStatus' | 'requestNote'>) =>
  card.requestStatus === 'approving' && card.requestNote ? ({ label: 'Adding failed', variant: 'warning' } as const) : card.requestStatus ? requestBadges[card.requestStatus] : undefined

// The line under a requester's title actions or on their card: why it was declined, or why adding it failed.
export function requestNoteLine(card: Pick<ExploreCard, 'requestStatus' | 'requestNote'>) {
  if (!card.requestNote) return ''
  if (card.requestStatus === 'rejected') return `Declined: ${card.requestNote}`
  return card.requestStatus === 'approving' ? `Adding failed: ${sentence(card.requestNote)}. Retrying automatically.` : ''
}

export function mediaTypeLabel(type: string) {
  return type === 'movie' ? 'Movie' : type === 'tv' ? 'TV' : type === 'music' ? 'Music' : type
}

// Backend messages arrive lower-case; shown on their own they read as sentences.
export const sentence = (text = '') => text.charAt(0).toUpperCase() + text.slice(1)

export type DisplayState = Status & { detail?: string; progress?: number | null }

// Request status in the shared vocabulary; approved requests report their delivery instead.
export function requestState(request: MediaRequest, canApprove: boolean): DisplayState {
  const delivery = { ...request.delivery, message: sentence(request.delivery.message) }
  switch (request.status) {
    case 'pending':
      return {
        label: canApprove ? 'Needs review' : 'Waiting for review',
        tone: 'neutral',
        detail: delivery.phase === 'failed' && delivery.message ? `Last approval failed: ${delivery.message}` : undefined,
      }
    case 'approving':
      return delivery.message
        ? { label: 'Approval failed', tone: 'destructive', detail: `${delivery.message}. Retrying automatically.` }
        : { label: canApprove ? 'Approving' : 'Being added', tone: 'signal', live: true }
    case 'available':
      return { label: 'Available', tone: 'success' }
    case 'rejected':
      return { label: 'Declined', tone: 'neutral' }
    case 'cancelled':
      return { label: 'Cancelled', tone: 'faint' }
  }
  const percent = typeof delivery.progress === 'number' ? Math.round(Math.min(1, Math.max(0, delivery.progress)) * 100) : null
  switch (delivery.phase) {
    case 'downloading':
      return { label: percent === null ? 'Downloading' : `Downloading ${percent}%`, tone: 'signal', live: true, progress: percent }
    case 'importing':
      return { label: 'Importing', tone: 'signal', live: true, progress: null }
    case 'searching':
      return { label: 'Searching', tone: 'neutral' }
    case 'failed':
      return { label: 'Failed', tone: 'destructive', detail: delivery.message }
    case 'paused':
      return { label: 'Paused', tone: 'neutral' }
    case 'cancelled':
      return { label: 'Download cancelled', tone: 'faint', detail: delivery.message }
    case 'unmonitored':
      return { label: 'Unmonitored', tone: 'faint' }
    case 'removed':
      return { label: 'Removed', tone: 'faint', detail: delivery.message }
    default:
      return { label: 'Approved', tone: 'neutral' }
  }
}

// Calendar statuses in the shared vocabulary; a wanted title that is not out yet is coming soon, not missing.
export function calendarState(entry: CalendarEntry, today: string): DisplayState | null {
  switch (entry.status) {
    case 'available':
      return { label: 'Downloaded', tone: 'faint' }
    case 'cutoff-unmet':
      return { label: 'Upgrade wanted', tone: 'info' }
    case 'downloading':
      return { label: 'Downloading', tone: 'signal', live: true }
    case 'importing':
      return { label: 'Importing', tone: 'signal', live: true }
    case 'failed':
      return { label: 'Failed', tone: 'destructive' }
    case 'import-failed':
      return { label: 'Import failed', tone: 'destructive' }
    case 'unmonitored':
      return { label: 'Unmonitored', tone: 'faint' }
    case 'wanted':
    case 'missing':
      return entry.date.slice(0, 10) > today ? { label: 'Coming soon', tone: 'neutral' } : { label: 'Missing', tone: 'signal' }
    default:
      return null
  }
}

// Loads data for a key and keeps the last result on screen while the key changes, a reload runs, or a poll refreshes it.
// Polls only while the tab is visible and refreshes as soon as it becomes visible again.
export function useLive<T>(key: string, load: (signal: AbortSignal) => Promise<T>, pollMs = 0) {
  const [state, setState] = useState<{ key: string; data: T | null; error: string }>({ key: '', data: null, error: '' })
  const [tick, setTick] = useState(0)
  const fetchData = useEffectEvent(load)
  useEffect(() => {
    const controller = new AbortController()
    fetchData(controller.signal).then(
      (data) => setState({ key, data, error: '' }),
      (cause) => {
        if (!controller.signal.aborted) setState((current) => ({ ...current, key, error: errorMessage(cause) }))
      },
    )
    return () => controller.abort()
  }, [key, tick])
  useEffect(() => {
    if (!pollMs) return
    const refresh = () => {
      if (!document.hidden) setTick((value) => value + 1)
    }
    const timer = window.setInterval(refresh, pollMs)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [pollMs])
  const reload = useCallback(() => setTick((value) => value + 1), [])
  const update = useCallback((change: (data: T) => T) => setState((current) => (current.data === null ? current : { ...current, data: change(current.data) })), [])
  // An error belongs to the key that failed, so it never lingers over the next key while that loads.
  const error = state.key === key ? state.error : ''
  return { data: state.data, error, loading: state.data === null && !error, stale: state.key !== key, reload, update }
}

// displayName keeps internal account IDs out of the interface and marks the caller as You.
export function displayName(id: string, name: string, currentUserId: string | null, fallback: string) {
  if (!id) return ''
  if (currentUserId && id === currentUserId) return 'You'
  return name || fallback
}

export function relativeAge(value: string) {
  const elapsed = Date.now() - Date.parse(value)
  if (!Number.isFinite(elapsed)) return ''
  const minutes = Math.max(0, Math.floor(elapsed / 60_000))
  if (minutes < 1) return 'just now'
  if (minutes < 60) return `${minutes}m ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days}d ago`
  return `${Math.floor(days / 30)}mo ago`
}

export function isoDay(date: Date) {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

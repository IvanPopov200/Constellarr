import { useCallback, useEffect, useEffectEvent, useState } from 'react'
import type * as Types from '@api/types'
import { errorMessage, request } from '@/lib/api'
import type { Status } from '@/components/ui/status'

const basePath = '/api/v1'

export type MediaType = 'movie' | 'tv' | 'music'

export type Permissions = Types.DiscoveryPermissions
export type RequestStatus = 'pending' | 'approving' | 'approved' | 'rejected' | 'cancelled' | 'available'
export type Delivery = Types.DiscoveryDelivery
export type MediaRequest = Types.DiscoveryRequest
export type RequestEvent = Types.DiscoveryEvent
export type RequestComment = Types.DiscoveryComment
export type RequestList = Types.DiscoveryList
export type RequestDetail = Types.DiscoveryDetail
export type CreateRequestInput = Types.DiscoveryCreateInput
export type DiscoverResult = Types.DiscoveryDiscoverResult
export type ApproveInput = Types.DiscoveryApproveInput
export type CalendarSourceKind = Types.DiscoveryCalendarSource
export type CalendarEntry = Types.DiscoveryCalendarEntry
export type CalendarView = Types.DiscoveryCalendarView
export type AISettingsView = Types.AiConfig
export type AITestResult = Types.AiTestResult
export type RecommendationCandidate = Types.DiscoveryCandidate
export type Recommendation = Types.DiscoveryRecommendation
export type RecommendationList = Types.DiscoveryRecommendationList
export type RecommendationInput = Types.DiscoveryRecommendationInput
export type AcceptInput = Types.DiscoveryAcceptInput
export type AcceptResult = Types.DiscoveryAcceptResult
export type AIStatus = Types.DiscoveryAIStatus
export type TailoredView = Types.DiscoveryTailoredView
export type WatchTonightInput = Types.DiscoveryWatchTonightInput
export type WatchTonightPick = Types.DiscoveryWatchTonightPick
export type WatchTonightResult = Types.DiscoveryWatchTonightResult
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
  listRequests: async (signal?: AbortSignal, filter?: Record<string, string>): Promise<RequestList> => {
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
    request<Types.DiscoveryDiscover>(`/requests/discover?type=${encodeURIComponent(mediaType)}&q=${encodeURIComponent(query)}`, { signal }),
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
  exploreSearch: (query: string, mediaType?: 'movie' | 'tv', signal?: AbortSignal) => {
    const params = new URLSearchParams({ q: query })
    if (mediaType) params.set('type', mediaType)
    return request<ExploreSearch>(`/explore/search?${params}`, { signal })
  },
  title: (mediaType: 'movie' | 'tv', imdbId: string, signal?: AbortSignal) =>
    request<TitleView>(`/explore/title?type=${mediaType}&imdb=${encodeURIComponent(imdbId)}`, { signal }),
  exploreTitle: (mediaType: 'movie' | 'tv', tmdbId: number, signal?: AbortSignal) => request<TitleView>(`/explore/title?type=${mediaType}&tmdb=${tmdbId}`, { signal }),
  addOptions: (signal?: AbortSignal) => request<AddOptions>('/explore/add-options', { signal }),
  titleRows: (mediaType: 'movie' | 'tv', tmdbId: number, signal?: AbortSignal) => request<ExploreRow[]>(`/explore/title/rows?type=${mediaType}&tmdb=${tmdbId}`, { signal }),
  exploreAcquire: (input: ExploreAcquireInput) => request<ExploreCard>('/explore', { method: 'POST', body: input }),
  aiSettings: (signal?: AbortSignal) => request<AISettingsView>('/ai/config', { signal }),
  aiStatus: (signal?: AbortSignal) => request<AIStatus>('/ai/status', { signal }),
  saveAISettings: (settings: AISettingsView) => request<AISettingsView>('/ai/config', { method: 'PUT', body: settings }),
  testAI: () => request<AITestResult>('/ai/test', { method: 'POST', body: {} }),
  aiModels: async (signal?: AbortSignal) => {
    const result = await request<{ models: string[] | null }>('/ai/models', { signal })
    return listValue(result?.models)
  },
  exploreTailored: async (signal?: AbortSignal): Promise<TailoredView> => {
    const result = await request<TailoredView>('/explore/tailored', { signal })
    return {
      recommendation: result?.recommendation ?? null,
      aiConfigured: Boolean(result?.aiConfigured),
      refreshing: Boolean(result?.refreshing),
      signals: listValue(result?.signals),
      permissions: permissionValue(result?.permissions),
    }
  },
  refreshExploreTailored: async (): Promise<TailoredView> => {
    const result = await request<TailoredView>('/explore/tailored/refresh', { method: 'POST', body: {} })
    return {
      recommendation: result?.recommendation ?? null,
      aiConfigured: Boolean(result?.aiConfigured),
      refreshing: Boolean(result?.refreshing),
      signals: listValue(result?.signals),
      permissions: permissionValue(result?.permissions),
    }
  },
  musicRecommendations: async (signal?: AbortSignal): Promise<TailoredView> => {
    const result = await request<TailoredView>('/music/recommendations', { signal })
    return {
      recommendation: result?.recommendation ?? null,
      aiConfigured: Boolean(result?.aiConfigured),
      refreshing: Boolean(result?.refreshing),
      signals: listValue(result?.signals),
      permissions: permissionValue(result?.permissions),
    }
  },
  refreshMusicRecommendations: async (): Promise<TailoredView> => {
    const result = await request<TailoredView>('/music/recommendations/refresh', { method: 'POST', body: {} })
    return {
      recommendation: result?.recommendation ?? null,
      aiConfigured: Boolean(result?.aiConfigured),
      refreshing: Boolean(result?.refreshing),
      signals: listValue(result?.signals),
      permissions: permissionValue(result?.permissions),
    }
  },
  watchTonight: async (input: WatchTonightInput, signal?: AbortSignal): Promise<WatchTonightResult> => {
    const result = await request<WatchTonightResult>('/home/watch-tonight', { method: 'POST', body: input, signal })
    return {
      picks: listValue(result?.picks),
      model: result?.model ?? '',
      unwatchedOnly: Boolean(result?.unwatchedOnly),
      poolSize: result?.poolSize ?? 0,
    }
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
  dismiss: (id: string, candidate: number) =>
    request<Recommendation>(`/recommendations/${encodeURIComponent(id)}/dismiss`, { method: 'POST', body: { candidate } }),
}

export type ExploreCard = Types.DiscoveryExploreCard
export type ExploreRow = Types.DiscoveryExploreRow
// Adds follow the library defaults unless they name a profile, folder, or monitoring; manual adds leave the release to the caller.
export type ExploreAcquireInput = Types.DiscoveryExploreInput
// TMDB extras for a title page; its related-title rows load separately, and rows TMDB could not fill are absent.
export type TitleView = Types.DiscoveryTitleView
export type Explore = Types.DiscoveryExplore
export type ExploreSearch = Types.DiscoveryExploreSearch
export type AddOptions = Types.DiscoveryAddOptions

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

// Names the seasons a series request asks for; no seasons is the whole series.
export const seasonsLabel = (seasons?: number[] | null) =>
  !seasons?.length ? 'Whole series' : seasons.length === 1 ? `Season ${seasons[0]}` : `Seasons ${seasons.join(', ')}`

export function mediaTypeLabel(type: string) {
  return type === 'movie' ? 'Movie' : type === 'tv' ? 'TV' : type === 'music' ? 'Music' : type
}

const releaseLabels: Record<NonNullable<CalendarEntry['release']>, string> = {
  cinema: 'Cinema',
  digital: 'Digital',
  physical: 'Physical',
}

export function calendarReleaseLabel(release?: CalendarEntry['release']) {
  return release ? (releaseLabels[release] ?? '') : ''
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

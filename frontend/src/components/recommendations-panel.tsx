import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { CheckCircle2, HelpCircle, Plus, RefreshCw, Sparkles, WandSparkles } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, LoadingState, Skeleton, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { SectionHeader } from '@/components/ui/page'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { MediaBadge } from '@/components/requests-shared'
import { mediaStyles, posterAspect } from '@/components/requests-media'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import {
  approverOptions,
  discoveryApi,
  mediaTypeLabel,
  relativeAge,
  type ApproverOptions,
  type MediaType,
  type Permissions,
  type Recommendation,
  type RecommendationCandidate,
} from '@/lib/discovery-api'
import { cn } from 'cn'

export function RecommendationsPanel() {
  const { can } = useAuth()
  const canReadSettings = can('settings.read')
  const [history, setHistory] = useState<Recommendation[]>([])
  const [types, setTypes] = useState<MediaType[]>([])
  const [permissions, setPermissions] = useState<Permissions>({ approve: false, requestsWrite: false, libraryWrite: false })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState('')
  const [mediaType, setMediaType] = useState('any')
  const [useHistory, setUseHistory] = useState(true)
  const [titles, setTitles] = useState('')
  const [genres, setGenres] = useState('')
  const [count, setCount] = useState(5)
  const [latest, setLatest] = useState<Recommendation | null>(null)
  const [options, setOptions] = useState<ApproverOptions>({ profiles: [], movieRoots: [], tvRoots: [] })
  const [profileId, setProfileId] = useState('')
  const [rootId, setRootId] = useState('')
  // Only people who can read settings can tell whether a provider is set up; everyone else sees the form.
  const [providerReady, setProviderReady] = useState<boolean | null>(null)

  const reload = useCallback(async () => {
    try {
      const loaded = await discoveryApi.recommendations()
      setHistory(loaded.recommendations ?? [])
      setTypes(loaded.types ?? [])
      setPermissions(loaded.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false })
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
      .recommendations(controller.signal)
      .then((loaded) => {
        setHistory(loaded.recommendations ?? [])
        setTypes(loaded.types ?? [])
        setPermissions(loaded.permissions ?? { approve: false, requestsWrite: false, libraryWrite: false })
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

  useEffect(() => {
    if (!canReadSettings) return
    const controller = new AbortController()
    discoveryApi
      .aiSettings(controller.signal)
      .then((settings) => setProviderReady(Boolean(settings.baseURL && settings.model)))
      .catch(() => undefined)
    return () => controller.abort()
  }, [canReadSettings])

  useEffect(() => {
    if (!permissions.libraryWrite) return
    const controller = new AbortController()
    approverOptions(controller.signal).then(setOptions).catch(() => undefined)
    return () => controller.abort()
  }, [permissions.libraryWrite])

  async function generate(event: FormEvent) {
    event.preventDefault()
    setBusy('generate')
    setError('')
    setNotice('')
    try {
      const recommendation = await discoveryApi.generate({
        mediaType,
        useHistory,
        titles: titles.split(',').map((value) => value.trim()).filter(Boolean),
        genres: genres.split(',').map((value) => value.trim()).filter(Boolean),
        count,
      })
      setLatest(recommendation)
      setNotice(
        recommendation.candidates && recommendation.candidates.length > 0
          ? 'Suggestions ready. Accept one to request it or add it to the library.'
          : 'The model returned no usable candidates. Adjust the taste summary and try again.',
      )
      await reload()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  async function accept(recommendation: Recommendation, candidate: RecommendationCandidate, index: number, action: 'request' | 'add') {
    setBusy(`${recommendation.id}-${index}-${action}`)
    setError('')
    setNotice('')
    try {
      const result = await discoveryApi.accept(recommendation.id, {
        candidate: index,
        action,
        profileId: profileId || undefined,
        rootId: rootId || undefined,
        monitored: false,
      })
      const label = candidate.title
      setNotice(
        action === 'add'
          ? `Added ${label} to the library for manual selection. Open it to choose a release; nothing has been queued.`
          : result.request?.status === 'available'
            ? `${label} is already in the library.`
            : `Requested ${label}. Track it on the Requests page.`,
      )
      if (latest?.id === recommendation.id) setLatest(result.recommendation)
      await reload()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy('')
    }
  }

  const mediaOptions = types.length > 0 ? types : (['movie', 'tv'] as MediaType[])
  const showForm = providerReady !== false

  return (
    <div className="space-y-6">
      {providerReady === false && (
        <Callout
          tone="warning"
          title="No AI provider is configured"
          action={
            canReadSettings && (
              <Button asChild size="sm" variant="outline">
                <a href="#connections">Open Connections</a>
              </Button>
            )
          }
        >
          Recommendations need an OpenAI-compatible endpoint. Add its address and model under Settings → Connections.
        </Callout>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
      {notice && <Callout tone="success">{notice}</Callout>}

      <div className={cn('grid gap-8', showForm && 'lg:grid-cols-[minmax(0,23rem)_minmax(0,1fr)] lg:items-start')}>
        {showForm && (
          <Card>
            <CardHeader>
              <CardTitle>
                <Sparkles aria-hidden="true" />
                Your taste
              </CardTitle>
              <CardDescription>
                Name a few titles and genres you like, separated by commas, up to 10 each. Every suggestion is checked
                against the metadata provider, and unconfirmed titles are marked as unverified.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form className="space-y-4" onSubmit={generate}>
                <div className="space-y-1.5">
                  <p className="text-[13px] font-semibold text-foreground/90">Media type</p>
                  <Segmented
                    label="Media type"
                    value={mediaType}
                    onChange={setMediaType}
                    options={[
                      { value: 'any', label: 'Any' },
                      ...mediaOptions.map((type) => ({ value: type, label: mediaTypeLabel(type), icon: mediaStyles[type].icon })),
                    ]}
                  />
                </div>
                <Field label="Titles you like">
                  <Textarea value={titles} onChange={(event) => setTitles(event.target.value)} rows={2} className="min-h-0" placeholder="The Matrix, Dune" />
                </Field>
                <Field label="Genres">
                  <Input value={genres} onChange={(event) => setGenres(event.target.value)} placeholder="Science Fiction, Thriller" />
                </Field>
                <Field label="Suggestions" aside={<span className="text-xs text-muted-foreground">1 to 10</span>}>
                  <Input type="number" min={1} max={10} value={count} onChange={(event) => setCount(Number(event.target.value) || 1)} className="w-24" />
                </Field>
                <Switch
                  id="use-history"
                  label="Use my request history"
                  description="Only your own requests are summarized; other users' data never leaves the server."
                  checked={useHistory}
                  onChange={setUseHistory}
                />
                {permissions.libraryWrite && (
                  <Disclosure title="Direct adds" description="Profile and folder used by Add to library.">
                    <div className="space-y-4">
                      <Field label="Quality profile" hint="Used when you add a suggestion straight to the library.">
                        <Select value={profileId} onChange={(event) => setProfileId(event.target.value)} className="pointer-coarse:h-11">
                          <option value="">Library default</option>
                          {options.profiles.map((profile) => (
                            <option key={profile.id} value={profile.id}>
                              {profile.name}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <Field label="Root folder">
                        <Select value={rootId} onChange={(event) => setRootId(event.target.value)} className="pointer-coarse:h-11">
                          <option value="">Library default</option>
                          {[...options.movieRoots, ...options.tvRoots].map((root) => (
                            <option key={root.id} value={root.id}>
                              {root.path}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <p className="text-xs text-muted-foreground">
                        Titles are added for manual selection. Open a title to choose a release or enable automatic downloads.
                      </p>
                    </div>
                  </Disclosure>
                )}
                <Button type="submit" className="w-full" disabled={busy !== ''}>
                  {busy === 'generate' ? <Spinner className="text-current" /> : <WandSparkles data-icon="inline-start" />}
                  Suggest titles
                </Button>
                <p className="text-center text-xs text-muted-foreground">
                  {canReadSettings ? (
                    <>
                      Configure the AI provider in <a className="text-foreground underline underline-offset-4" href="#connections">Connections</a>.
                    </>
                  ) : (
                    'An administrator configures the AI provider for your server.'
                  )}
                </p>
              </form>
            </CardContent>
          </Card>
        )}

        <div className="min-w-0 space-y-8">
          {busy === 'generate' && (
            <section className="space-y-4" aria-busy="true">
              <p role="status" className="sr-only">Asking the model for suggestions…</p>
              <Skeleton className="h-5 w-40" />
              <div className="grid gap-4 xl:grid-cols-2">
                {[0, 1, 2, 3].map((tile) => (
                  <Skeleton key={tile} className="h-40 rounded-xl" />
                ))}
              </div>
            </section>
          )}

          {busy !== 'generate' && latest && (
            <section className="space-y-4">
              <SectionHeader title="Suggestions" description={`${latest.model} · ${relativeAge(latest.createdAt)}`} />
              {(latest.warnings ?? []).map((warning) => (
                <Callout key={warning} tone="warning">{warning}</Callout>
              ))}
              {(latest.candidates ?? []).length === 0 && (
                <EmptyState compact icon={Sparkles} title="No usable candidates" description="The model returned nothing that could be matched. Adjust the taste summary and try again." />
              )}
              <ul className="grid gap-4 xl:grid-cols-2">
                {(latest.candidates ?? []).map((candidate, index) => (
                  <CandidateCard
                    key={`${candidate.title}-${index}`}
                    candidate={candidate}
                    index={index}
                    busy={busy}
                    permissions={permissions}
                    recommendationId={latest.id}
                    onAccept={(action) => void accept(latest, candidate, index, action)}
                  />
                ))}
              </ul>
            </section>
          )}

          {busy !== 'generate' && !latest && showForm && (
            <EmptyState
              icon={Sparkles}
              title="No suggestions yet"
              description="Describe what you like on the left and the model will suggest titles you can request or add to the library."
            />
          )}

          <section className="space-y-4">
            <SectionHeader
              title="Recent runs"
              action={
                history.length > 0 && (
                  <Button size="sm" variant="ghost" onClick={() => void reload()} disabled={loading}>
                    {loading ? <Spinner className="text-current" /> : <RefreshCw data-icon="inline-start" />}
                    Refresh
                  </Button>
                )
              }
            />
            {loading && history.length === 0 && <LoadingState>Loading recommendations…</LoadingState>}
            {history.length === 0 && !loading && <EmptyState compact title="No recommendation runs yet" />}
            {history.length > 0 && (
              <Card className="gap-0 py-0">
                <ul className="divide-y divide-border">
                  {history.slice(0, 5).map((recommendation) => (
                    <li key={recommendation.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
                      <div className="min-w-0">
                        <p className="truncate text-sm font-semibold">
                          {recommendation.input.genres?.length
                            ? recommendation.input.genres.join(', ')
                            : recommendation.input.titles?.join(', ') || 'Request history'}
                        </p>
                        <p className="text-xs text-muted-foreground">
                          {recommendation.model} · {relativeAge(recommendation.createdAt)} · {recommendation.candidates?.length ?? 0} candidates
                        </p>
                      </div>
                      <div className="flex items-center gap-2">
                        {recommendation.acceptedAction === 'add' && <Badge variant="success">Added to library</Badge>}
                        {recommendation.acceptedAction === 'request' && <Badge variant="info">Requested</Badge>}
                        <Button size="sm" variant="ghost" onClick={() => setLatest(recommendation)}>
                          View
                        </Button>
                      </div>
                    </li>
                  ))}
                </ul>
              </Card>
            )}
          </section>
        </div>
      </div>
    </div>
  )
}

// Runs store no artwork, so verified titles borrow the metadata poster proxy.
function candidatePoster(candidate: RecommendationCandidate) {
  if (candidate.poster) return candidate.poster
  return candidate.verified && candidate.provider === 'omdb' ? `/api/v1/movie-poster?imdbId=${encodeURIComponent(candidate.providerId)}` : ''
}

function CandidateCard({ candidate, recommendationId, index, busy, permissions, onAccept }: {
  candidate: RecommendationCandidate
  recommendationId: string
  index: number
  busy: string
  permissions: Permissions
  onAccept: (action: 'request' | 'add') => void
}) {
  const actionBusy = (action: 'request' | 'add') => busy === `${recommendationId}-${index}-${action}`
  const addBusy = actionBusy('add')
  const requestBusy = actionBusy('request')
  const canAct = permissions.requestsWrite || permissions.libraryWrite
  return (
    <li>
      <Card size="sm" className="h-full">
        <CardContent className="h-full gap-4">
          <div className="flex gap-4">
            <Poster
              src={candidatePoster(candidate)}
              title={candidate.title}
              kind={candidate.mediaType}
              className={cn('w-20 shrink-0 self-start rounded-lg ring-1 ring-white/[0.08] sm:w-24', posterAspect(candidate.mediaType))}
            />
            <div className="min-w-0 flex-1 space-y-2">
              <h3 className="text-[14.5px] leading-snug font-semibold">
                {candidate.title}
                {candidate.year > 0 && <span className="ml-2 font-normal text-muted-foreground tabular-nums">{candidate.year}</span>}
              </h3>
              <p className="flex flex-wrap items-center gap-2">
                <MediaBadge type={candidate.mediaType} />
                {candidate.verified ? (
                  <Badge variant="success" title={`Confirmed as ${candidate.providerId} by ${candidate.provider || 'the metadata provider'}`}>
                    <CheckCircle2 aria-hidden="true" />
                    Verified
                  </Badge>
                ) : (
                  <Badge variant="warning">
                    <HelpCircle aria-hidden="true" />
                    Unverified
                  </Badge>
                )}
              </p>
              {candidate.reason && <p className="text-[13px] leading-relaxed text-muted-foreground">{candidate.reason}</p>}
              {!candidate.verified && candidate.verification && <p className="text-xs text-faint-foreground">{candidate.verification}</p>}
            </div>
          </div>
          {(candidate.accepted || canAct) && (
            <div className="mt-auto flex flex-wrap items-center gap-2">
              {candidate.accepted ? (
                <Badge variant="success">Accepted</Badge>
              ) : (
                <>
                  {permissions.requestsWrite && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!candidate.verified || requestBusy}
                      title={candidate.verified ? undefined : 'Only titles confirmed by the metadata provider can be requested.'}
                      onClick={() => onAccept('request')}
                    >
                      {requestBusy ? <Spinner className="text-current" /> : <Plus data-icon="inline-start" />}
                      Request
                    </Button>
                  )}
                  {permissions.libraryWrite && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!candidate.verified || addBusy}
                      title={candidate.verified ? undefined : 'Only titles confirmed by the metadata provider can be added.'}
                      onClick={() => onAccept('add')}
                    >
                      {addBusy ? <Spinner className="text-current" /> : <Plus data-icon="inline-start" />}
                      Add to library
                    </Button>
                  )}
                </>
              )}
            </div>
          )}
        </CardContent>
      </Card>
    </li>
  )
}

import { useId, useRef, useState, type FormEvent } from 'react'
import { XIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { fieldControl } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { SectionHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { MediaKind, Thumb } from '@/components/requests-shared'
import { libraryHref } from '@/components/requests-media'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { exploreHref } from '@/lib/navigation'
import {
  approverOptions,
  discoveryApi,
  mediaTypeLabel,
  relativeAge,
  useLive,
  type Permissions,
  type Recommendation,
  type RecommendationCandidate,
} from '@/lib/discovery-api'

const noPermissions = { approve: false, requestsWrite: false, libraryWrite: false }
const noOptions = { profiles: [], movieRoots: [], tvRoots: [] }
const kindLabels: Record<string, string> = { any: 'All types', movie: 'Movies', tv: 'TV', music: 'Music' }

type Outcome = { action: 'request' | 'add'; href: string }

export function RecommendationsPanel() {
  const { can } = useAuth()
  const canReadSettings = can('settings.read')
  const runs = useLive('recommendations', discoveryApi.recommendations)
  // Only settings readers can see whether a provider exists; everyone else finds out when they ask.
  const ai = useLive(`ai-config-${canReadSettings}`, (signal) => (canReadSettings ? discoveryApi.aiSettings(signal) : Promise.resolve(null)))
  const permissions = runs.data?.permissions ?? noPermissions
  const options = useLive(`direct-add-${permissions.libraryWrite}`, (signal) => (permissions.libraryWrite ? approverOptions(signal) : Promise.resolve(noOptions)))
  const [mediaType, setMediaType] = useState('any')
  const [titles, setTitles] = useState<string[]>([])
  const [genres, setGenres] = useState<string[]>([])
  const [count, setCount] = useState('5')
  const [useHistory, setUseHistory] = useState(true)
  const [profileId, setProfileId] = useState('')
  const [movieRootId, setMovieRootId] = useState('')
  const [tvRootId, setTvRootId] = useState('')
  const [generating, setGenerating] = useState(false)
  const [generateError, setGenerateError] = useState('')
  const [shown, setShown] = useState<Recommendation | null>(null)
  const [accepting, setAccepting] = useState('')
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({})
  const results = useRef<HTMLDivElement>(null)

  const history = runs.data?.recommendations ?? []
  const types = runs.data?.types?.length ? runs.data.types : ['movie', 'tv']
  // A failed config read counts as configured; asking for suggestions then reports the provider error next to the button.
  const configured = !canReadSettings || ai.error ? true : ai.data ? Boolean(ai.data.baseURL && ai.data.model) : null
  const motion = () => (window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth')

  async function generate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    // Text still in a token field counts, so nobody loses a title they forgot to confirm.
    const form = new FormData(event.currentTarget)
    const pending = (name: string) => String(form.get(name) ?? '').trim()
    const titleList = [...titles, pending('title')].filter(Boolean)
    const genreList = [...genres, ...pending('genre').split(',')].map((value) => value.trim()).filter(Boolean)
    setGenerating(true)
    setGenerateError('')
    // Below the two-column layout the results sit under a tall form, so bring them into view.
    if (!window.matchMedia('(min-width: 64rem)').matches) results.current?.scrollIntoView({ block: 'start', behavior: motion() })
    try {
      const recommendation = await discoveryApi.generate({ mediaType, useHistory, titles: titleList, genres: genreList, count: Number(count) })
      setTitles(titleList)
      setGenres(genreList)
      setShown(recommendation)
      runs.update((list) => ({ ...list, recommendations: [recommendation, ...(list.recommendations ?? [])] }))
    } catch (cause) {
      setGenerateError(errorMessage(cause))
    } finally {
      setGenerating(false)
    }
  }

  async function accept(recommendation: Recommendation, candidate: RecommendationCandidate, index: number, action: 'request' | 'add') {
    const key = `${recommendation.id}-${index}`
    setAccepting(`${key}-${action}`)
    try {
      const result = await discoveryApi.accept(recommendation.id, {
        candidate: index,
        action,
        profileId: profileId || undefined,
        rootId: (candidate.mediaType === 'tv' ? tvRootId : candidate.mediaType === 'movie' ? movieRootId : '') || undefined,
        monitored: false,
      })
      // Requests are followed on the title's page, which music does not have.
      const href = action === 'add' ? libraryHref(candidate.mediaType, result.libraryId ?? '') : candidate.mediaType === 'music' ? '' : exploreHref(candidate.mediaType, candidate.providerId)
      setOutcomes((current) => ({ ...current, [key]: { action, href } }))
      setShown((current) => (current?.id === recommendation.id ? result.recommendation : current))
      runs.update((list) => ({ ...list, recommendations: (list.recommendations ?? []).map((item) => (item.id === recommendation.id ? result.recommendation : item)) }))
    } catch (cause) {
      toast(`${candidate.title}: ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setAccepting('')
    }
  }

  function view(recommendation: Recommendation) {
    setShown(recommendation)
    setMediaType(recommendation.input.mediaType || 'any')
    setTitles(recommendation.input.titles ?? [])
    setGenres(recommendation.input.genres ?? [])
    setUseHistory(recommendation.input.useHistory)
    setCount(String(recommendation.input.count))
    window.scrollTo({ top: 0, behavior: motion() })
  }

  if (runs.error && !runs.data) return <ErrorNote onRetry={runs.reload}>{runs.error}</ErrorNote>
  if (runs.loading || configured === null) return <ResultsSkeleton />

  const historyList = history.length > 0 && (
    <section className="space-y-3">
      <SectionHeader title="Recent" />
      <List>
        {history.slice(0, 8).map((recommendation) => (
          <ListRow
            key={recommendation.id}
            onClick={() => view(recommendation)}
            className={cn(shown?.id === recommendation.id && 'bg-foreground/[0.05]')}
            title={summary(recommendation)}
            subtitle={`${kindLabels[recommendation.input.mediaType] ?? 'Any'} · ${recommendation.candidates?.length ?? 0} titles · ${relativeAge(recommendation.createdAt)}`}
            trailing={shown?.id === recommendation.id ? <span className="text-[12.5px] text-muted-foreground">Showing</span> : undefined}
            chevron={shown?.id !== recommendation.id}
          />
        ))}
      </List>
    </section>
  )

  if (!configured) {
    return (
      <div className="space-y-10">
        <EmptyState
          className="py-2 sm:py-4"
          title="Connect an AI provider"
          description="Add an OpenAI-compatible endpoint and model in Connections to get suggestions."
          action={
            <Button asChild variant="outline">
              <a href="#connections">Open Connections</a>
            </Button>
          }
        />
        {historyList}
      </div>
    )
  }

  return (
    <div className="grid gap-x-12 gap-y-10 lg:grid-cols-[20rem_minmax(0,1fr)]">
      <form onSubmit={(event) => void generate(event)} className="space-y-5 lg:sticky lg:top-20 lg:self-start">
        <Segmented
          label="Media type"
          value={mediaType}
          onChange={setMediaType}
          options={['any', ...types].map((type) => ({ value: type, label: kindLabels[type] ?? mediaTypeLabel(type) }))}
        />
        <TokenField label="Titles you like" name="title" values={titles} onChange={setTitles} placeholder="Add a title, then press Enter" />
        <TokenField label="Genres" name="genre" values={genres} onChange={setGenres} placeholder="Science fiction, thriller" separator="," />
        <div className="flex items-center justify-between gap-4">
          <span className="text-[13px] font-medium text-foreground/90">Suggestions</span>
          <Segmented label="Number of suggestions" value={count} onChange={setCount} options={['3', '5', '10'].map((value) => ({ value, label: value }))} />
        </div>
        <Switch id="use-history" label="Use my request history" checked={useHistory} onChange={setUseHistory} />
        {permissions.libraryWrite && (
          <Disclosure title="Library destination" description="Used when you add a suggestion directly">
            <div className="space-y-4">
              <Field label="Quality profile">
                <Select value={profileId} onChange={(event) => setProfileId(event.target.value)}>
                  <option value="">Library default</option>
                  {options.data?.profiles.map((profile) => (
                    <option key={profile.id} value={profile.id}>
                      {profile.name}
                    </option>
                  ))}
                </Select>
              </Field>
              {[
                { label: 'Movie folder', roots: options.data?.movieRoots ?? [], value: movieRootId, set: setMovieRootId },
                { label: 'TV folder', roots: options.data?.tvRoots ?? [], value: tvRootId, set: setTvRootId },
              ].map((folder) => folder.roots.length > 1 && (
                <Field key={folder.label} label={folder.label}>
                  <Select value={folder.value} onChange={(event) => folder.set(event.target.value)}>
                    <option value="">Library default</option>
                    {folder.roots.map((root) => (
                      <option key={root.id} value={root.id}>
                        {root.path}
                      </option>
                    ))}
                  </Select>
                </Field>
              ))}
            </div>
          </Disclosure>
        )}
        <div className="space-y-2">
          <Button type="submit" className="w-full pointer-coarse:h-11" busy={generating}>
            Suggest titles
          </Button>
          {generateError && <p role="alert" className="text-[13px] text-destructive">{generateError}</p>}
        </div>
      </form>

      <div ref={results} className="min-w-0 scroll-mt-20 space-y-10">
        {generating ? (
          <ResultsSkeleton />
        ) : shown ? (
          <section className="space-y-3">
            <SectionHeader title="Suggestions" action={<span className="text-[12.5px] text-muted-foreground">{shown.model} · {relativeAge(shown.createdAt)}</span>} />
            {looseWarnings(shown).length > 0 && <Callout tone="warning">{looseWarnings(shown).join(' ')}</Callout>}
            {(shown.candidates ?? []).length === 0 ? (
              <EmptyState compact title="No usable suggestions" description="Nothing the model returned matched a real title. Add a few more titles you like and try again." />
            ) : (
              <List>
                {(shown.candidates ?? []).map((candidate, index) => (
                  <CandidateRow
                    key={`${shown.id}-${index}`}
                    candidate={candidate}
                    permissions={permissions}
                    outcome={outcomes[`${shown.id}-${index}`]}
                    busy={accepting.startsWith(`${shown.id}-${index}-`) ? (accepting.endsWith('add') ? 'add' : 'request') : null}
                    disabled={accepting !== ''}
                    onAccept={(action) => void accept(shown, candidate, index, action)}
                  />
                ))}
              </List>
            )}
          </section>
        ) : (
          <EmptyState compact title="No suggestions yet" description="Name a few titles or genres you like, or lean on your request history, then ask for suggestions." />
        )}
        {historyList}
      </div>
    </div>
  )
}

// Provider warnings already shown on an unverified row, or explained by the empty state, are not repeated above the list.
function looseWarnings(recommendation: Recommendation) {
  const candidates = recommendation.candidates ?? []
  if (candidates.length === 0) return []
  return (recommendation.warnings ?? []).filter((warning) => !candidates.some((candidate) => !candidate.verified && candidate.verification === warning))
}

function summary(recommendation: Recommendation) {
  const parts = [...(recommendation.input.titles ?? []), ...(recommendation.input.genres ?? [])]
  return parts.length > 0 ? parts.join(', ') : 'From request history'
}

// Runs store no artwork, so verified titles borrow the metadata poster proxy.
function candidatePoster(candidate: RecommendationCandidate) {
  if (candidate.poster) return candidate.poster
  return candidate.verified && candidate.provider === 'omdb' ? `/api/v1/movie-poster?imdbId=${encodeURIComponent(candidate.providerId)}` : ''
}

function CandidateRow({ candidate, permissions, outcome, busy, disabled, onAccept }: {
  candidate: RecommendationCandidate
  permissions: Permissions
  outcome?: Outcome
  busy: 'request' | 'add' | null
  disabled: boolean
  onAccept: (action: 'request' | 'add') => void
}) {
  // Library writers add directly; everyone else asks through a request.
  const primary = permissions.libraryWrite ? 'add' : permissions.requestsWrite ? 'request' : null
  return (
    <li className="flex gap-4 px-4 py-4">
      <Thumb src={candidatePoster(candidate)} title={candidate.title} kind={candidate.mediaType} className="w-14 self-start rounded-md text-[18px]" />
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-baseline gap-2">
          <span className="truncate text-[14px] font-medium">{candidate.title}</span>
          {candidate.year > 0 && <span className="figures shrink-0 text-[13px] text-faint-foreground">{candidate.year}</span>}
        </p>
        <MediaKind type={candidate.mediaType} className="mt-0.5 text-[12.5px] text-muted-foreground" />
        {candidate.reason && <p className="mt-1.5 max-w-prose text-[13px] leading-relaxed text-foreground/75">{candidate.reason}</p>}
        {!candidate.verified && (
          <p className="mt-1.5 text-[12.5px] text-faint-foreground">{candidate.verification || 'Not found in the metadata catalog'}. Search for it from Requests.</p>
        )}
        {candidate.verified && (
          <div className="mt-3 flex flex-wrap items-center gap-2">
            {outcome ? (
              <span className="flex items-center gap-2 text-[13px] text-success">
                {outcome.action === 'add' ? 'Added without monitoring' : 'Requested'}
                {outcome.href && (
                  <a href={outcome.href} className="rounded-sm font-medium text-foreground underline decoration-foreground/30 underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring">
                    {outcome.action === 'add' ? 'Open' : 'View'}
                  </a>
                )}
              </span>
            ) : candidate.accepted ? (
              <span className="text-[13px] text-muted-foreground">Already accepted</span>
            ) : (
              primary && (
                <>
                  <Button size="sm" variant="outline" disabled={disabled} onClick={() => onAccept(primary)} className="pointer-coarse:h-11" busy={busy === primary}>
                    {primary === 'add' ? 'Add to library' : 'Request'}
                  </Button>
                  {primary === 'add' && permissions.requestsWrite && (
                    <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onAccept('request')} className="pointer-coarse:h-11" busy={busy === 'request'}>
                      Request instead
                    </Button>
                  )}
                </>
              )
            )}
          </div>
        )}
      </div>
    </li>
  )
}

// Chips for short lists where commas can be part of a value, such as film titles.
function TokenField({ label, name, values, onChange, placeholder, separator }: {
  label: string
  name: string
  values: string[]
  onChange: (values: string[]) => void
  placeholder: string
  separator?: string
}) {
  const [text, setText] = useState('')
  const id = useId()
  function commit(raw: string) {
    const added = (separator ? raw.split(separator) : [raw]).map((value) => value.trim()).filter((value) => value && !values.includes(value))
    if (added.length > 0) onChange([...values, ...added].slice(0, 10))
    setText('')
  }
  return (
    <Field label={label} htmlFor={id} aside={values.length > 0 && <span className="figures text-xs text-faint-foreground">{values.length}/10</span>}>
      <div className={cn(fieldControl, 'flex min-h-9 flex-wrap items-center gap-1.5 px-1.5 py-1.5 focus-within:border-foreground/55 focus-within:ring-3 focus-within:ring-foreground/10')}>
        {values.map((value) => (
          <span key={value} className="inline-flex h-6 max-w-full items-center gap-1 rounded-md bg-foreground/[0.08] pr-0.5 pl-2 text-[13px]">
            <span className="truncate">{value}</span>
            <button
              type="button"
              aria-label={`Remove ${value}`}
              onClick={() => onChange(values.filter((item) => item !== value))}
              className="grid size-5 shrink-0 place-items-center rounded text-muted-foreground transition-colors outline-none hover:bg-foreground/[0.1] hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:size-7"
            >
              <XIcon aria-hidden="true" className="size-3" />
            </button>
          </span>
        ))}
        <input
          id={id}
          name={name}
          value={text}
          disabled={values.length >= 10}
          onChange={(event) => (separator && event.target.value.includes(separator) ? commit(event.target.value) : setText(event.target.value))}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && text.trim()) {
              event.preventDefault()
              commit(text)
            } else if (event.key === 'Backspace' && !text && values.length > 0) {
              onChange(values.slice(0, -1))
            }
          }}
          onBlur={() => text.trim() && commit(text)}
          placeholder={values.length === 0 ? placeholder : ''}
          className="h-6 min-w-16 flex-1 bg-transparent px-1.5 text-sm outline-none placeholder:text-faint-foreground pointer-coarse:h-8"
        />
      </div>
    </Field>
  )
}

function ResultsSkeleton() {
  return (
    <div role="status" aria-busy="true">
      <span className="sr-only">Loading suggestions</span>
      <Skeleton className="mb-3 h-4 w-28" />
      <List>
        {[0, 1, 2, 3].map((row) => (
          <li key={row} className="flex gap-4 px-4 py-4">
            <Skeleton className="aspect-[2/3] w-14 shrink-0 rounded-md" />
            <div className="flex-1 space-y-2 pt-0.5">
              <Skeleton className="h-3.5 w-44" />
              <Skeleton className="h-3 w-16" />
              <Skeleton className="h-3 w-full max-w-md" />
              <Skeleton className="h-3 w-3/4 max-w-sm" />
            </div>
          </li>
        ))}
      </List>
    </div>
  )
}

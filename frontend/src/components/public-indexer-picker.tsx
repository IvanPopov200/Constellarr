import { useState } from 'react'
import { CheckIcon, PlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { SearchInput } from '@/components/ui/search-input'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { useLoad } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { torrentsApi, type PublicIndexer, type TorrentSource } from '@/lib/torrents-api'

const languageNames = new Intl.DisplayNames(['en'], { type: 'language' })
function languageName(code: string) {
  if (!code) return ''
  try { return languageNames.of(code) ?? code } catch { return code }
}

export function PublicIndexerPicker({ sources, onSaved, onConnect, onClose }: {
  sources: TorrentSource[]
  onSaved: () => void
  onConnect: (entry: PublicIndexer) => void
  onClose: () => void
}) {
  const { data, error, retry } = useLoad(torrentsApi.publicIndexers)
  const [query, setQuery] = useState('')
  const [language, setLanguage] = useState('')
  const [category, setCategory] = useState('')
  const [pending, setPending] = useState('')
  const [added, setAdded] = useState<string[]>([])
  const [failure, setFailure] = useState<{ id: string; message: string } | null>(null)
  const entries = data?.entries ?? []
  const languages = [...new Set(entries.map(item => item.language).filter(Boolean))]
    .sort((a, b) => languageName(a).localeCompare(languageName(b)))
  const categories = [...new Set(entries.flatMap(item => item.categories ?? []))].sort()
  const term = query.trim().toLowerCase()
  const results = entries.filter(item => (!language || item.language === language)
    && (!category || !!item.categories?.includes(category))
    && [item.name, item.id, item.description].some(value => value.toLowerCase().includes(term)))

  const add = async (item: PublicIndexer) => {
    setPending(item.id)
    setFailure(null)
    try {
      await torrentsApi.createSource({
        definitionId: item.id, name: item.name, enabled: true, url: '', categories: [],
        minSeeders: 1, seedRatioLimit: null, seedTimeLimitMinutes: null,
      })
      setAdded(current => [...current, item.id])
      onSaved()
      toast(`Added ${item.name}`, { tone: 'success' })
    } catch (cause) {
      setFailure({ id: item.id, message: errorMessage(cause) })
    } finally {
      setPending('')
    }
  }

  return (
    <DialogShell open onClose={() => !pending && onClose()} title="Public indexers" size="lg" bodyClassName="flex min-h-0 flex-col gap-4"
      footer={<Button size="sm" disabled={Boolean(pending)} onClick={onClose}>Done</Button>}>
      <div className="space-y-2">
        <SearchInput autoFocus aria-label="Search public indexers" placeholder="Search public indexers" value={query} onValueChange={setQuery} />
        <div className="grid grid-cols-2 gap-2 sm:flex">
          <Select aria-label="Category" value={category} onChange={event => setCategory(event.target.value)}>
            <option value="">All categories</option>{categories.map(value => <option key={value} value={value}>{value}</option>)}
          </Select>
          <Select aria-label="Language" value={language} onChange={event => setLanguage(event.target.value)}>
            <option value="">All languages</option>{languages.map(code => <option key={code} value={code}>{languageName(code)}</option>)}
          </Select>
        </div>
      </div>
      {error ? <ErrorNote onRetry={retry}>{error}</ErrorNote> : !data ? <SkeletonRows rows={4} label="Loading public indexers" /> : (
        <div className="min-h-0 space-y-5 overflow-y-auto overscroll-contain">
          {data.stale && <p className="text-xs text-muted-foreground">Showing the saved catalog while Prowlarr’s definitions are unavailable.</p>}
          {results.length === 0 && <EmptyState compact title="No matching indexers" description="Try a different search, category or language." />}
          {[true, false].map(direct => {
            const group = results.filter(item => item.direct === direct)
            if (!group.length) return null
            return (
              <section key={String(direct)} aria-label={direct ? 'Built in' : 'Via Prowlarr'}>
                <h3 className="text-sm font-semibold">{direct ? 'Built in' : 'Via Prowlarr'}</h3>
                <p className="mt-1 mb-3 text-xs text-muted-foreground">{direct ? 'Add these sources directly. No account or API key is needed.' : 'Enable the indexer in your Prowlarr instance, then connect its Torznab feed.'}</p>
                <ul className="divide-y divide-border border-y border-border">{group.map(item => {
                  const configured = direct && (added.includes(item.id) || sources.some(source => source.definitionId === item.id))
                  return (
                    <li key={item.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
                      <div className="min-w-0 flex-1 basis-44">
                        <p className="text-sm font-medium [overflow-wrap:anywhere]">{item.name}</p>
                        {item.description && <p className="mt-0.5 line-clamp-2 text-[13px] text-muted-foreground">{item.description}</p>}
                        <p className="mt-1 text-xs text-faint-foreground">{[languageName(item.language), ...(item.categories ?? [])].filter(Boolean).join(' · ')}</p>
                        {failure?.id === item.id && <p role="alert" className="mt-1 text-xs text-destructive">{failure.message}</p>}
                      </div>
                      <Button type="button" size="sm" variant="outline" aria-label={configured ? `Added ${item.name}` : direct ? `Add ${item.name}` : `Connect ${item.name} via Prowlarr`}
                        busy={pending === item.id} disabled={configured || Boolean(pending)} onClick={() => direct ? void add(item) : onConnect(item)}>
                        {configured ? <CheckIcon data-icon="inline-start" /> : direct ? <PlusIcon data-icon="inline-start" /> : null}
                        {configured ? 'Added' : direct ? 'Add' : 'Connect feed'}
                      </Button>
                    </li>
                  )
                })}</ul>
              </section>
            )
          })}
        </div>
      )}
    </DialogShell>
  )
}

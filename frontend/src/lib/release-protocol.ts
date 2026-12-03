import { useMemo, useState } from 'react'

type Protocol = 'all' | 'usenet' | 'torrent'
type Source = { protocol?: string; source?: string; seeders?: number }

export const releaseProtocolOptions: { value: Protocol; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'torrent', label: 'Torrent' },
  { value: 'usenet', label: 'Usenet' },
]

export function useReleaseProtocol<T extends Source>(releases?: T[] | null) {
  const [protocol, setProtocol] = useState<Protocol>('all')
  const mixed = Boolean(releases?.some((release) => release.protocol === 'torrent') && releases.some((release) => release.protocol !== 'torrent'))
  const filtered = useMemo(() => (releases ?? []).filter((release) =>
    !mixed || protocol === 'all' || (release.protocol === 'torrent' ? 'torrent' : 'usenet') === protocol
  ), [releases, mixed, protocol])
  return { filtered, mixed, protocol, setProtocol }
}

export function releaseSourceFacts(release: Source) {
  const torrent = release.protocol === 'torrent'
  const facts = [torrent ? 'Torrent' : 'Usenet']
  if (release.source) facts.push(release.source)
  if (torrent) {
    const count = release.seeders ?? 0
    facts.push(count < 0 ? 'Seeders unknown' : `${count} ${count === 1 ? 'seeder' : 'seeders'}`)
  }
  return facts
}

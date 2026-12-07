// The indexer notice's rules, kept apart from api.ts so they run under node --test.

import type { DownloadsIndexerFailure } from '@api/types'

export type IndexerFailure = DownloadsIndexerFailure

// Search responses carry URL-encoded JSON lists; null means the header is absent or malformed, which only loses the notice.
export function headerList<T>(header: string | null): T[] | null {
  try {
    const list: unknown = header === null ? null : JSON.parse(decodeURIComponent(header))
    return Array.isArray(list) ? (list as T[]) : null
  } catch {
    return null
  }
}

// A search speaks only for the indexers it asked: an earlier failure stays while its indexer is enabled but not asked, and goes once it is asked again or removed.
export function carryFailures(shown: IndexerFailure[], failures: IndexerFailure[], notAsked: string[]) {
  return [...shown.filter((failure) => notAsked.includes(failure.indexer)), ...failures]
}

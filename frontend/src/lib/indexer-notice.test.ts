import { carryFailures, headerList } from './indexer-notice.ts'

// Runs with `node --test src/lib/indexer-notice.test.ts`; a search clears only the failures of indexers it asked.

const movies = { indexer: 'Movies only', error: 'connection refused' }
const later = { ...movies, until: '2026-01-01T10:00:00Z' }
if (carryFailures([movies], [], ['Movies only']).length !== 1) throw new Error('a music search that did not ask a failing movie indexer must keep its failure')
if (carryFailures([movies], [], []).length !== 0) throw new Error('a failure must go once its indexer is asked cleanly or removed')
if (JSON.stringify(carryFailures([movies], [later], [])) !== JSON.stringify([later])) throw new Error('a new failure replaces the one shown for its indexer')
if (headerList(null) !== null || headerList('%7Bnot') !== null) throw new Error('an absent or malformed header must read as no list')
if (headerList<string>(encodeURIComponent('["TV only"]'))?.[0] !== 'TV only') throw new Error('a header list must decode')

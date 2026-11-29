import type { Episode, Series } from './tv-api.ts'
import { episodeState, isWanted, seriesStateKey } from '../components/tv-shared.ts'

// Runs with `node --test src/lib/tv-status.test.ts`; the labels must follow the server's monitoring, not just the item's own flag.

function expectEqual(actual: unknown, expected: unknown, what: string) {
  if (actual !== expected) throw new Error(`${what}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
}

const aired = { id: 'e1', seriesId: 's1', imdbId: '', title: '', season: 1, number: 1, airDate: '2020-01-01', rating: null, files: [], lastSearchAt: null, error: '' }

// Monitoring a season of an unmonitored series wants nothing, so its episodes are not Missing.
expectEqual(episodeState({ ...aired, monitored: true, status: 'unmonitored' } as Episode).label, 'Unmonitored', 'episode of an unmonitored series')
expectEqual(episodeState({ ...aired, monitored: true, status: 'wanted' } as Episode).label, 'Missing', 'wanted episode')

// The server wants a monitored episode with no air date, so it reads Missing and is listed in Wanted.
const undated = { ...aired, airDate: '', monitored: true, status: 'wanted' } as Episode
expectEqual(episodeState(undated).label, 'Missing', 'undated wanted episode')
expectEqual(isWanted(undated), true, 'undated episode in Wanted')
expectEqual(episodeState({ ...undated, airDate: '2999-01-01', status: 'missing' }).label, 'Coming soon', 'future episode')

// A monitored series whose mode covers no current episode is monitored, not Unmonitored.
const series = { monitored: true, monitorMode: 'future', status: 'unmonitored', wanted: 0, total: 10 } as Series
expectEqual(seriesStateKey(series), 'current', 'monitored future-mode series')
expectEqual(seriesStateKey({ ...series, monitored: false }), 'unmonitored', 'unmonitored series')

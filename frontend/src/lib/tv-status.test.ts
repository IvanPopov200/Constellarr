import type { Episode, Series } from './tv-api.ts'
import { episodeState, isWanted, seriesLibraryLabel, seriesStateKey } from '../components/tv-shared.ts'

// Runs with `node --test src/lib/tv-status.test.ts`; the labels must follow the server's monitoring, not just the item's own flag.

function expectEqual(actual: unknown, expected: unknown, what: string) {
  if (actual !== expected) throw new Error(`${what}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
}

const aired = { id: 'e1', seriesId: 's1', imdbId: '', title: '', season: 1, number: 1, airDate: '2020-01-01', rating: null, files: [], lastSearchAt: null, error: '' }

// Monitoring a season of an unmonitored series wants nothing, so its episodes are not Missing.
expectEqual(episodeState({ ...aired, monitored: true, status: 'unmonitored' } as Episode).label, 'Unmonitored', 'episode of an unmonitored series')
expectEqual(episodeState({ ...aired, monitored: true, status: 'wanted' } as Episode).label, 'Missing', 'wanted episode')

// Like the server, a hand-added episode without an air date is wanted; a metadata one is TBA.
const undated = { ...aired, airDate: '', monitored: true, manual: true, status: 'wanted' } as Episode
expectEqual(episodeState(undated).label, 'Missing', 'undated hand-added episode')
expectEqual(isWanted(undated), true, 'undated hand-added episode in Wanted')
expectEqual(episodeState({ ...undated, manual: false, status: 'missing' }).label, 'Coming soon', 'TBA metadata episode')
expectEqual(isWanted({ ...undated, manual: false, status: 'missing' }), false, 'TBA metadata episode in Wanted')
expectEqual(episodeState({ ...undated, airDate: '2999-01-01', status: 'missing' }).label, 'Coming soon', 'future episode')

// A monitored series whose mode covers no current episode is monitored, not Unmonitored.
const series = { monitored: true, monitorMode: 'future', status: 'unmonitored', wanted: 0, total: 10 } as Series
expectEqual(seriesStateKey(series), 'current', 'monitored future-mode series')
expectEqual(seriesStateKey({ ...series, monitored: false }), 'unmonitored', 'unmonitored series')
expectEqual(seriesStateKey({ ...series, wanted: 2, autoDownload: false }), 'waiting', 'series with automatic downloads off')
expectEqual(seriesStateKey({ ...series, wanted: 2, autoDownload: true }), 'missing', 'series that downloads automatically')

// Hero library label distinguishes complete/caught-up shows, partial libraries, and shows without files.
expectEqual(seriesLibraryLabel({ downloaded: 0, total: 8, missing: 8, wantedMissing: 8 }), '', 'series with no files')
expectEqual(seriesLibraryLabel({ downloaded: 8, total: 8, missing: 0, wantedMissing: 0 }), 'In library', 'complete series')
expectEqual(seriesLibraryLabel({ downloaded: 8, total: 10, missing: 0, wantedMissing: 0 }), 'In library', 'caught-up series with unaired episodes or specials')
expectEqual(seriesLibraryLabel({ downloaded: 5, total: 10, missing: 5, wantedMissing: 5 }), '5 of 10 in library', 'partial series with missing episodes')
expectEqual(seriesLibraryLabel({ downloaded: 8, total: 9, missing: 0, wantedMissing: 1 }), '8 of 9 in library', 'series missing a monitored special')

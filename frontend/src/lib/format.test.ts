import { formatETA, torrentParts } from '../components/torrents-shared.ts'
import type { TorrentJob } from './torrents-api.ts'
import { formatAge, timestamp } from './format.ts'

for (const date of ['', 'bad date', '0001-01-01T00:00:00Z', '0001-01-01T00:00:00.000+00:00']) {
  if (timestamp(date) !== null || formatAge(date) !== 'unknown age') throw new Error('an absent publication date must show unknown age')
}
if (timestamp('1970-01-01T00:00:00Z') !== 0) throw new Error('the Unix epoch is a valid publication date')
if (formatAge(new Date(Date.now() - 3_600_000).toISOString()) !== '1h ago') throw new Error('valid release ages still show elapsed time')

for (const [seconds, expected] of [
  [45, '45 s'],
  [90, '2 min'],
  [3660, '1 h 1 min'],
  [90_000, '1 d 1 h'],
  [30 * 86_400, '30 d 0 h'],
] as const) {
  if (formatETA(seconds) !== expected) throw new Error(`expected formatETA(${seconds}) to be ${expected}, got ${formatETA(seconds)}`)
}

for (const seconds of [0, -10, Number.NaN, Number.POSITIVE_INFINITY, 30 * 86_400 + 1, 1128 * 86_400]) {
  if (formatETA(seconds) !== '—') throw new Error(`expected formatETA(${seconds}) to be —, got ${formatETA(seconds)}`)
}

const downloading = { status: 'downloading', bytesDone: 0, bytesTotal: 6_500_000_000, piecesDone: 0, piecesTotal: 100, downloadRate: 72, peers: 1 } as TorrentJob
const absurdParts = torrentParts({ ...downloading, etaSeconds: 1128 * 86_400 })
if (absurdParts.some((part) => typeof part === 'string' && part.includes('left'))) throw new Error('absurd torrent ETAs must be omitted from meta parts')
const validParts = torrentParts({ ...downloading, etaSeconds: 3660 })
if (!validParts.includes('1 h 1 min left')) throw new Error('reasonable torrent ETAs must still be shown')

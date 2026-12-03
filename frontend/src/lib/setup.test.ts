import { freshSteps } from './setup.ts'

const torrent = freshSteps(['torrent']).join('/')
if (torrent !== 'methods/torrent/folders/review') throw new Error('torrent-only setup includes unrelated steps')
const usenet = freshSteps(['usenet']).join('/')
if (usenet !== 'methods/indexer/server/folders/review') throw new Error('Usenet setup needs both an indexer and a server')
const both = freshSteps(['usenet', 'torrent']).join('/')
if (both !== 'methods/torrent/indexer/server/folders/review') throw new Error('both methods must share one storage and review step')

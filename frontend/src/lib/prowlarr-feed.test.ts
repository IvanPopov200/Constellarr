import { isProwlarrFeed } from './prowlarr-feed.ts'

for (const feed of ['http://prowlarr:9696/1/api', 'https://server.example/prowlarr/321/api/']) {
  if (!isProwlarrFeed(feed)) throw new Error('A per-indexer Torznab URL must be accepted')
}
for (const other of ['https://tracker.example/', 'http://prowlarr:9696/', 'http://prowlarr:9696/api/v1/indexer',
  'http://prowlarr:9696/1/api?apikey=example', 'ftp://prowlarr/1/api', '']) {
  if (isProwlarrFeed(other)) throw new Error('A tracker website, management API, or URL with a secret must not be stored as a Prowlarr feed')
}

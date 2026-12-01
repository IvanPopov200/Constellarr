# Hosted OMDb proxy

Build this directory as a standalone container. Run one replica with a persistent
volume at `/data` and an HTTPS reverse proxy forwarding to port 8080. Disable
query-string logging at the ingress because the OMDb protocol uses query credentials.

Set `OMDB_API_KEY` only on the server. Generate a separate random `PROXY_TOKEN`
for your installations. In Constellarr's metadata settings, enter the HTTPS proxy
URL and that token in the API key field. Fresh installations can use `OMDB_URL`
and `OMDB_API_KEY` for the same client settings. Set the URL and credential together.

The cache shares title, search and season results across installations for seven
days and missing titles for one hour. The single worker serializes misses to avoid
duplicate upstream requests. SQLite persists responses and the UTC daily upstream
request count across restarts. Set `OMDB_DAILY_BUDGET` below the account allowance,
reserving capacity for any other clients. The default is 900. Cached responses
remain available after the budget runs out.

import { sharedAddress } from './migration-address.ts'

if (sharedAddress('media-box', 'radarr') !== 'http://media-box:7878') throw new Error('Radarr needs its usual port')
if (sharedAddress('https://media-box.local/', 'prowlarr') !== 'https://media-box.local:9696') throw new Error('Keep the HTTPS scheme')
if (sharedAddress('192.168.10.3', 'sabnzbd') !== 'http://192.168.10.3:8080') throw new Error('IPv4 hosts work')
if (sharedAddress('[fd00::1]', 'sonarr') !== 'http://[fd00::1]:8989') throw new Error('IPv6 hosts work')
if (sharedAddress('fd00::1', 'sonarr') !== 'http://[fd00::1]:8989') throw new Error('IPv6 without brackets works')
for (const input of ['', 'http://user:pass@media-box', 'https://media-box?token=key', 'media-box#fragment', 'media-box/radarr', 'media-box:8443', 'ftp://media-box', 'http://media-box\\elsewhere']) {
  if (sharedAddress(input, 'radarr')) throw new Error('Accept only the shared hostname or IP address')
}

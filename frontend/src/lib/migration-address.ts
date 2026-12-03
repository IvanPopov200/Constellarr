import type { MigrationApp } from './migration-api.ts'

export const migrationPorts: Record<MigrationApp, number> = {
  radarr: 7878, sonarr: 8989, lidarr: 8686, prowlarr: 9696, bazarr: 6767,
  sabnzbd: 8080, nzbget: 6789, transmission: 9091, jellyfin: 8096,
}

export function sharedAddress(input: string, app: MigrationApp) {
  const match = /^(?:(https?):\/\/)?([^/\\?#@%\s]+)\/?$/i.exec(input.trim())
  if (!match) return ''
  let host = match[2]
  if (!host.startsWith('[') && host.includes(':')) {
    if (host.indexOf(':') === host.lastIndexOf(':')) return ''
    host = `[${host}]`
  }
  try {
    return new URL(`${match[1] ?? 'http'}://${host}:${migrationPorts[app]}`).origin
  } catch {
    return ''
  }
}

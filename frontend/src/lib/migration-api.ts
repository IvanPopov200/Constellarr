import { request, type Filled } from '@/lib/api'
import type * as Types from '@api/types'

export const migrationApps = [
  'radarr',
  'sonarr',
  'lidarr',
  'prowlarr',
  'bazarr',
  'sabnzbd',
  'nzbget',
  'transmission',
  'jellyfin',
] as const satisfies readonly MigrationApp[]

export type MigrationApp = Types.MigrationApp

export const migrationAppLabels: Record<MigrationApp, string> = {
  radarr: 'Radarr',
  sonarr: 'Sonarr',
  lidarr: 'Lidarr',
  prowlarr: 'Prowlarr',
  bazarr: 'Bazarr',
  sabnzbd: 'SABnzbd',
  nzbget: 'NZBGet',
  transmission: 'Transmission',
  jellyfin: 'Jellyfin',
}

// Credential shape per application; the server decides which fields are required.
export const migrationAppCredentials: Record<MigrationApp, { apiKey: boolean; login: boolean }> = {
  radarr: { apiKey: true, login: false },
  sonarr: { apiKey: true, login: false },
  lidarr: { apiKey: true, login: false },
  prowlarr: { apiKey: true, login: false },
  bazarr: { apiKey: true, login: false },
  sabnzbd: { apiKey: true, login: false },
  nzbget: { apiKey: false, login: true },
  transmission: { apiKey: false, login: true },
  jellyfin: { apiKey: true, login: false },
}

export type MigrationConnection = Types.MigrationConnection
export type ConnectionTestResult = Types.MigrationConnectionTest
export type ConnectionTest = { results: ConnectionTestResult[] }
export type PlanCounts = Types.MigrationCounts
// What Constellarr can do with one folder; hardlinks means it shares a filesystem with the download folder.
export type PathCheck = Types.MigrationPathCheck
export type RootPlan = Types.MigrationRootPlan
export type ProfilePlan = Types.MigrationProfilePlan
export type NamingPlan = Types.MigrationNamingPlan
export type IndexerPlan = Types.MigrationIndexerPlan
export type UsenetPlan = Types.MigrationUsenetPlan
export type TorznabPlan = Types.MigrationTorznabPlan
export type MusicProfilePlan = Types.MigrationMusicProfilePlan
export type MusicPlanView = Types.MigrationMusicPlanView
export type JellyfinPlan = Types.MigrationJellyfinPlan
export type SubtitlePlan = Types.MigrationSubtitlePlan
export type TorrentPlan = Types.MigrationTorrentPlan
export type PlanItem = Types.MigrationPlanItem
export type PlanItemStatus = PlanItem['status']
export type ItemTotals = Types.MigrationItemTotals
export type UnsupportedPlan = Types.MigrationUnsupported
export type MigrationPlan = Types.MigrationPlanView
export type AreaStatus = Types.MigrationAreaStatus
// unregistered names titles the old apps had files for that Constellarr did not register; finishing leaves them unmonitored.
export type MigrationStatus = Filled<Types.MigrationStatusView, 'areas' | 'duplicates' | 'unregistered'>
// The import to resume from any tab or device; the choices never include credentials.
export type ActiveMigration = Types.MigrationActiveView
export type FinishResult = Filled<Types.MigrationFinishResult, 'unmonitored'>
export type MigrationApplyInput = Types.MigrationApplyInput
export type MigrationApplyResult = Types.MigrationApplyResult

export const migrationApi = {
  testConnections: (connections: MigrationConnection[]) =>
    request<ConnectionTest>('/migration/connections/test', { method: 'POST', body: { connections } }),
  preview: (connections: MigrationConnection[]) =>
    request<MigrationPlan>('/migration/preview', { method: 'POST', body: { connections } }),
  getPlan: (id: string, signal?: AbortSignal) =>
    request<MigrationPlan>(`/migration/plans/${encodeURIComponent(id)}`, { signal }),
  apply: (id: string, input: MigrationApplyInput) =>
    request<MigrationApplyResult>(`/migration/plans/${encodeURIComponent(id)}/apply`, { method: 'POST', body: input }),
  checkPaths: (paths: string[]) => request<{ results: PathCheck[] }>('/migration/paths/check', { method: 'POST', body: { paths } }),
  status: (signal?: AbortSignal) =>
    request<Types.MigrationStatusView>('/migration/status', { signal }).then((status): MigrationStatus => ({
      ...status,
      areas: status.areas ?? [],
      duplicates: status.duplicates ?? [],
      unregistered: status.unregistered ?? [],
    })),
  active: () => request<ActiveMigration>('/migration/active'),
  finish: () =>
    request<Types.MigrationFinishResult>('/migration/finish', { method: 'POST', body: {} }).then((result): FinishResult => ({ ...result, unmonitored: result.unmonitored ?? [] })),
}

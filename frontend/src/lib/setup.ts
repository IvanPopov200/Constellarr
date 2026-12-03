export type DownloadMethod = 'torrent' | 'usenet'
export type FreshStep = 'methods' | 'torrent' | 'indexer' | 'server' | 'folders' | 'review'
export type SetupStep = '' | FreshStep | 'migration' | 'complete'
export type Onboarding = { step: SetupStep; methods: DownloadMethod[] }

export function freshSteps(methods: DownloadMethod[]): FreshStep[] {
  const steps: FreshStep[] = ['methods']
  if (methods.includes('torrent')) steps.push('torrent')
  if (methods.includes('usenet')) steps.push('indexer', 'server')
  return [...steps, 'folders', 'review']
}

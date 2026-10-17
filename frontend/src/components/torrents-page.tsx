import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { LockIcon, MagnetIcon, PlusIcon, RefreshCwIcon, SearchIcon, SettingsIcon, UploadIcon, ListIcon } from 'lucide-react'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Callout, EmptyState, ErrorNote } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { isActiveTorrent, torrentsApi, type TorrentHealth, type TorrentJob, type TorrentSource } from '@/lib/torrents-api'
import { QueueHeader, QueueList, QueueSkeleton } from '@/components/download-row'
import { fileToBase64, formatRate, magnetIsValid } from '@/components/torrents-shared'
import { TorrentQueueRow } from '@/components/torrents-queue-row'
import { TorrentDetailDialog } from '@/components/torrents-detail'
import { TorrentSearch } from '@/components/torrents-search'
import { TorrentSettingsCard } from '@/components/torrents-settings'

const activeIntervalMs = 1500
const idleIntervalMs = 5000

type TabId = 'queue' | 'search' | 'settings'

const count = (value: number, noun: string) => `${value.toLocaleString()} ${noun}`

export function TorrentsPage() {
  const { can } = useAuth()
  const canReadQueue = can(accessPermissions.downloadsRead)
  const canWriteQueue = can(accessPermissions.downloadsWrite)
  const canReadSettings = can(accessPermissions.settingsRead)
  const canWriteSettings = can(accessPermissions.settingsWrite)

  const [tab, setTab] = useState<TabId>('queue')
  const [jobs, setJobs] = useState<TorrentJob[] | null>(null)
  const [health, setHealth] = useState<TorrentHealth | null>(null)
  const [sources, setSources] = useState<TorrentSource[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [magnet, setMagnet] = useState('')
  const [detailId, setDetailId] = useState<string | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [version, setVersion] = useState(0)
  const jobsRef = useRef<TorrentJob[] | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!canReadQueue) return
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    let stopped = false

    const poll = async () => {
      try {
        const next = await torrentsApi.list(controller.signal)
        if (stopped) return
        jobsRef.current = next
        setJobs(next)
        setError(null)
      } catch (cause) {
        if (stopped || controller.signal.aborted) return
        setError(errorMessage(cause))
      }
      if (stopped) return
      const active = (jobsRef.current ?? []).some(isActiveTorrent)
      timer = setTimeout(poll, active ? activeIntervalMs : idleIntervalMs)
    }

    void poll()
    return () => {
      stopped = true
      controller.abort()
      clearTimeout(timer)
    }
  }, [version, canReadQueue])

  useEffect(() => {
    if (!canReadQueue) return
    const controller = new AbortController()
    let stopped = false
    const load = async () => {
      try {
        const status = await torrentsApi.health(controller.signal)
        if (!stopped) setHealth(status)
      } catch {
        if (!stopped) setHealth(null)
      }
    }
    const first = window.setTimeout(() => void load(), 0)
    const timer = window.setInterval(() => void load(), 10_000)
    return () => {
      stopped = true
      controller.abort()
      window.clearTimeout(first)
      window.clearInterval(timer)
    }
  }, [canReadQueue])

  const reloadSources = useCallback(() => {
    if (!canReadSettings) return
    torrentsApi
      .listSources()
      .then(setSources)
      .catch((cause) => setError(errorMessage(cause)))
  }, [canReadSettings])

  useEffect(() => {
    reloadSources()
  }, [reloadSources])

  const refresh = useCallback(() => setVersion((current) => current + 1), [])

  const runAction = useCallback(
    async (action: (id: string) => Promise<unknown>, id: string) => {
      setBusy(true)
      setError(null)
      try {
        await action(id)
        refresh()
      } catch (cause) {
        setError(errorMessage(cause))
      } finally {
        setBusy(false)
      }
    },
    [refresh],
  )

  const addMagnet = async (event: FormEvent) => {
    event.preventDefault()
    const value = magnet.trim()
    if (!magnetIsValid(value)) {
      setError('Enter a valid magnet link.')
      return
    }
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      const job = await torrentsApi.add({ magnet: value })
      setNotice(`Added ${job.name || job.title || job.infoHash}.`)
      setMagnet('')
      refresh()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  const addTorrentFile = async (file: File) => {
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      const encoded = await fileToBase64(file)
      const job = await torrentsApi.add({ torrent: encoded, filename: file.name })
      setNotice(`Added ${job.name || job.title || job.infoHash}.`)
      refresh()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
      if (fileInput.current) fileInput.current.value = ''
    }
  }

  const openDetail = (id: string) => {
    setDetailId(id)
    setDetailOpen(true)
  }

  if (!canReadQueue && !canReadSettings) {
    return (
      <EmptyState
        icon={LockIcon}
        title="No torrent access"
        description="Your account can neither view the download queue nor manage torrent settings. Ask an administrator for the download or settings permission."
      />
    )
  }

  const tabs: TabItem<TabId>[] = [
    ...(canReadQueue
      ? [
          { id: 'queue' as const, label: 'Queue', icon: ListIcon, count: jobs?.length },
          { id: 'search' as const, label: 'Search indexers', icon: SearchIcon },
        ]
      : []),
    ...(canReadSettings ? [{ id: 'settings' as const, label: 'Settings', icon: SettingsIcon }] : []),
  ]
  const active = tabs.some((item) => item.id === tab) ? tab : tabs[0].id

  const downloading = jobs?.filter((job) => job.status === 'downloading').length ?? 0
  const seeding = jobs?.filter((job) => job.status === 'seeding').length ?? 0
  const failed = jobs?.filter((job) => job.status === 'failed').length ?? 0
  const downRate = jobs?.reduce((sum, job) => sum + job.downloadRate, 0) ?? 0
  const upRate = jobs?.reduce((sum, job) => sum + job.uploadRate, 0) ?? 0

  const summary = jobs && jobs.length > 0 && (
    <>
      <StatusDot tone={downloading > 0 ? 'primary' : 'neutral'} pulse={downloading > 0}>
        {downloading > 0 ? `${downloading} downloading` : 'Idle'}
      </StatusDot>
      {downRate > 0 && <span className="text-[13px] font-semibold text-foreground">↓ {formatRate(downRate)}</span>}
      {upRate > 0 && <span className="text-[13px] font-semibold text-foreground">↑ {formatRate(upRate)}</span>}
      {seeding > 0 && <span>{count(seeding, 'seeding')}</span>}
      {failed > 0 && <StatusDot tone="destructive">{count(failed, 'failed')}</StatusDot>}
    </>
  )

  return (
    <div className="flex flex-col gap-6">
      {!canReadQueue && (
        <Callout title="Queue access">
          Your account can configure torrents, but viewing the download queue requires the download permission.
        </Callout>
      )}

      <div className="flex flex-wrap items-end justify-between gap-x-6 border-b border-border">
        {tabs.length > 1 ? (
          <Tabs label="Torrent sections" idBase="torrents" items={tabs} value={active} onChange={setTab} className="min-w-0 border-b-0" />
        ) : (
          <span />
        )}
        {canReadQueue && health && (
          <p role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 pb-2.5 text-xs text-muted-foreground tabular-nums">
            <StatusDot tone={health.ok ? 'success' : 'destructive'}>{health.ok ? 'Engine healthy' : `Engine problem: ${health.error || 'unknown'}`}</StatusDot>
            <span>Port {health.listenPort || '—'}</span>
            <span>{health.activeJobs} active</span>
            <span>{health.queuedJobs} queued</span>
            <span>{health.processingJobs} preparing</span>
            <span>{health.failedJobs} failed</span>
          </p>
        )}
      </div>

      {canReadQueue && (
        <div {...tabPanelProps('torrents', 'queue', active === 'queue')} className="flex flex-col gap-4">
          {error && <ErrorNote onRetry={refresh}>{error}</ErrorNote>}
          <Card className="gap-0 py-0" aria-busy={jobs === null}>
            <QueueHeader
              title="Torrent queue"
              description="Seeding stops at the ratio or time limit; a ratio of 0 stops once the download completes. Archives are extracted for import while the originals keep seeding."
              summary={summary}
              actions={
                <Button variant="ghost" size="icon-sm" aria-label="Refresh queue" title="Refresh queue" onClick={refresh}>
                  <RefreshCwIcon aria-hidden="true" />
                </Button>
              }
            />

            {canWriteQueue && (
              <div className="border-b border-border px-5 py-3.5">
                <form className="flex flex-wrap items-center gap-2" onSubmit={addMagnet}>
                  <Input
                    aria-label="Magnet link"
                    className="min-w-0 flex-1 basis-64"
                    value={magnet}
                    onChange={(event) => setMagnet(event.target.value)}
                    placeholder="Paste a magnet link"
                    spellCheck={false}
                  />
                  <Button type="submit" disabled={busy}>
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    Add magnet
                  </Button>
                  <input
                    ref={fileInput}
                    type="file"
                    accept=".torrent,application/x-bittorrent"
                    className="hidden"
                    aria-label="Torrent file"
                    onChange={(event) => {
                      const file = event.target.files?.[0]
                      if (file) void addTorrentFile(file)
                    }}
                  />
                  <Button type="button" variant="outline" disabled={busy} onClick={() => fileInput.current?.click()}>
                    <UploadIcon data-icon="inline-start" aria-hidden="true" />
                    Upload .torrent
                  </Button>
                </form>
                <p className="mt-2 text-xs text-muted-foreground">Uploaded torrent files stay on the server with the download.</p>
                {notice && (
                  <Callout tone="success" className="mt-3">
                    {notice}
                  </Callout>
                )}
              </div>
            )}

            {jobs === null && !error && <QueueSkeleton />}
            {jobs?.length === 0 && (
              <div className="p-4">
                <EmptyState
                  icon={MagnetIcon}
                  title="No torrents yet"
                  description={
                    canWriteQueue
                      ? 'Paste a magnet link or upload a .torrent file above, or find a release by searching your indexers.'
                      : 'Torrents added by other people or by automation appear here.'
                  }
                  action={
                    canWriteQueue && (
                      <Button size="sm" variant="outline" onClick={() => setTab('search')}>
                        <SearchIcon data-icon="inline-start" aria-hidden="true" />
                        Search indexers
                      </Button>
                    )
                  }
                />
              </div>
            )}
            {jobs && jobs.length > 0 && (
              <QueueList>
                {jobs.map((job) => (
                  <TorrentQueueRow
                    key={job.id}
                    job={job}
                    busy={busy}
                    canWrite={canWriteQueue}
                    onAction={(action) => void runAction(action, job.id)}
                    onOpen={openDetail}
                  />
                ))}
              </QueueList>
            )}
          </Card>
        </div>
      )}

      {canReadQueue && (
        <div {...tabPanelProps('torrents', 'search', active === 'search')}>
          <TorrentSearch
            sources={sources}
            canAdd={canWriteQueue}
            canReadSources={canReadSettings}
            onAdded={refresh}
            onConfigure={canReadSettings ? () => setTab('settings') : undefined}
          />
        </div>
      )}

      {canReadSettings && (
        <div {...tabPanelProps('torrents', 'settings', active === 'settings')}>
          <TorrentSettingsCard sources={sources} canWrite={canWriteSettings} onSourcesChanged={reloadSources} />
        </div>
      )}

      {detailId && (
        <TorrentDetailDialog
          key={detailId}
          id={detailId}
          open={detailOpen}
          canWrite={canWriteQueue}
          onClose={() => setDetailOpen(false)}
          onChanged={refresh}
        />
      )}
    </div>
  )
}

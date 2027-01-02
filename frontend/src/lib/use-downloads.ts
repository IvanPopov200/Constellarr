import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { toast } from '@/components/ui/toast'
import { api, changedEvent, errorMessage, isActiveJob, type DownloadPolicySnapshot, type Job, type Release } from '@/lib/api'
import { useEvents, type StreamData } from '@/lib/events'
import { withPositions } from '@/lib/queue-order'

// Polls load() on the delay interval() picks from the latest data; refresh() restarts it and drops any response in flight.
// With topics, an open event stream replaces the timer: an event for one of them, or a resync, loads again instead.
export function usePoll<T>(load: (signal: AbortSignal) => Promise<T>, interval: (data: T) => number, enabled = true, topics: string[] = []) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [version, setVersion] = useState(0)
  const latest = useRef({ load, interval, topics })
  useEffect(() => {
    latest.current = { load, interval, topics }
  })
  const refresh = useCallback(() => setVersion((current) => current + 1), [])
  const live = useEvents((topic) => {
    if (topic === 'resync' || latest.current.topics.includes(topic)) refresh()
  }, enabled && topics.length > 0)

  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    const poll = async () => {
      let delay = 5000
      try {
        const next = await latest.current.load(controller.signal)
        if (controller.signal.aborted) return
        setData(next)
        setError(null)
        delay = latest.current.interval(next)
      } catch (cause) {
        if (controller.signal.aborted) return
        setError(errorMessage(cause))
      }
      if (!live) timer = setTimeout(poll, document.hidden ? Math.max(delay, 15_000) : delay)
    }
    void poll()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [enabled, version, live])

  return { data, setData, error, refresh }
}

// Applies a transfer's streamed progress to its row; a row the list does not know yet loads the list again.
export function useProgress<T extends { id: string }>(
  topic: string,
  rows: T[] | null,
  patch: (row: T, data: StreamData) => T | null,
  setRows: (update: (current: T[] | null) => T[] | null) => void,
  refresh: () => void,
  enabled = true,
) {
  useEvents((name, data) => {
    if (name !== 'progress' || data.topic !== topic) return
    const row = rows?.find((item) => item.id === data.id)
    const next = row && patch(row, data)
    if (!next) return refresh()
    setRows((current) => current && current.map((item) => (item.id === next.id ? next : item)))
  }, enabled)
}

// Radix returns focus to whatever was focused when a dialog opened; when that is gone (or was the dialog's own autofocused input), focus drops to <body>.
// Once every dialog has closed, restore() puts such lost focus back.
function afterDialogs(restore: () => void) {
  const deadline = performance.now() + 10_000
  const check = () => {
    if (document.querySelector('[role="dialog"], [role="alertdialog"]')) {
      if (performance.now() < deadline) requestAnimationFrame(check)
      return
    }
    if (!document.activeElement || document.activeElement === document.body) restore()
  }
  window.setTimeout(check, 100)
}

// Snapshot a row's neighbours before an action that may move, swap or remove its controls.
// Calling the result returns lost focus to that row's first action (or prefer), a neighbour, or the page.
export function holdFocus(key: string, prefer = '[data-actions] button:not(:disabled)') {
  const keys = [...document.querySelectorAll<HTMLElement>('[data-row]')].map((row) => row.dataset.row)
  const at = keys.indexOf(key)
  return () =>
    afterDialogs(() => {
      for (const candidate of [key, keys[at + 1], keys[at - 1]]) {
        const row = candidate ? document.querySelector(`[data-row="${CSS.escape(candidate)}"]`) : null
        const target = row?.querySelector<HTMLElement>(prefer) ?? row?.querySelector<HTMLElement>('button')
        if (target) return target.focus()
      }
      document.getElementById('main-content')?.focus()
    })
}

// One row's in-flight action: names the pending action for its spinner, reports failures as an error toast, and keeps keyboard focus on the row.
export function useRowAction(row?: string) {
  const [pending, setPending] = useState<string | null>(null)
  const run = useCallback(async (name: string, action: () => Promise<unknown>, done?: string) => {
    const restore = row ? holdFocus(row) : null
    setPending(name)
    try {
      await action()
      if (done) toast(done, { tone: 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setPending(null)
      restore?.()
    }
  }, [row])
  return [pending, run] as const
}

// Rows ticked for a bulk action. Rows that left the list drop out, and Escape clears the rest unless a dialog is open.
export function useSelection<T extends { id: string }>(rows: T[]) {
  const [ids, setIds] = useState<Set<string>>(new Set())
  const selected = rows.filter((row) => ids.has(row.id))
  const count = selected.length
  useEffect(() => {
    if (count === 0) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented && !document.querySelector('[role="dialog"],[role="alertdialog"],[role="menu"]')) setIds(new Set())
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [count])
  // Ticks or clears several rows at once: one row's box, or a whole section's.
  const set = (targets: T[], on: boolean) =>
    setIds((current) => {
      const next = new Set(current)
      for (const row of targets) {
        if (on) next.add(row.id)
        else next.delete(row.id)
      }
      return next
    })
  return { selected, has: (row: T) => ids.has(row.id), set, clear: () => setIds(new Set()) }
}

// Runs one action over every row; a partial failure reports how many failed with the first reason.
export async function forEachRow<T>(rows: T[], call: (row: T) => Promise<unknown>, done: string) {
  const results = await Promise.allSettled(rows.map(call))
  const failed = results.filter((result) => result.status === 'rejected')
  if (failed.length > 0) throw new Error(`${failed.length} of ${rows.length} failed. ${errorMessage(failed[0].reason)}`)
  toast(done, { tone: 'success' })
}

type Ordered = { createdAt: string; updatedAt: string; done: boolean; position?: number }

// Live work keeps its queue order so rows never jump when paused: the places a user gave first, then the order added. History shows the latest first.
export function queueOrder(a: Ordered, b: Ordered) {
  if (a.done !== b.done) return a.done ? 1 : -1
  if (a.done) return Date.parse(b.updatedAt) - Date.parse(a.updatedAt)
  return (a.position ?? Infinity) - (b.position ?? Infinity) || Date.parse(a.createdAt) - Date.parse(b.createdAt)
}

const sortJobs = (jobs: Job[]) =>
  jobs
    .map((job) => ({ job, createdAt: job.createdAt, updatedAt: job.finishedAt ?? job.updatedAt, done: !isActiveJob(job), position: job.queuePosition }))
    .sort(queueOrder)
    .map((entry) => entry.job)

const queueTopics = ['downloads']

const patchJob = (job: Job, data: StreamData): Job | null =>
  job.bytesTotal > 0 ? { ...job, bytesDone: Math.round((job.bytesTotal * (data.percent ?? 0)) / 100), bytesPerSecond: data.bytesPerSecond ?? 0, step: data.step, stepPercent: data.stepPercent } : null

export function useDownloads(enabled = true) {
  const { data: jobs, setData, error, refresh } = usePoll(
    async (signal) => sortJobs(await api.listDownloads(signal)),
    (jobs) => (jobs.some(isActiveJob) ? 1500 : 5000),
    enabled,
    queueTopics,
  )
  useProgress('downloads', jobs, patchJob, setData, refresh, enabled)

  // A grab from a movie, series or album page changes the queue without going through this hook.
  useEffect(() => {
    window.addEventListener(changedEvent, refresh)
    return () => window.removeEventListener(changedEvent, refresh)
  }, [refresh])

  const apply = useCallback(
    (job: Job) => {
      // Action responses carry no library link; keep the one the list already has.
      setData((current) => {
        const link = job.link ?? current?.find((item) => item.id === job.id)?.link
        return sortJobs([...(current ?? []).filter((item) => item.id !== job.id), { ...job, link }])
      })
      refresh()
    },
    [refresh, setData],
  )

  const download = useCallback(async (release: Release) => {
    const job = await api.createDownload(release)
    if (job.protocol === 'usenet') apply(job)
  }, [apply])
  const retry = useCallback(async (job: Job) => apply(await api.retryDownload(job.id)), [apply])
  const pause = useCallback(async (job: Job) => apply(await api.pauseDownload(job.id)), [apply])
  const resume = useCallback(async (job: Job) => apply(await api.resumeDownload(job.id)), [apply])
  const cancel = useCallback(async (job: Job) => apply(await api.cancelDownload(job.id)), [apply])
  const reject = useCallback(async (job: Job) => apply(await api.rejectDownload(job.id)), [apply])
  const reorder = useCallback(
    async (ids: string[]) => {
      await api.reorderDownloads(ids)
      setData((current) => current && sortJobs(withPositions(current, ids)))
      refresh()
    },
    [refresh, setData],
  )

  return { jobs, error, refresh, download, retry, pause, resume, cancel, reject, reorder }
}

type PolicyState = { snapshot: DownloadPolicySnapshot | null; error: string | null }

let policy: PolicyState = { snapshot: null, error: null }
let policyVersion = 0
let policyTimer: ReturnType<typeof setInterval> | undefined
const policyListeners = new Set<() => void>()

function setPolicy(next: Partial<PolicyState>) {
  policy = { ...policy, ...next }
  for (const listener of policyListeners) listener()
}

// A poll that started before a pause, resume or save must not overwrite that newer snapshot.
async function loadPolicy() {
  const version = policyVersion
  try {
    const snapshot = await api.getDownloadPolicy()
    if (version === policyVersion) setPolicy({ snapshot, error: null })
  } catch (cause) {
    if (version === policyVersion) setPolicy({ error: errorMessage(cause) })
  }
}

function subscribePolicy(listener: () => void) {
  policyListeners.add(listener)
  if (policyListeners.size === 1) {
    void loadPolicy()
    policyTimer = setInterval(() => void loadPolicy(), 5000)
  }
  return () => {
    policyListeners.delete(listener)
    if (policyListeners.size === 0) clearInterval(policyTimer)
  }
}

const noSubscription = () => () => {}

// The global pause, speed cap and schedule, polled once however many components read it.
export function usePolicy(enabled = true) {
  const state = useSyncExternalStore(enabled ? subscribePolicy : noSubscription, () => policy)
  return {
    ...state,
    reload: loadPolicy,
    apply: (snapshot: DownloadPolicySnapshot) => {
      policyVersion += 1
      setPolicy({ snapshot, error: null })
    },
  }
}

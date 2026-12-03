import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { toast } from '@/components/ui/toast'
import { api, changedEvent, errorMessage, isActiveJob, type DownloadPolicySnapshot, type Job, type Release } from '@/lib/api'

// Polls load() on the delay interval() picks from the latest data; refresh() restarts it and drops any response in flight.
export function usePoll<T>(load: (signal: AbortSignal) => Promise<T>, interval: (data: T) => number, enabled = true) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [version, setVersion] = useState(0)
  const latest = useRef({ load, interval })
  useEffect(() => {
    latest.current = { load, interval }
  })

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
      timer = setTimeout(poll, document.hidden ? Math.max(delay, 15_000) : delay)
    }
    void poll()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [enabled, version])

  const refresh = useCallback(() => setVersion((current) => current + 1), [])
  return { data, setData, error, refresh }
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

// Live work keeps its queue order so rows never jump when paused; history shows the latest first.
export function queueOrder(a: { createdAt: string; updatedAt: string; done: boolean }, b: { createdAt: string; updatedAt: string; done: boolean }) {
  if (a.done !== b.done) return a.done ? 1 : -1
  return a.done ? Date.parse(b.updatedAt) - Date.parse(a.updatedAt) : Date.parse(a.createdAt) - Date.parse(b.createdAt)
}

const sortJobs = (jobs: Job[]) =>
  jobs
    .map((job) => ({ job, createdAt: job.createdAt, updatedAt: job.finishedAt ?? job.updatedAt, done: !isActiveJob(job) }))
    .sort(queueOrder)
    .map((entry) => entry.job)

export function useDownloads(enabled = true) {
  const { data: jobs, setData, error, refresh } = usePoll(
    async (signal) => sortJobs(await api.listDownloads(signal)),
    (jobs) => (jobs.some(isActiveJob) ? 1500 : 5000),
    enabled,
  )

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

  return { jobs, error, refresh, download, retry, pause, resume, cancel }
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

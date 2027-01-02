import { useEffect, useRef, useSyncExternalStore } from 'react'

export type StreamData = {
  id?: string
  topic?: string
  state?: string
  percent?: number
  bytesPerSecond?: number
  remainingSeconds?: number
  // Usenet only: the work going on beyond fetching, and its percentage once known.
  step?: string
  stepPercent?: number
  // Torrent progress only, sent while downloading and seeding.
  uploadBytesPerSecond?: number
  uploaded?: number
  peers?: number
  seeds?: number
  seedingSeconds?: number
  // Native self-update progress, sent on the updates topic.
  stage?: string
  targetVersion?: string
  fromVersion?: string
  backupId?: string
  message?: string
}
type Listener = (topic: string, data: StreamData) => void

const topics = ['downloads', 'torrents', 'movies', 'tv', 'music', 'subtitles', 'requests', 'recommendations', 'alerts', 'updates', 'progress', 'resync']
const listeners = new Set<Listener>()
const liveListeners = new Set<() => void>()
let source: EventSource | null = null
let live = false
let retry: ReturnType<typeof setTimeout> | undefined

function setLive(next: boolean) {
  if (live === next) return
  live = next
  for (const listener of liveListeners) listener()
}

function connect() {
  const stream = new EventSource('/api/v1/events')
  source = stream
  stream.onopen = () => setLive(true)
  stream.onerror = () => {
    setLive(false)
    // A refused stream is not retried by the browser; polling covers for it until the next attempt.
    if (stream.readyState === EventSource.CLOSED && source === stream) retry = setTimeout(connect, 30_000)
  }
  // Account changes belong to the auth provider, whichever page holds the stream open.
  stream.addEventListener('account', () => window.dispatchEvent(new Event('constellarr:account')))
  stream.addEventListener('signed-out', () => {
    stream.close()
    window.dispatchEvent(new Event('constellarr:unauthorized'))
  })
  for (const topic of topics) {
    stream.addEventListener(topic, (event) => {
      const data = JSON.parse((event as MessageEvent<string>).data) as StreamData
      for (const listener of listeners) listener(topic, data)
    })
  }
}

function subscribeLive(listener: () => void) {
  liveListeners.add(listener)
  return () => liveListeners.delete(listener)
}

// Delivers server events to listener while enabled and reports whether the stream is open; one stream serves every caller.
export function useEvents(listener: Listener, enabled = true) {
  const latest = useRef(listener)
  useEffect(() => {
    latest.current = listener
  })
  useEffect(() => {
    if (!enabled) return
    const forward: Listener = (topic, data) => latest.current(topic, data)
    listeners.add(forward)
    if (listeners.size === 1) connect()
    return () => {
      listeners.delete(forward)
      if (listeners.size > 0) return
      source?.close()
      source = null
      clearTimeout(retry)
      setLive(false)
    }
  }, [enabled])
  return useSyncExternalStore(subscribeLive, () => live) && enabled
}

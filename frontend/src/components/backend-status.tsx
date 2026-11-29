import { useEffect, useState } from 'react'
import { RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Callout, Spinner } from '@/components/ui/feedback'
import { useAuth } from '@/lib/auth-context'

type Health = 'connected' | 'degraded' | 'unreachable'

const healthyMs = 30_000
const troubledMs = 5_000

const messages = {
  degraded: { title: 'The database is unavailable', detail: 'Constellarr is running but cannot read or save anything until its database is back.' },
  unreachable: { title: 'Can’t reach the server', detail: 'Changes will not save until the connection is back. Checking again every few seconds.' },
}

// Re-checks the server on an interval (faster while something is wrong) and whenever the tab or network comes back.
function useBackendHealth() {
  const detailed = useAuth().can('monitoring.read')
  const [health, setHealth] = useState<Health>('connected')
  const [checking, setChecking] = useState(false)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    let timer: number | undefined
    const check = async () => {
      window.clearTimeout(timer)
      if (document.visibilityState !== 'visible') return
      let next: Health
      try {
        // Only monitoring roles may read database health; everyone else gets liveness.
        const response = await fetch(detailed ? '/api/v1/health' : '/healthz', { cache: 'no-store', signal: controller.signal })
        const body = (await response.json().catch(() => null)) as { status?: string } | null
        next = response.status === 503 && body?.status === 'degraded' ? 'degraded' : response.status >= 500 ? 'unreachable' : 'connected'
      } catch {
        if (controller.signal.aborted) return
        next = 'unreachable'
      }
      setHealth(next)
      setChecking(false)
      timer = window.setTimeout(check, next === 'connected' ? healthyMs : troubledMs)
    }
    const wake = () => void check()
    void check()
    window.addEventListener('online', wake)
    document.addEventListener('visibilitychange', wake)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
      window.removeEventListener('online', wake)
      document.removeEventListener('visibilitychange', wake)
    }
  }, [detailed, attempt])

  const retry = () => {
    setChecking(true)
    setAttempt((value) => value + 1)
  }
  return { health, checking, retry }
}

// Silent while healthy; a banner for every role when the server or its database is down.
export function BackendStatusBanner() {
  const { health, checking, retry } = useBackendHealth()
  if (health === 'connected') return null
  const message = messages[health]
  return (
    <Callout
      tone={health === 'degraded' ? 'warning' : 'danger'}
      title={message.title}
      live
      className="mb-6"
      action={
        <Button size="sm" variant="outline" onClick={retry} disabled={checking}>
          {checking ? <Spinner className="text-current" /> : <RefreshCwIcon data-icon="inline-start" />}
          Check now
        </Button>
      }
    >
      {message.detail}
    </Callout>
  )
}

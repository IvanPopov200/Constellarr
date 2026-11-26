import { useEffect, useState } from 'react'
import { errorMessage } from '@/lib/api'
import { permissionGroup, permissionLabel } from '@/lib/auth-api'

// Fetch once per mount (and on retry). Pass a module-level loader so the request does not repeat on every render.
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal)
      .then(value => {
        if (controller.signal.aborted) return
        setData(value)
        setError('')
      })
      .catch(cause => {
        if (!controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => controller.abort()
  }, [load, attempt])

  return { data, setData, error, retry: () => setAttempt(value => value + 1) }
}

// "Library: Read, Write · Downloads: Read" from raw permission keys.
export function permissionSummary(keys: string[]) {
  const groups = new Map<string, string[]>()
  for (const key of keys) groups.set(permissionGroup(key), [...(groups.get(permissionGroup(key)) ?? []), permissionLabel(key).split(': ')[1] ?? ''])
  return [...groups].map(([group, actions]) => `${group}: ${actions.filter(Boolean).join(', ')}`).join(' · ')
}

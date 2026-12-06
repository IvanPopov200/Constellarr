import { useEffect, useRef, useState } from 'react'
import { errorMessage } from '@/lib/api'
import { authApi, permissionGroup, permissionLabel } from '@/lib/auth-api'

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

  return {
    data,
    setData,
    error,
    retry: () => {
      setError('')
      setAttempt(value => value + 1)
    },
  }
}

// "Library: Read, Write · Downloads: Read" from raw permission keys.
export function permissionSummary(keys: string[]) {
  const groups = new Map<string, string[]>()
  for (const key of keys) groups.set(permissionGroup(key), [...(groups.get(permissionGroup(key)) ?? []), permissionLabel(key).split(': ')[1] ?? ''])
  return [...groups].map(([group, actions]) => `${group}: ${actions.filter(Boolean).join(', ')}`).join(' · ')
}

export const roleName = (name: string) => name.charAt(0).toUpperCase() + name.slice(1)

// After a row is removed, focus moves to the next row's first button, or to the fallback when the list is empty.
export function useRowFocus<F extends HTMLElement = HTMLButtonElement>(rows: unknown) {
  const list = useRef<HTMLUListElement>(null)
  const fallback = useRef<F>(null)
  const pending = useRef<number | null>(null)
  useEffect(() => {
    if (pending.current === null) return
    const buttons = [...(list.current?.children ?? [])].map(row => row.querySelector('button')).filter(button => button !== null)
    ;(buttons[Math.min(pending.current, buttons.length - 1)] ?? fallback.current)?.focus()
    pending.current = null
  }, [rows])
  return { list, fallback, removing: (index: number) => void (pending.current = index) }
}

export const loadTokens = (signal: AbortSignal) => authApi.listTokens(signal)

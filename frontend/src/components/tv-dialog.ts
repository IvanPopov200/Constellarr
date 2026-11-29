import { useCallback, useState } from 'react'

// State-driven dialogs stay mounted while they animate closed; every open gets a fresh key and so fresh state.
export function useDialog<T>() {
  const [state, setState] = useState<{ value: T; open: boolean; key: number } | null>(null)
  const show = useCallback((value: T) => setState({ value, open: true, key: Date.now() }), [])
  const hide = useCallback(() => {
    setState((current) => current && { ...current, open: false })
    window.setTimeout(() => setState((current) => (current?.open ? current : null)), 400)
  }, [])
  return [state, show, hide] as const
}


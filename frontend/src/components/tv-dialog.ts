import { useCallback, useState } from 'react'

// State-driven dialogs stay mounted while they animate closed; every open gets a fresh key and so fresh state.
export function useDialog<T>(initial?: T) {
  const [state, setState] = useState<{ value: T; open: boolean; key: number } | null>(() => (initial === undefined ? null : { value: initial, open: true, key: 0 }))
  const show = useCallback((value: T) => setState({ value, open: true, key: Date.now() }), [])
  const hide = useCallback(() => {
    setState((current) => current && { ...current, open: false })
    window.setTimeout(() => setState((current) => (current?.open ? current : null)), 400)
  }, [])
  return [state, show, hide] as const
}


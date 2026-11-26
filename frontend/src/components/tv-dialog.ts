import { useCallback, useEffect, useState } from 'react'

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

// These dialogs have no Radix trigger, so focus goes back to whatever opened them (a menu's own trigger for menu items).
export function useReturnFocus(open: boolean) {
  const [opener] = useState(() => {
    const active = document.activeElement as HTMLElement | null
    const menu = active?.closest('[role="menu"]')
    return menu ? document.querySelector<HTMLElement>(`[aria-controls="${menu.id}"]`) : active
  })
  useEffect(() => {
    if (!open) return
    return () => {
      window.setTimeout(() => {
        const focused = document.activeElement
        if (!focused || focused === document.body || focused.closest('[role="dialog"][data-state="closed"]')) opener?.focus({ preventScroll: true })
      })
    }
  }, [open, opener])
}

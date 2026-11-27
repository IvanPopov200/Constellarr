import { useCallback, useEffect, useRef } from 'react'
import { clearRouteQuery, readRouteQuery, routeOf } from '@/lib/navigation'

type ItemLink = {
  route: string
  // Null until the library has loaded.
  ids: string[] | null
  open: (id: string) => void
  close: () => void
  missing: () => void
}

// Follows #route?open=<id> links: Back closes the item again, and an id the library no longer has is reported.
export function useItemLink(link: ItemLink) {
  const latest = useRef(link)
  const followed = useRef(false)
  useEffect(() => {
    latest.current = link
  })
  const ready = link.ids !== null
  const route = link.route
  useEffect(() => {
    if (!ready) return
    const follow = (event?: HashChangeEvent) => {
      if (routeOf(window.location.hash) !== route) return
      const id = readRouteQuery().get('open')
      if (!id) return latest.current.close()
      if (!latest.current.ids?.includes(id)) {
        clearRouteQuery()
        return latest.current.missing()
      }
      followed.current = event !== undefined
      latest.current.open(id)
    }
    follow()
    window.addEventListener('hashchange', follow)
    return () => window.removeEventListener('hashchange', follow)
  }, [ready, route])
  // Closing returns to the page the link was followed from, or drops the query when the link opened the app.
  return useCallback(() => {
    if (readRouteQuery().get('open') === null) return
    if (followed.current) window.history.back()
    else clearRouteQuery()
  }, [])
}

import { useCallback, useEffect, useRef } from 'react'
import { clearRouteQuery, readRouteQuery, routeOf } from '@/lib/navigation'

type ItemLink = {
  route: string
  // Null until the library has loaded.
  ids: string[] | null
  // Loads an item the list does not hold yet, such as one added since the list loaded; resolves false when it is gone.
  fetch: (id: string) => Promise<boolean>
  open: (id: string) => void
  close: () => void
  missing: () => void
}

// Follows #route?open=<id> links and records items opened on the page: Back closes the item again, and an id the library no longer has is reported.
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
    const follow = async (event?: HashChangeEvent) => {
      if (routeOf(window.location.hash) !== route) return
      const id = readRouteQuery().get('open')
      if (!id) return latest.current.close()
      if (!latest.current.ids?.includes(id) && !(await latest.current.fetch(id))) {
        if (readRouteQuery().get('open') !== id) return
        clearRouteQuery()
        return latest.current.missing()
      }
      if (readRouteQuery().get('open') !== id) return
      followed.current = event !== undefined
      latest.current.open(id)
    }
    void follow()
    const onHash = (event: HashChangeEvent) => void follow(event)
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [ready, route])
  // An item opened on the page gets its own history entry too, so Back closes it instead of leaving the page.
  const opened = useCallback(
    (id: string) => {
      if (readRouteQuery().get('open') === id) return
      window.history.pushState(null, '', `#${route}?open=${encodeURIComponent(id)}`)
      followed.current = true
    },
    [route],
  )
  // Closing returns to the page the link was followed from, or drops the query when the link opened the app.
  const close = useCallback(() => {
    if (readRouteQuery().get('open') === null) return
    if (followed.current) window.history.back()
    else clearRouteQuery()
  }, [])
  return { opened, close }
}

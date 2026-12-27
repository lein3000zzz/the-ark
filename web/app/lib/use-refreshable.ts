import { useCallback, useRef, useState } from 'react'

/**
 * Data from a loader that can be asked for again from the browser. Asking the router
 * instead would put an error page in place of everything when the connection fails.
 *
 * load must stay the same function between renders and must not throw.
 */
export function useRefreshable<T>(loaded: T, load: () => Promise<T>) {
  const [fresh, setFresh] = useState<{ loaded: T; value: T } | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const busy = useRef(false)

  const refresh = useCallback(async () => {
    if (busy.current) {
      return
    }

    busy.current = true
    setRefreshing(true)

    const value = await load()

    busy.current = false
    setRefreshing(false)
    setFresh({ loaded, value })
  }, [loaded, load])

  // What the loader brings later, on a navigation, is newer than an earlier refresh.
  return { value: fresh?.loaded === loaded ? fresh.value : loaded, refreshing, refresh }
}

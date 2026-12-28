import { useCallback, useEffect, useRef, useState } from 'react'

import type { LiveEvent } from './live'
import { useEvents } from './use-events'

/** Longer than a loader takes. */
const RECENT_MS = 10_000

/** How the live events keep something up to date. Must stay the same object between renders. */
export interface LiveSource<T, Part> {
  /** Which parts an event says to load again. */
  stale: (event: LiveEvent) => Part[]
  /** Puts what an event brings in its place, unless what is there is as new. */
  apply: (data: T, event: LiveEvent) => T
  /**
   * Loads parts again. Returns what to do with them, which must keep what is there for those
   * that could not be loaded.
   */
  load: (parts: Part[], current: T) => Promise<(data: T) => T>
}

/** What a loader brought, kept up to date by the live events. */
export function useLive<T, Part>(loaded: T, source: LiveSource<T, Part>) {
  const [data, setData] = useState(loaded)
  const [seen, setSeen] = useState(loaded)
  const latest = useRef({ data, loaded })
  const waiting = useRef(new Set<Part>())
  const loading = useRef<Promise<void> | null>(null)
  // What was measured since the request that is running was sent.
  const missed = useRef<LiveEvent[]>([])
  const gone = useRef(false)
  const recent = useRef<{ at: number; event: LiveEvent }[]>([])

  // What the loader brings later, on a navigation, is newer.
  if (seen !== loaded) {
    setSeen(loaded)
    setData(loaded)
  }

  useEffect(() => {
    latest.current = { data, loaded }
  })

  // A loader may have read before something that was heard of while its answer was on the way.
  useEffect(() => {
    const events = recent.current.filter(({ at }) => at > Date.now() - RECENT_MS)

    if (events.length > 0) {
      setData(events.reduce((next, { event }) => source.apply(next, event), loaded))
    }
  }, [loaded, source])

  useEffect(() => {
    gone.current = false

    return () => {
      gone.current = true
    }
  }, [])

  /**
   * Loads parts again, and waits until they are there. Several calls in a row make no more
   * requests than it takes.
   */
  const reload = useCallback(
    (parts: Part[]): Promise<void> => {
      async function load() {
        while (waiting.current.size > 0 && !gone.current) {
          const now = [...waiting.current]
          const asked = latest.current

          waiting.current.clear()
          missed.current = []

          // One round after the other, so that an older answer never replaces a newer one.
          // oxlint-disable-next-line no-await-in-loop
          const update = await source.load(now, asked.data)

          // The page shows something else by now, which this may not belong to.
          if (latest.current.loaded !== asked.loaded) {
            for (const part of now) {
              waiting.current.add(part)
            }

            continue
          }

          const since = missed.current

          setData((current) => since.reduce(source.apply, update(current)))
        }

        loading.current = null
      }

      for (const part of parts) {
        waiting.current.add(part)
      }

      loading.current ??= load()

      return loading.current
    },
    [source],
  )

  useEvents((event) => {
    const parts = source.stale(event)

    if (parts.length > 0) {
      void reload(parts)

      return
    }

    const now = Date.now()

    recent.current = [
      ...recent.current.filter(({ at }) => at > now - RECENT_MS),
      { at: now, event },
    ]
    missed.current.push(event)
    setData((current) => source.apply(current, event))
  })

  return { data, reload }
}

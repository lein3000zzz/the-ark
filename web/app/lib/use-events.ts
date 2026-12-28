import { createContext, useContext, useEffect, useRef } from 'react'

import type { LiveEvent, LiveState } from './live'

export type EventHandler = (event: LiveEvent) => void

export interface Live {
  state: LiveState
  /** Returns a function that ends it. */
  subscribe: (handler: EventHandler) => () => void
}

/** One connection for the whole dashboard, held by LiveProvider. */
export const LiveContext = createContext<Live>({ state: 'connecting', subscribe: () => () => {} })

/**
 * Calls handler for everything that happens while the component is on the page. After a time
 * without a connection it gets a resync event, for which it has to load again what it shows.
 */
export function useEvents(handler: EventHandler) {
  const { subscribe } = useContext(LiveContext)
  const latest = useRef(handler)

  useEffect(() => {
    latest.current = handler
  })

  useEffect(() => subscribe((event) => latest.current(event)), [subscribe])
}

export const useLiveState = () => useContext(LiveContext).state

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'

import { createBrowserClient, fetchSession } from '~/api/client'
import { listen, type LiveState } from '~/lib/live'
import { loginPath } from '~/lib/next'
import { LiveContext, type EventHandler } from '~/lib/use-events'

const EVENTS_URL = '/api/v1/events'

interface LiveProviderProps {
  /** Whether there is someone to connect for. */
  active: boolean
  children: ReactNode
}

/** Holds the connection over which the API says what happens. */
export function LiveProvider({ active, children }: LiveProviderProps) {
  const navigate = useNavigate()
  const handlers = useRef(new Set<EventHandler>())
  const [state, setState] = useState<LiveState>('connecting')

  const subscribe = useCallback((handler: EventHandler) => {
    handlers.current.add(handler)

    return () => {
      handlers.current.delete(handler)
    }
  }, [])

  useEffect(() => {
    if (!active) {
      return
    }

    let closed = false

    async function checkSession() {
      const session = await fetchSession(createBrowserClient())

      if (!closed && session.state === 'signed-out') {
        void navigate(loginPath(window.location))
      }
    }

    const live = listen({
      open: () => new EventSource(EVENTS_URL),
      onState: setState,
      onEvent(event) {
        for (const handler of handlers.current) {
          handler(event)
        }
      },
      onRefused: () => void checkSession(),
    })

    window.addEventListener('online', live.retry)

    return () => {
      closed = true
      window.removeEventListener('online', live.retry)
      live.close()
      setState('connecting')
    }
  }, [active, navigate])

  const value = useMemo(() => ({ state, subscribe }), [state, subscribe])

  return <LiveContext value={value}>{children}</LiveContext>
}

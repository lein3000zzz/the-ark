import { useEffect, useState } from 'react'

import { attempt } from '~/api/attempt'
import { createBrowserClient } from '~/api/client'
import type { components } from '~/api/schema'

export type ConnectorView = components['schemas']['ConnectorView']

interface Loaded {
  connector: string
  widget: string | undefined
  /** The poll that it is of, and the try that brought it. */
  version: string
  view: ConnectorView | null
  failed: boolean
}

/**
 * What a plugin makes of the last poll of a connector, or of a widget about it. It is loaded again
 * when the connector was read again. What was loaded stays when a later try fails.
 */
export function usePluginView(connector: string, readAt: string | undefined, widget?: string) {
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [tries, setTries] = useState(0)
  const version = `${readAt ?? ''}/${tries}`

  useEffect(() => {
    let closed = false

    async function read() {
      const outcome = await attempt(
        createBrowserClient().GET('/api/v1/connectors/{id}/view', {
          params: { path: { id: connector }, query: widget ? { widget_id: widget } : {} },
        }),
      )

      if (!closed) {
        setLoaded((before) => ({
          connector,
          widget,
          version,
          view: outcome.ok ? outcome.data : isOf(before, connector, widget) ? before.view : null,
          failed: !outcome.ok,
        }))
      }
    }

    void read()

    return () => {
      closed = true
    }
  }, [connector, widget, version])

  // What was loaded for another connector is not for showing.
  const current = isOf(loaded, connector, widget) ? loaded : null

  return {
    view: current?.view ?? null,
    failed: current?.failed ?? false,
    retry: () => setTries((count) => count + 1),
  }
}

const isOf = (
  loaded: Loaded | null,
  connector: string,
  widget: string | undefined,
): loaded is Loaded => loaded?.connector === connector && loaded.widget === widget

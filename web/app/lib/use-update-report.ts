import { useCallback, useEffect, useState } from 'react'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type UpdateReport } from '~/api/client'

import { useEvents } from './use-events'

/**
 * What is known of new versions, or null until then. It is loaded once the page is there, as
 * nobody should wait for it, and again when there is news.
 */
export function useUpdateReport(): UpdateReport | null {
  const [report, setReport] = useState<UpdateReport | null>(null)

  const load = useCallback(async () => {
    const outcome = await attempt(createBrowserClient().GET('/api/v1/updates/status'))

    if (outcome.ok) {
      setReport(outcome.data)
    }
  }, [])

  useEffect(() => {
    const timer = setTimeout(load)

    return () => clearTimeout(timer)
  }, [load])

  useEvents(({ name }) => {
    if (name === 'update.changed' || name === 'resync') {
      void load()
    }
  })

  return report
}

import { useCallback } from 'react'

import { createBrowserClient } from '~/api/client'

import {
  addOlder,
  fetchAlertsPart,
  fetchOlder,
  staleAlertsParts,
  type AlertsData,
  type AlertsPart,
} from './alerts'
import { useLive, type LiveSource } from './use-live'

/** A part of the page, or incidents that are older than those that are shown. */
type Wanted = AlertsPart | 'older'

const SOURCE: LiveSource<AlertsData, Wanted> = {
  stale: staleAlertsParts,
  // What is measured is only of use to someone who makes a rule, for whom it is loaded then.
  apply: (data) => data,
  async load(wanted, current) {
    const client = createBrowserClient()
    const parts = wanted.filter((part) => part !== 'older')
    const [entries, older] = await Promise.all([
      Promise.all(
        parts.map(
          async (part) => [part, await fetchAlertsPart(client, part, current.history)] as const,
        ),
      ),
      wanted.includes('older') && current.history ? fetchOlder(client, current.history) : null,
    ])
    // For what could not be loaded, something old is better than nothing.
    const loaded = Object.fromEntries(entries.filter(([, value]) => value !== null))

    return (data) => {
      const next: AlertsData = { ...data, ...loaded }

      if (next.history && wanted.includes('older')) {
        next.history = older
          ? addOlder(next.history, older.page, older.limit)
          : { ...next.history, failed: true }
      }

      return next
    }
  },
}

/** What the loader brought, kept up to date by the live events. */
export function useAlerts(loaded: AlertsData) {
  const { data, reload } = useLive(loaded, SOURCE)

  return {
    data,
    reload: useCallback((parts: AlertsPart[]) => reload(parts), [reload]),
    loadOlder: useCallback(() => reload(['older']), [reload]),
  }
}

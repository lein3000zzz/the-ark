import { attempt } from '~/api/attempt'
import { createBrowserClient, type ApiClient } from '~/api/client'

import { useLive, type LiveSource } from './use-live'

/** How many alerts are firing, or null when nobody can say. */
export async function fetchFiring(client: ApiClient): Promise<number | null> {
  const outcome = await attempt(
    client.GET('/api/v1/alerts/incidents', {
      // Only the count is of interest, which does not depend on how many are listed.
      params: { query: { status: 'firing', limit: 1 } },
    }),
  )

  return outcome.ok ? outcome.data.firing_count : null
}

export const FIRING: LiveSource<number | null, 'count'> = {
  stale: ({ name }) => (name === 'alert.changed' || name === 'resync' ? ['count'] : []),
  // The events do not say how many there are.
  apply: (count) => count,
  async load() {
    const fresh = await fetchFiring(createBrowserClient())

    return (count) => fresh ?? count
  },
}

/** How many alerts are firing, kept up to date by the live events. */
export const useFiring = (loaded: number | null) => useLive(loaded, FIRING).data

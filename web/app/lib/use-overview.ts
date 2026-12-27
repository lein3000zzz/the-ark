import { createBrowserClient } from '~/api/client'

import {
  applyEvent,
  fetchPart,
  mergeOverview,
  staleParts,
  type LivePart,
  type OverviewData,
} from './overview'
import { useLive, type LiveSource } from './use-live'

const SOURCE: LiveSource<OverviewData, LivePart> = {
  stale: staleParts,
  apply: applyEvent,
  async load(parts) {
    const entries = await Promise.all(
      parts.map(async (part) => [part, await fetchPart(createBrowserClient(), part)] as const),
    )
    return (data) => mergeOverview(data, Object.fromEntries(entries))
  },
}

/** What the loader brought, kept up to date by the live events. */
export const useOverview = (loaded: OverviewData) => useLive(loaded, SOURCE)

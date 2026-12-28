import { createBrowserClient } from '~/api/client'

import { fetchEmbedsPart, staleEmbedsParts, type EmbedsData, type EmbedsPart } from './embeds'
import { useLive, type LiveSource } from './use-live'

const SOURCE: LiveSource<EmbedsData, EmbedsPart> = {
  stale: staleEmbedsParts,
  // What is measured is not on this page: the preview hears of it by itself.
  apply: (data) => data,
  async load(parts) {
    const entries = await Promise.all(
      parts.map(
        async (part) => [part, await fetchEmbedsPart(createBrowserClient(), part)] as const,
      ),
    )
    // For what could not be loaded, something old is better than nothing.
    const loaded = Object.fromEntries(entries.filter(([, value]) => value !== null))

    return (data) => ({ ...data, ...loaded })
  },
}

/** What the loader brought, kept up to date by the live events. */
export const useEmbeds = (loaded: EmbedsData) => useLive(loaded, SOURCE)

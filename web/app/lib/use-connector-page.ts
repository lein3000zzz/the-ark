import { useMemo } from 'react'

import { createBrowserClient } from '~/api/client'

import {
  applyToPage,
  fetchConnectorPage,
  isStale,
  mergePage,
  type ConnectorKind,
  type ConnectorPageData,
} from './connector-page'
import { useLive, type LiveSource } from './use-live'

/** What the loader of a connector's page brought, kept up to date by the live events. */
export function useConnectorPage(loaded: ConnectorPageData, kind: ConnectorKind) {
  const source = useMemo<LiveSource<ConnectorPageData, 'page'>>(
    () => ({
      stale: (event) => (isStale(event) ? ['page'] : []),
      apply: applyToPage,
      async load(_, { selected }) {
        const fresh = await fetchConnectorPage(createBrowserClient(), kind, selected)

        return (current) => mergePage(current, fresh)
      },
    }),
    [kind],
  )
  const { data, reload } = useLive(loaded, source)

  return {
    ...data,
    connector: data.connectors?.find(({ id }) => id === data.selected),
    reload: () => reload(['page']),
  }
}

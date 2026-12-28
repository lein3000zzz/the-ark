import { attempt } from '~/api/attempt'
import type { ApiClient, ConnectorBody, SnapshotBody } from '~/api/client'

import type { LiveEvent } from './live'
import { isOlder, withSnapshot } from './overview'
import { pagePath } from './plugins'

export type ConnectorKind = ConnectorBody['kind']

/** What the page of one kind of connector shows. */
export interface ConnectorPageData {
  /** The connectors of this kind, or null when they could not be loaded. */
  connectors: ConnectorBody[] | null
  /** The ID of the one that is shown. */
  selected: string | null
  /** What it said when it last answered. A poll that fails since then does not take it away. */
  shown: SnapshotBody | null
  /** Whether what it said could not be loaded, which is not the same as nothing. */
  failed?: boolean
}

/** Loads a page for the connector with an ID or, if there is none, for the first. */
export async function fetchConnectorPage(
  client: ApiClient,
  kind: ConnectorKind,
  wanted: string | null,
): Promise<ConnectorPageData> {
  const listed = await attempt(client.GET('/api/v1/connectors'))

  if (!listed.ok) {
    return { connectors: null, selected: wanted, shown: null }
  }

  const connectors = listed.data.connectors.filter((connector) => connector.kind === kind)
  const id = (connectors.find((connector) => connector.id === wanted) ?? connectors[0])?.id

  if (!id) {
    return { connectors, selected: null, shown: null }
  }

  const outcome = await attempt(client.GET('/api/v1/connectors/{id}', { params: { path: { id } } }))

  if (!outcome.ok) {
    return { connectors, selected: id, shown: null, failed: true }
  }

  const { connector, snapshot } = outcome.data

  return {
    // Read after the list, so it is newer.
    connectors: connectors.map((listedOne) => (listedOne.id === id ? connector : listedOne)),
    selected: id,
    shown: snapshot && snapshot.status !== 'error' ? snapshot : null,
  }
}

/** What a reload brought, over what is there. Something old is better than nothing. */
export function mergePage(current: ConnectorPageData, fresh: ConnectorPageData): ConnectorPageData {
  if (!fresh.connectors) {
    return current
  }

  const same = fresh.selected === current.selected

  return { ...fresh, shown: fresh.shown ?? (same ? current.shown : null) }
}

export function applyToPage(data: ConnectorPageData, event: LiveEvent): ConnectorPageData {
  if (event.name !== 'connector.snapshot' || !data.connectors) {
    return data
  }

  const { connector_id, snapshot } = event.data
  const news =
    connector_id === data.selected &&
    snapshot.status !== 'error' &&
    !isOlder(snapshot.recorded_at, data.shown?.recorded_at)

  return {
    ...data,
    connectors: withSnapshot(data.connectors, event.data),
    shown: news ? snapshot : data.shown,
  }
}

export const isStale = ({ name }: LiveEvent): boolean =>
  name === 'connector.changed' || name === 'resync'

/** The page of a kind of connector, with one of them open. */
export const connectorPath = (kind: ConnectorKind, id: string): string =>
  `${pagePath(kind)}?connector=${encodeURIComponent(id)}`

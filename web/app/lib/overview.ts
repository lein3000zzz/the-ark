import { attempt } from '~/api/attempt'
import {
  fetchHealth,
  fetchMeta,
  type ApiClient,
  type BookmarkBody,
  type ConnectorBody,
  type HealthReport,
  type LiveEvents,
  type MetaReport,
  type SnapshotBody,
  type WidgetBody,
} from '~/api/client'

import type { LiveEvent } from './live'
import { neededParts } from './widget-config'

/** What the overview shows. A part is null when it could not be loaded. */
export interface OverviewData {
  health: HealthReport | null
  installation: MetaReport | null
  widgets: WidgetBody[] | null
  bookmarks: BookmarkBody[] | null
  connectors: ConnectorBody[] | null
  summaries: Summaries | null
}

/** The last snapshot of each connector, with what the widgets show, or null if it was not loaded. */
export type Summaries = Record<string, SnapshotBody | null>

/** The parts that change while the page is open. */
export type LivePart = 'widgets' | 'bookmarks' | 'connectors' | 'summaries'

export const LIVE_PARTS: LivePart[] = ['widgets', 'bookmarks', 'connectors', 'summaries']

/** As many probes as the API sends with a bookmark. */
const RECENT_PROBES = 30

export async function fetchPart<Part extends LivePart>(
  client: ApiClient,
  part: Part,
): Promise<OverviewData[Part]> {
  const parts: { [Name in LivePart]: () => Promise<OverviewData[Name]> } = {
    async widgets() {
      const outcome = await attempt(client.GET('/api/v1/widgets'))

      return outcome.ok ? outcome.data.widgets : null
    },
    async bookmarks() {
      const outcome = await attempt(client.GET('/api/v1/bookmarks'))

      return outcome.ok ? outcome.data.bookmarks : null
    },
    async connectors() {
      const outcome = await attempt(client.GET('/api/v1/connectors'))

      return outcome.ok ? outcome.data.connectors : null
    },
    summaries: () => fetchSummaries(client),
  }

  return parts[part]()
}

async function fetchSummaries(client: ApiClient): Promise<Summaries | null> {
  const listed = await attempt(client.GET('/api/v1/connectors'))

  if (!listed.ok) {
    return null
  }

  const entries = await Promise.all(
    listed.data.connectors
      .filter(({ enabled }) => enabled)
      .map(async ({ id }) => {
        const outcome = await attempt(
          client.GET('/api/v1/connectors/{id}', { params: { path: { id } } }),
        )
        if (!outcome.ok) {
          return [[id, null] as const]
        }

        const { snapshot } = outcome.data

        return snapshot ? [[id, snapshot] as const] : []
      }),
  )

  return Object.fromEntries(entries.flat())
}

/** What was loaded again. For what could not be, something old is better than nothing. */
export function mergeOverview(data: OverviewData, fresh: Partial<OverviewData>): OverviewData {
  const loaded = Object.fromEntries(Object.entries(fresh).filter(([, value]) => value !== null))
  const summaries =
    fresh.summaries &&
    Object.fromEntries(
      Object.entries(fresh.summaries).map(([id, summary]) => [
        id,
        summary ?? data.summaries?.[id] ?? null,
      ]),
    )

  return trimmed({ ...data, ...loaded, ...(summaries && { summaries }) })
}

/**
 * Without what no widget shows, such as the lists of machines. They may be long, and most of the
 * time they are only for the connector's own page.
 */
function trimmed(data: OverviewData): OverviewData {
  const { widgets, connectors, summaries } = data

  return {
    ...data,
    summaries:
      summaries &&
      Object.fromEntries(
        Object.entries(summaries).map(([id, snapshot]) => {
          const connector = connectors?.find((candidate) => candidate.id === id)

          // One that was added a moment ago is not listed yet, and what it is not known.
          return [
            id,
            snapshot && connector ? withParts(snapshot, neededParts(widgets, connector)) : snapshot,
          ]
        }),
      ),
  }
}

/** It stays the same object if there is nothing to leave out. */
function withParts(snapshot: SnapshotBody, parts: string[]): SnapshotBody {
  const entries = Object.entries(snapshot.payload)
  const kept = entries.filter(([name]) => parts.includes(name))

  return kept.length === entries.length
    ? snapshot
    : { ...snapshot, payload: Object.fromEntries(kept) }
}

export async function fetchOverview(client: ApiClient): Promise<OverviewData> {
  const [health, installation, widgets, bookmarks, connectors, summaries] = await Promise.all([
    fetchHealth(client),
    fetchMeta(client),
    fetchPart(client, 'widgets'),
    fetchPart(client, 'bookmarks'),
    fetchPart(client, 'connectors'),
    fetchPart(client, 'summaries'),
  ])

  return trimmed({ health, installation, widgets, bookmarks, connectors, summaries })
}

/** Which parts an event says to load again. */
export function staleParts(event: LiveEvent): LivePart[] {
  switch (event.name) {
    case 'resync':
      return LIVE_PARTS
    case 'bookmark.changed':
      return ['bookmarks']
    case 'connector.changed':
      return ['connectors', 'summaries']
    case 'widget.changed':
      // One that was changed may show more of its connectors. In another order, they do not.
      return event.data.action === 'reordered' ? ['widgets'] : ['widgets', 'summaries']
    default:
      return []
  }
}

/** Puts a new measurement in its place. The other events do not say enough for that. */
export function applyEvent(data: OverviewData, event: LiveEvent): OverviewData {
  switch (event.name) {
    case 'bookmark.probe':
      return { ...data, bookmarks: data.bookmarks && withProbe(data.bookmarks, event.data) }
    case 'connector.snapshot':
      return trimmed({
        ...data,
        connectors: data.connectors && withSnapshot(data.connectors, event.data),
        summaries: data.summaries && withSummary(data.summaries, event.data),
      })
    default:
      return data
  }
}

export function withProbe(
  bookmarks: BookmarkBody[],
  { bookmark_id, probe, uptime_24h_pct }: LiveEvents['bookmark.probe'],
): BookmarkBody[] {
  return bookmarks.map((bookmark) => {
    if (bookmark.id !== bookmark_id || isOlder(probe.checked_at, bookmark.last?.checked_at)) {
      return bookmark
    }

    const point = { at: probe.checked_at, latency_ms: probe.latency_ms }

    return {
      ...bookmark,
      last: probe,
      recent: [...bookmark.recent, point].slice(-RECENT_PROBES),
      uptime_24h_pct: uptime_24h_pct ?? bookmark.uptime_24h_pct,
    }
  })
}

function withSummary(
  summaries: Summaries,
  { connector_id, snapshot }: LiveEvents['connector.snapshot'],
): Summaries {
  return isOlder(snapshot.recorded_at, summaries[connector_id]?.recorded_at)
    ? summaries
    : { ...summaries, [connector_id]: snapshot }
}

export function withSnapshot(
  connectors: ConnectorBody[],
  { connector_id, snapshot, reason }: LiveEvents['connector.snapshot'],
): ConnectorBody[] {
  return connectors.map((connector) =>
    connector.id !== connector_id || isOlder(snapshot.recorded_at, connector.last_polled_at)
      ? connector
      : {
          ...connector,
          last_status: snapshot.status,
          last_error: reason ?? '',
          last_polled_at: snapshot.recorded_at,
        },
  )
}

/** Whether what came is not news: the list that was loaded last had it already. */
export function isOlder(at: string, known: string | null | undefined): boolean {
  return !!known && Date.parse(at) <= Date.parse(known)
}

/** The bookmarks by group, in the order in which the groups first appear. */
export function groupBookmarks(bookmarks: BookmarkBody[]): [string, BookmarkBody[]][] {
  const groups = new Map<string, BookmarkBody[]>()

  for (const bookmark of bookmarks) {
    groups.set(bookmark.group_name, [...(groups.get(bookmark.group_name) ?? []), bookmark])
  }

  return [...groups]
}

import type { ChartData } from './chart'

/** What a snapshot of Grafana has in it. The API's document leaves that to each connector. */
export interface GrafanaPayload {
  summary: GrafanaSummary
  alerts: GrafanaAlert[]
  rule_problems: GrafanaRuleProblem[]
  queries: GrafanaReading[]
  dashboards: GrafanaDashboard[]
  datasources: GrafanaDatasource[]
  notes: { part: string; message: string }[]
}

/** The numbers of alerts are of rules. A null is what is not known. */
export interface GrafanaSummary {
  version: string
  database: string
  alerts_total: number | null
  alerts_firing: number | null
  alerts_pending: number | null
  alerts_normal: number | null
  alerts_nodata: number | null
  alerts_error: number | null
  dashboards_count: number | null
  datasources_count: number | null
  queries_total: number
  queries_failed: number
}

export interface GrafanaAlert {
  name: string
  state: 'firing' | 'pending'
  /** Why it fires, if not for its condition, such as nodata. */
  reason: string
  labels: Record<string, string>
  summary: string
  folder: string
  active_since: string | null
  silenced: boolean
  rule_uid: string
  rule_url: string
  silence_url: string
}

export interface GrafanaRuleProblem {
  name: string
  health: 'error' | 'nodata'
  message: string
  rule_url: string
}

/** What a query brought. */
export interface GrafanaReading {
  id: string
  title: string
  unit: string
  datasource_uid: string
  error: string
  /** The latest number of the first series, or null when there is none that is recent. */
  value: number | null
  at: string | null
  series: { name: string; value: number | null }[]
  series_total: number
  /** The last hour of the first series. */
  times: number[]
  values: (number | null)[]
}

export interface GrafanaDashboard {
  uid: string
  title: string
  folder: string
  tags: string[]
  starred: boolean
  url: string
}

export interface GrafanaDatasource {
  uid: string
  name: string
  type: string
  is_default: boolean
}

type Payload = Record<string, unknown> | undefined

/** The summary of a snapshot, or null if there is none, as after a poll that failed. */
export function grafanaSummary(payload: Payload): GrafanaSummary | null {
  const summary = payload?.summary

  return typeof summary === 'object' && summary !== null ? (summary as GrafanaSummary) : null
}

export function grafanaPayload(payload: Payload): GrafanaPayload | null {
  return payload &&
    grafanaSummary(payload) &&
    [
      payload.alerts,
      payload.rule_problems,
      payload.queries,
      payload.dashboards,
      payload.datasources,
      payload.notes,
    ].every(Array.isArray)
    ? (payload as unknown as GrafanaPayload)
    : null
}

/** The key that the API keeps the numbers of a query under. */
export const queryMetric = (id: string): string => `query.${id}`

/** The last hour of a query, as Grafana had it. */
export const lastHour = ({ times, values }: GrafanaReading): ChartData => ({ times, values })

/** The tags of the dashboards, those of the most of them first. */
export function tagsOf(dashboards: GrafanaDashboard[]): string[] {
  const counts = new Map<string, number>()

  for (const tag of dashboards.flatMap(({ tags }) => tags)) {
    counts.set(tag, (counts.get(tag) ?? 0) + 1)
  }

  return [...counts]
    .toSorted(([a, many], [b, more]) => more - many || (a < b ? -1 : 1))
    .map(([tag]) => tag)
}

export function filterDashboards(
  dashboards: GrafanaDashboard[],
  tag: string,
  query: string,
): GrafanaDashboard[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)

  return dashboards.filter(({ title, folder, tags }) => {
    const text = [title, folder, ...tags].join(' ').toLowerCase()

    return (tag === '' || tags.includes(tag)) && words.every((word) => text.includes(word))
  })
}

/** What fires before what is about to, and what is silenced last. */
export const listedAlerts = (alerts: GrafanaAlert[]): GrafanaAlert[] =>
  alerts.toSorted(
    (a, b) =>
      Number(a.silenced) - Number(b.silenced) ||
      Number(b.state === 'firing') - Number(a.state === 'firing'),
  )

/** Those that someone starred come first, in the order that Grafana has them in. */
export const listedDashboards = (dashboards: GrafanaDashboard[]): GrafanaDashboard[] =>
  dashboards.toSorted((a, b) => Number(b.starred) - Number(a.starred))

/** A query as it is in the config. */
export interface GrafanaQuery {
  id: string
  title: string
  datasource_uid: string
  expr: string
  unit?: string
  legend?: string
}

export const MAX_QUERIES = 12

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null

const text = (value: unknown): string => (typeof value === 'string' ? value : '')

/** The queries of a config that was saved. */
export function queriesOf(config: Record<string, unknown>): GrafanaQuery[] {
  return Array.isArray(config.queries)
    ? config.queries.filter(isObject).map((query) => ({
        id: text(query.id),
        title: text(query.title),
        datasource_uid: text(query.datasource_uid),
        expr: text(query.expr),
        unit: text(query.unit),
        legend: text(query.legend),
      }))
    : []
}

/** A few characters that nothing else ends with. */
const ending = (): string =>
  Math.floor(Math.random() * 36 ** 5)
    .toString(36)
    .padStart(5, '0')

/**
 * Gives each new query an ID that the API accepts. Its history hangs on that, so one that is there
 * already stays as it is, whatever becomes of the title. A new one is never that of a query that
 * was removed, whose numbers are still kept.
 */
export function withIds(queries: GrafanaQuery[]): GrafanaQuery[] {
  return queries.map((query) => {
    if (query.id) {
      return query
    }

    const name = query.title
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .slice(0, 40)
      .replace(/^-|-$/g, '')

    return { ...query, id: `${name || 'metric'}-${ending()}` }
  })
}

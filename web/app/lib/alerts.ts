import { attempt } from '~/api/attempt'
import type {
  AlertChannelList,
  AlertIncidentBody,
  AlertIncidentList,
  AlertMuteBody,
  AlertRuleBody,
  AlertRuleSettings,
  AlertSettingsBody,
  AlertSignalList,
  AlertSourceBody,
  ApiClient,
  BookmarkBody,
  ConnectorBody,
  StarterRuleBody,
} from '~/api/client'

import type { LiveEvent } from './live'

/** How many incidents that are over are loaded at a time. */
export const HISTORY_PAGE = 25
/** The most that the API returns at a time. */
const MAX_PAGE = 200

/** What is over, the newest first. */
export interface AlertHistory {
  incidents: AlertIncidentBody[]
  /** Whether there are older ones. */
  more: boolean
  /** Whether the last try to load older ones failed. */
  failed: boolean
}

/** What the page of the alerts shows. A part is null when it could not be loaded. */
export interface AlertsData {
  firing: AlertIncidentList | null
  history: AlertHistory | null
  rules: AlertRuleBody[] | null
  pack: StarterRuleBody[] | null
  channels: AlertChannelList | null
  mutes: AlertMuteBody[] | null
  settings: AlertSettingsBody | null
  signals: AlertSignalList | null
  /** These two have the names of what is not watched now, which a rule can be about all the same. */
  connectors: ConnectorBody[] | null
  bookmarks: BookmarkBody[] | null
}

export type AlertsPart = keyof AlertsData

export const ALERTS_PARTS: AlertsPart[] = [
  'firing',
  'history',
  'rules',
  'pack',
  'channels',
  'mutes',
  'settings',
  'signals',
  'connectors',
  'bookmarks',
]

const timeOf = ({ started_at }: AlertIncidentBody): number => Date.parse(started_at)

/** Incidents without those that are there twice, the newest first. */
function sorted(incidents: AlertIncidentBody[]): AlertIncidentBody[] {
  const known = new Map(incidents.map((incident) => [incident.id, incident]))

  return [...known.values()].toSorted((a, b) => timeOf(b) - timeOf(a))
}

/** How many to ask for to have again what is shown. */
const historyLimit = (history: AlertHistory | null): number =>
  Math.min(Math.max(history?.incidents.length ?? 0, HISTORY_PAGE), MAX_PAGE)

/** Puts the newest ones in place. Those that are older than all of them stay as they are. */
export function refreshHistory(
  known: AlertHistory | null,
  page: AlertIncidentBody[],
  limit: number,
): AlertHistory {
  const last = page.at(-1)

  if (page.length < limit || !last) {
    return { incidents: page, more: false, failed: false }
  }

  const older = (known?.incidents ?? []).filter((incident) => timeOf(incident) <= timeOf(last))
  const incidents = sorted([...older, ...page])

  return {
    incidents,
    more: incidents.length > page.length ? (known?.more ?? true) : true,
    failed: false,
  }
}

/**
 * What to ask for to get older ones. Several can begin at once, and a page can end between them. So
 * this asks for the last ones again, too.
 */
export function olderQuery({ incidents }: AlertHistory) {
  const last = incidents.at(-1)
  const end = last ? timeOf(last) : 0
  const again = incidents.filter((incident) => timeOf(incident) <= end).length

  return {
    before: new Date(end + 1).toISOString(),
    limit: Math.min(HISTORY_PAGE + again, MAX_PAGE),
  }
}

export const addOlder = (
  known: AlertHistory,
  page: AlertIncidentBody[],
  limit: number,
): AlertHistory => ({
  incidents: sorted([...known.incidents, ...page]),
  more: page.length >= limit,
  failed: false,
})

export async function fetchOlder(client: ApiClient, known: AlertHistory) {
  const query = olderQuery(known)
  const outcome = await attempt(
    client.GET('/api/v1/alerts/incidents', {
      params: { query: { status: 'resolved', ...query } },
    }),
  )

  return outcome.ok ? { page: outcome.data.incidents, limit: query.limit } : null
}

/** Loads one part. For what is over, it matters how much of it is shown already. */
export async function fetchAlertsPart<Part extends AlertsPart>(
  client: ApiClient,
  part: Part,
  history: AlertHistory | null = null,
): Promise<AlertsData[Part]> {
  const parts: { [Name in AlertsPart]: () => Promise<AlertsData[Name]> } = {
    async firing() {
      const outcome = await attempt(
        client.GET('/api/v1/alerts/incidents', {
          params: { query: { status: 'firing', limit: MAX_PAGE } },
        }),
      )

      return outcome.ok ? outcome.data : null
    },
    async history() {
      const limit = historyLimit(history)
      const outcome = await attempt(
        client.GET('/api/v1/alerts/incidents', {
          params: { query: { status: 'resolved', limit } },
        }),
      )

      return outcome.ok ? refreshHistory(history, outcome.data.incidents, limit) : null
    },
    async rules() {
      const outcome = await attempt(client.GET('/api/v1/alerts/rules'))

      return outcome.ok ? outcome.data.rules : null
    },
    async pack() {
      const outcome = await attempt(client.GET('/api/v1/alerts/starter-pack'))

      return outcome.ok ? outcome.data.rules : null
    },
    async channels() {
      const outcome = await attempt(client.GET('/api/v1/alerts/channels'))

      return outcome.ok ? outcome.data : null
    },
    async mutes() {
      const outcome = await attempt(client.GET('/api/v1/alerts/mutes'))

      return outcome.ok ? outcome.data.mutes : null
    },
    async settings() {
      const outcome = await attempt(client.GET('/api/v1/alerts/settings'))

      return outcome.ok ? outcome.data : null
    },
    async signals() {
      const outcome = await attempt(client.GET('/api/v1/alerts/signals'))

      return outcome.ok ? outcome.data : null
    },
    async connectors() {
      const outcome = await attempt(client.GET('/api/v1/connectors'))

      return outcome.ok ? outcome.data.connectors : null
    },
    async bookmarks() {
      const outcome = await attempt(client.GET('/api/v1/bookmarks'))

      return outcome.ok ? outcome.data.bookmarks : null
    },
  }

  return parts[part]()
}

export async function fetchAlertsPage(client: ApiClient): Promise<AlertsData> {
  const entries = await Promise.all(
    ALERTS_PARTS.map(async (part) => [part, await fetchAlertsPart(client, part)] as const),
  )

  return Object.fromEntries(entries) as unknown as AlertsData
}

const WITH_ALERTS: AlertsPart[] = [
  'firing',
  'history',
  'rules',
  'pack',
  'channels',
  'mutes',
  'settings',
]

/** Which parts an event says to load again. */
export function staleAlertsParts(event: LiveEvent): AlertsPart[] {
  switch (event.name) {
    case 'resync':
      return ALERTS_PARTS
    case 'alert.changed':
      return WITH_ALERTS
    // The rules about something go away with it.
    case 'bookmark.changed':
      return ['bookmarks', 'signals', 'rules']
    case 'connector.changed':
      return ['connectors', 'signals', 'rules']
    // There may be other channels to choose from, and other things to look at.
    case 'plugins.changed':
      return ['channels', 'signals']
    default:
      return []
  }
}

/** Something that a rule can be about. */
export interface AlertSource extends AlertSourceBody {
  /** Whether it is looked at now. Nothing is known of one that is not. */
  watched: boolean
}

/** Everything that a rule can be about, also what is paused or not checked. */
export function alertSources({ signals, connectors, bookmarks }: AlertsData): AlertSource[] {
  const watched = (signals?.sources ?? []).map((source) => ({ ...source, watched: true }))
  const known = new Set(watched.map(({ source_id }) => source_id))
  const others: AlertSource[] = [
    ...(bookmarks ?? []).map(({ id, title }) => ({
      source_kind: 'bookmark' as const,
      source_id: id,
      source_name: title,
      connector_kind: '',
    })),
    ...(connectors ?? []).map(({ id, name, kind }) => ({
      source_kind: 'connector' as const,
      source_id: id,
      source_name: name,
      connector_kind: kind,
    })),
  ]
    .filter(({ source_id }) => !known.has(source_id))
    .map((source) => ({ ...source, status: 'unknown', signals: [], watched: false }))

  return [...watched, ...others].toSorted(
    (a, b) =>
      a.source_kind.localeCompare(b.source_kind, 'en') ||
      a.source_name.localeCompare(b.source_name, 'en'),
  )
}

interface Mutable {
  muted_until: string | null
  mute_until_recovered: boolean
}

/** Whether something is muted by itself. The time until which it was may have passed. */
export const isMuted = ({ muted_until, mute_until_recovered }: Mutable, now: number): boolean =>
  mute_until_recovered || (muted_until !== null && Date.parse(muted_until) > now)

export type RuleState = 'off' | 'muted' | 'firing' | 'pending' | 'ok'

/** How a rule is doing, in one word. */
export function ruleState(rule: AlertRuleBody, now: number): RuleState {
  if (!rule.enabled) {
    return 'off'
  }

  if (isMuted(rule, now)) {
    return 'muted'
  }

  if (rule.firing > 0) {
    return 'firing'
  }

  return rule.pending > 0 ? 'pending' : 'ok'
}

/** What the API needs to store a rule as it is. */
export const settingsOfRule = (rule: AlertRuleBody): AlertRuleSettings => ({
  name: rule.name,
  enabled: rule.enabled,
  severity: rule.severity,
  rule_type: rule.rule_type,
  target_scope: rule.target_scope,
  source_kind: rule.source_kind,
  ...(rule.connector_kind && { connector_kind: rule.connector_kind }),
  ...(rule.source_id && { source_id: rule.source_id }),
  ...(rule.signal_key && { signal_key: rule.signal_key }),
  ...(rule.entity_pattern && { entity_pattern: rule.entity_pattern }),
  config: rule.config,
  channel_ids: rule.channel_ids,
})

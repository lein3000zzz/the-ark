import { attempt } from '~/api/attempt'
import {
  fetchMeta,
  type ApiClient,
  type BookmarkBody,
  type ConnectorBody,
  type EmbedBody,
  type EmbedSettings,
  type PluginField,
  type PluginManifest,
  type WidgetBody,
} from '~/api/client'

import type { ConnectorKind } from './connector-page'
import type { EmbedOptions } from './embed'
import { queriesOf } from './grafana'
import type { LiveEvent } from './live'
import { ownerOfEmbed, ownerOfWidget } from './plugins'
import { pinOf } from './widget-config'
import { groupOf } from './widgets'

/** The kinds that this app knows by itself. A plugin may bring others. */
export type EmbedKind =
  | 'system_health'
  | 'bookmarks'
  | 'bookmark_status'
  | 'proxmox_overview'
  | 'tailscale_overview'
  | 'grafana_alerts'
  | 'grafana_metric'
  | 'cliproxy_overview'
export type EmbedConfig = EmbedBody['config']

/** Something that stays hidden unless it is asked for. */
interface Reveal {
  option: 'show_names' | 'show_links' | 'show_alert_names'
  label: string
  hint: string
}

export interface EmbedInfo {
  title: string
  summary: string
  /** What no setting puts on it. */
  hidden: string
  reveal?: Reveal
  /** The kind of connector it is about, or that it is about one bookmark. */
  source?: ConnectorKind | 'bookmark'
  /** The height of a frame that most of them fit into. */
  height: number
  /** What the plugin asks for, if this app does not know the kind by itself. */
  fields?: PluginField[]
}

const NAMED_NODES = 230
const NAMED_ALERTS = 80

const LINKS: Reveal = {
  option: 'show_links',
  label: 'Show links',
  hint: 'Strangers learn the addresses of the bookmarks. Without this they see the titles alone.',
}

export const EMBEDS: Record<EmbedKind, EmbedInfo> = {
  system_health: {
    title: 'System health',
    summary: 'Whether The Ark and its database are up.',
    hidden: 'the version, the address and the time that the database takes',
    height: 160,
  },
  bookmarks: {
    title: 'Bookmarks',
    summary: 'All of your services or a group of them, and whether each is up.',
    hidden: 'what is checked and how, descriptions, icons, and why something is down',
    reveal: LINKS,
    height: 420,
  },
  bookmark_status: {
    title: 'Bookmark status',
    summary: 'Whether one service is up, and how fast it answers.',
    hidden: 'what is checked and how, the description, the icon, and why it is down',
    reveal: LINKS,
    source: 'bookmark',
    height: 190,
  },
  proxmox_overview: {
    title: 'Proxmox',
    summary: 'How many nodes and guests are running, and how busy they are.',
    hidden: 'virtual machines and containers by name, addresses, versions, and errors',
    reveal: {
      option: 'show_names',
      label: 'Show the nodes by name',
      hint: 'Adds each node with its own usage. Without this there are only totals.',
    },
    source: 'proxmox',
    height: 330,
  },
  tailscale_overview: {
    title: 'Tailscale',
    summary: 'How many devices are online, and whether keys expire.',
    hidden: 'devices, people, addresses, the name of the tailnet, and errors',
    source: 'tailscale',
    height: 220,
  },
  grafana_alerts: {
    title: 'Grafana alerts',
    summary: 'How many alerts are firing or about to.',
    hidden: 'labels, folders, the address of Grafana, and errors',
    reveal: {
      option: 'show_alert_names',
      label: 'Show the names of alerts that fire',
      hint: 'Only their names. Without this there are only numbers.',
    },
    source: 'grafana',
    height: 180,
  },
  grafana_metric: {
    title: 'Grafana metric',
    summary: 'One of the numbers that a Grafana connector reads, over the last hour.',
    hidden: 'the expression, the data source, the names of series, and errors',
    source: 'grafana',
    height: 330,
  },
  cliproxy_overview: {
    title: 'CLIProxy',
    summary: 'Requests in flight, healthy accounts, and what is left of the quotas.',
    hidden: 'accounts, keys, models, the address of the proxy, and errors',
    source: 'cliproxy',
    height: 260,
  },
}

export const EMBED_KINDS = Object.keys(EMBEDS) as EmbedKind[]

const isEmbedKind = (value: string): value is EmbedKind => Object.hasOwn(EMBEDS, value)

const NO_PLUGINS: PluginManifest[] = []
const PLUGIN_HEIGHT = 260

/** What an embed of a kind is, or undefined if neither this app nor a plugin knows it. */
export function embedInfo(
  kind: string,
  plugins: PluginManifest[] = NO_PLUGINS,
): EmbedInfo | undefined {
  if (isEmbedKind(kind)) {
    return EMBEDS[kind]
  }

  const plugin = ownerOfEmbed(plugins, kind)
  const spec = plugin?.embed_specs.find((candidate) => candidate.kind === kind)

  return (
    plugin &&
    spec && {
      title: spec.title,
      summary: spec.description,
      hidden: 'addresses, the settings and credentials of the connector, and errors',
      source: plugin.id,
      height: PLUGIN_HEIGHT,
      fields: spec.config_fields,
    }
  )
}

/** The kinds that a new embed can be of. */
export const embedChoices = (plugins: PluginManifest[]): { kind: string; title: string }[] => [
  ...EMBED_KINDS.map((kind) => ({ kind, title: EMBEDS[kind].title })),
  ...plugins
    .flatMap(({ embed_specs }) => embed_specs)
    .filter(({ kind }) => !isEmbedKind(kind))
    .map(({ kind, title }) => ({ kind, title })),
]

/** What the page of the embeds shows. A part is null when it could not be loaded. */
export interface EmbedsData {
  embeds: EmbedBody[] | null
  bookmarks: BookmarkBody[] | null
  connectors: ConnectorBody[] | null
}

export type EmbedsPart = keyof EmbedsData

export const EMBEDS_PARTS: EmbedsPart[] = ['embeds', 'bookmarks', 'connectors']

export async function fetchEmbedsPart<Part extends EmbedsPart>(
  client: ApiClient,
  part: Part,
): Promise<EmbedsData[Part]> {
  const parts: { [Name in EmbedsPart]: () => Promise<EmbedsData[Name]> } = {
    async embeds() {
      const outcome = await attempt(client.GET('/api/v1/embeds'))

      return outcome.ok ? outcome.data.embeds : null
    },
    async bookmarks() {
      const outcome = await attempt(client.GET('/api/v1/bookmarks'))

      return outcome.ok ? outcome.data.bookmarks : null
    },
    async connectors() {
      const outcome = await attempt(client.GET('/api/v1/connectors'))

      return outcome.ok ? outcome.data.connectors : null
    },
  }

  return parts[part]()
}

export async function fetchEmbedsPage(client: ApiClient) {
  const [embeds, bookmarks, connectors, installation] = await Promise.all([
    fetchEmbedsPart(client, 'embeds'),
    fetchEmbedsPart(client, 'bookmarks'),
    fetchEmbedsPart(client, 'connectors'),
    fetchMeta(client),
  ])

  return { data: { embeds, bookmarks, connectors }, publicUrl: installation?.publicUrl ?? null }
}

/** Which parts an event says to load again. */
export function staleEmbedsParts(event: LiveEvent): EmbedsPart[] {
  switch (event.name) {
    case 'resync':
      return EMBEDS_PARTS
    case 'embed.changed':
      return ['embeds']
    case 'bookmark.changed':
      return ['bookmarks']
    case 'connector.changed':
      return ['connectors']
    default:
      return []
  }
}

/** Whether it is known what an embed of a kind can be about. */
export function isLoaded(
  kind: string,
  { bookmarks, connectors }: EmbedsData,
  plugins?: PluginManifest[],
): boolean {
  const source = embedInfo(kind, plugins)?.source

  return !source || (source === 'bookmark' ? bookmarks : connectors) !== null
}

/** What an embed of a kind can be about. */
export function sourcesOf(
  kind: string,
  { bookmarks, connectors }: EmbedsData,
  plugins?: PluginManifest[],
): { id: string; name: string }[] {
  const source = embedInfo(kind, plugins)?.source

  if (source === 'bookmark') {
    return (bookmarks ?? []).map(({ id, title }) => ({ id, name: title }))
  }

  return (connectors ?? [])
    .filter((connector) => connector.kind === source)
    .map(({ id, name }) => ({ id, name }))
}

/** The metrics of a Grafana connector. */
export function metricsOf(connectors: ConnectorBody[] | null, id: string) {
  const connector = connectors?.find((candidate) => candidate.id === id)

  return connector ? queriesOf(connector.config) : []
}

/** What an embed is about in words, or null if that is not there any more. */
export function describeSource(
  embed: EmbedBody,
  data: EmbedsData,
  plugins?: PluginManifest[],
): string | null {
  if (!embedInfo(embed.kind, plugins)?.source) {
    return embed.config.group_name ?? ''
  }

  // Not gone, as far as anyone knows.
  if (!isLoaded(embed.kind, data, plugins)) {
    return ''
  }

  const source = sourcesOf(embed.kind, data, plugins).find(({ id }) => id === embed.source_id)

  if (!source || embed.kind !== 'grafana_metric') {
    return source?.name ?? null
  }

  const metric = metricsOf(data.connectors, source.id).find(
    ({ id }) => id === embed.config.query_id,
  )

  return metric ? `${source.name}, ${metric.title}` : null
}

export function describeOrigins(origins: string[]): string {
  const [first, ...others] = origins

  if (first === undefined) {
    return 'Any site may show it'
  }

  return `Only on ${first}${others.length > 0 ? ` and ${others.length} more` : ''}`
}

/** The sites of a text, one on each line or separated in another way. */
export function parseOrigins(text: string): string[] {
  return (
    text
      .split(/[\s,]+/)
      // An address is often copied with the slash after it, which changes nothing.
      .map((origin) => origin.replace(/^(https?:\/\/[^/]+)\/$/i, '$1'))
      .filter(Boolean)
  )
}

/** The height of a frame for an embed. With names on it, it is as long as a few of them need. */
export const heightOf = ({ kind, config }: EmbedBody): number =>
  (embedInfo(kind)?.height ?? PLUGIN_HEIGHT) +
  (config.show_names ? NAMED_NODES : 0) +
  (config.show_alert_names ? NAMED_ALERTS : 0)

/** What the API needs to store an embed as it is. */
export function settingsOf(embed: EmbedBody): EmbedSettings {
  const { title, source_id, config, allowed_origins, enabled } = embed

  return { title, config, allowed_origins, enabled, ...(source_id && { source_id }) }
}

/** What a new embed starts with. */
export interface EmbedDraft {
  kind: string
  source: string
  group: string
}

export const NEW_PARAM = 'new'

/** Reads what the address of the page asks for, such as from a widget of the overview. */
export function draftOf(params: URLSearchParams, plugins?: PluginManifest[]): EmbedDraft | null {
  const kind = params.get(NEW_PARAM)

  return kind !== null && embedInfo(kind, plugins)
    ? { kind, source: params.get('source') ?? '', group: params.get('group') ?? '' }
    : null
}

/** Where a widget of the overview can be put on another page, or null if there is no such embed. */
export function sharePath(
  widget: WidgetBody,
  connectors: ConnectorBody[] | null,
  plugins?: PluginManifest[],
): string | null {
  // The embed of a plugin need not have the name of its widget.
  const kind = embedInfo(widget.kind, plugins)
    ? widget.kind
    : ownerOfWidget(plugins ?? NO_PLUGINS, widget.kind)?.embed_specs[0]?.kind
  const info = kind === undefined ? undefined : embedInfo(kind, plugins)

  if (kind === undefined || !info) {
    return null
  }

  const params = new URLSearchParams({ [NEW_PARAM]: kind })
  // The widget may show every connector of a kind, and an embed shows one of them.
  const own = connectors?.filter((connector) => connector.kind === info.source)
  const pin = pinOf(widget.config)
  const source = (own?.find(({ id }) => id === pin) ?? own?.[0])?.id
  const group = kind === 'bookmarks' ? groupOf(widget) : undefined

  if (source) {
    params.set('source', source)
  }

  if (group) {
    params.set('group', group)
  }

  return `/embeds?${params}`
}

const THEME_WORDS = { light: 'light', dark: 'dark', system: 'auto' } as const

/** The address of an embed that looks as chosen. What is usual is left out. */
export function embedAddress(base: string, token: string, look: EmbedOptions): string {
  const params = new URLSearchParams()

  if (look.theme !== 'system') {
    params.set('theme', THEME_WORDS[look.theme])
  }

  if (look.palette !== 'stark') {
    params.set('palette', look.palette)
  }

  if (look.accent !== null) {
    params.set('accent', String(look.accent))
  }

  if (look.transparent) {
    params.set('bg', 'transparent')
  }

  return withParams(`${base}/embed/${token}`, params)
}

/** The address of the badge. It has no accent of its own, and is never transparent. */
export function badgeAddress(base: string, token: string, look: EmbedOptions): string {
  const params = new URLSearchParams()

  if (look.theme !== 'dark') {
    params.set('theme', THEME_WORDS[look.theme])
  }

  if (look.palette !== 'stark') {
    params.set('style', look.palette)
  }

  return withParams(`${base}/badge/${token}.svg`, params)
}

const withParams = (address: string, params: URLSearchParams): string =>
  params.size > 0 ? `${address}?${params}` : address

const escapeHtml = (text: string): string =>
  text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')

/** The texts to put into other pages. */
export function snippetsOf(embed: EmbedBody, base: string, look: EmbedOptions) {
  const page = embedAddress(base, embed.token, look)
  const badge = badgeAddress(base, embed.token, look)
  const title = escapeHtml(embed.title)

  return {
    iframe:
      `<iframe src="${escapeHtml(page)}" title="${title}" width="420" ` +
      `height="${heightOf(embed)}" style="border:0;max-width:100%" loading="lazy"></iframe>`,
    page,
    markdown: `![${embed.title.replaceAll(/[\\[\]]/g, String.raw`\$&`)}](${badge})`,
    image: `<img src="${escapeHtml(badge)}" alt="${title}" height="24">`,
  }
}

import type { PluginList, WidgetBody } from '~/api/client'

/** The kinds that this app has a widget of its own for. A plugin may bring others. */
export type WidgetKind =
  | 'system_health'
  | 'bookmarks'
  | 'connector_summary'
  | 'proxmox_overview'
  | 'tailscale_overview'
  | 'grafana_alerts'
  | 'cliproxy_overview'

interface WidgetInfo {
  title: string
  summary: string
  /** The width that a new one starts with. */
  span: number
}

export const WIDGETS: Record<WidgetKind, WidgetInfo> = {
  system_health: {
    title: 'System health',
    summary: 'The state of The Ark itself: its database, version and live updates.',
    span: 1,
  },
  bookmarks: {
    title: 'Bookmarks',
    summary: 'Links to your services, and whether each is up.',
    span: 2,
  },
  connector_summary: {
    title: 'Connectors',
    summary: 'The systems The Ark reads from, and whether each answers.',
    span: 1,
  },
  proxmox_overview: {
    title: 'Proxmox',
    summary: 'Nodes, virtual machines and containers, and how busy they are.',
    span: 2,
  },
  tailscale_overview: {
    title: 'Tailscale',
    summary: 'How many devices are online, and whose keys expire.',
    span: 2,
  },
  grafana_alerts: {
    title: 'Grafana alerts',
    summary: 'How many alerts are firing or about to, and whether the metrics work.',
    span: 2,
  },
  cliproxy_overview: {
    title: 'CLIProxy',
    summary: 'Requests, accounts, and the quotas that have the least left.',
    span: 2,
  },
}

export const WIDGET_KINDS = Object.keys(WIDGETS) as WidgetKind[]

export const isWidgetKind = (kind: string): kind is WidgetKind => Object.hasOwn(WIDGETS, kind)

/** A widget that can be added. */
export interface WidgetChoice extends WidgetInfo {
  kind: string
}

/**
 * The widgets that can be added: those that need no plugin, and what each plugin brings. While
 * nobody knows which plugins there are, it is what this app has a widget of its own for.
 */
export function widgetChoices(list: PluginList | null): WidgetChoice[] {
  if (!list) {
    return WIDGET_KINDS.map((kind) => ({ kind, ...WIDGETS[kind] }))
  }

  return [...list.widgets, ...list.plugins.flatMap(({ widget_specs }) => widget_specs)].map(
    ({ kind, title, description, default_col_span }) =>
      isWidgetKind(kind)
        ? { kind, ...WIDGETS[kind] }
        : { kind, title, summary: description, span: default_col_span },
  )
}

/** The group that a bookmarks widget is limited to, or nothing. */
export function groupOf(widget: WidgetBody): string | undefined {
  const { group } = widget.config

  return typeof group === 'string' && group !== '' ? group : undefined
}

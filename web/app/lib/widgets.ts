import type { WidgetBody } from '~/api/client'

export type WidgetKind = WidgetBody['kind']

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

/** The group that a bookmarks widget is limited to, or nothing. */
export function groupOf(widget: WidgetBody): string | undefined {
  const { group } = widget.config

  return typeof group === 'string' && group !== '' ? group : undefined
}

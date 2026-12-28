import type { ComponentType } from 'react'

import type { PluginManifest } from '~/api/client'
import { CLIPROXY_FORM } from '~/components/cliproxy/cliproxy-form'
import type { ConnectorForm } from '~/components/connectors/connector-dialog'
import { OWN_EMBEDS, type EmbedContent } from '~/components/embeds/plugin-content'
import { GRAFANA_FORM } from '~/components/grafana/grafana-form'
import { schemaForm } from '~/components/plugins/schema-form'
import { PROXMOX_FORM } from '~/components/proxmox/proxmox-form'
import { TAILSCALE_FORM } from '~/components/tailscale/tailscale-form'
import { CLIProxyOverview } from '~/components/widgets/cliproxy-overview'
import type { OverviewWidgetProps } from '~/components/widgets/connector-overview'
import { GrafanaAlerts } from '~/components/widgets/grafana-alerts'
import { ProxmoxOverview } from '~/components/widgets/proxmox-overview'
import { TailscaleOverview } from '~/components/widgets/tailscale-overview'

import { pagePath } from './plugins'

type WidgetComponent = ComponentType<OverviewWidgetProps>

/** What this app has of its own for a plugin. */
export interface OwnUI {
  /** The path of its page, which is one of the routes. */
  page: string
  form: ConnectorForm
  /** By the kind of the widget. */
  widgets: Record<string, WidgetComponent>
  /** The kinds of embeds that are drawn in a way of their own. */
  embeds: string[]
}

/**
 * The plugins that this app has a page, a form, widgets and embeds of its own for. Every other
 * plugin works without being here: what it looks like comes from its manifest and its blocks.
 */
export const OWN_UI: Record<string, OwnUI> = {
  proxmox: {
    page: pagePath('proxmox'),
    form: PROXMOX_FORM,
    widgets: { proxmox_overview: ProxmoxOverview },
    embeds: ['proxmox_overview'],
  },
  tailscale: {
    page: pagePath('tailscale'),
    form: TAILSCALE_FORM,
    widgets: { tailscale_overview: TailscaleOverview },
    embeds: ['tailscale_overview'],
  },
  grafana: {
    page: pagePath('grafana'),
    form: GRAFANA_FORM,
    widgets: { grafana_alerts: GrafanaAlerts },
    embeds: ['grafana_alerts', 'grafana_metric'],
  },
  cliproxy: {
    page: pagePath('cliproxy'),
    form: CLIPROXY_FORM,
    widgets: { cliproxy_overview: CLIProxyOverview },
    embeds: ['cliproxy_overview'],
  },
}

/** What there is for a plugin, or undefined for one that this app does not know. */
export const ownUI = (id: string): OwnUI | undefined =>
  Object.hasOwn(OWN_UI, id) ? OWN_UI[id] : undefined

/** The widget for a kind, or undefined if what is on it comes from the plugin. */
export function ownWidget(kind: string): WidgetComponent | undefined {
  const own = Object.values(OWN_UI).find(({ widgets }) => Object.hasOwn(widgets, kind))

  return own?.widgets[kind]
}

/** What draws an embed of a kind, or undefined if what is on it comes from the plugin. */
export function ownEmbed(kind: string): EmbedContent | undefined {
  const own = Object.values(OWN_UI).some(({ embeds }) => embeds.includes(kind))

  return own ? OWN_EMBEDS[kind] : undefined
}

/** The form for the connectors of a plugin: its own, or one that is made from its fields. */
export const formOf = (plugin: PluginManifest): ConnectorForm =>
  ownUI(plugin.id)?.form ?? schemaForm(plugin)

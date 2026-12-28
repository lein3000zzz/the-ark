import type { PluginManifest, WidgetBody } from '~/api/client'

import type { AlertPrefill } from './alert-link'
import { ownerOfWidget } from './plugins'
import { CONNECTOR_KINDS, displayOf, pinOf } from './widget-config'

/** What an alert about a widget would be about. */
export interface WidgetAlert {
  name: string
  prefill: AlertPrefill
}

/** What a rule about a widget starts with, or null for one that is about nothing to watch. */
export function alertOfWidget(widget: WidgetBody, plugins: PluginManifest[]): WidgetAlert | null {
  switch (widget.kind) {
    case 'system_health':
      return null
    case 'bookmarks':
      // Also for a widget with one group: a rule is about one bookmark, or about all of them.
      return { name: 'all bookmarks', prefill: { source_kind: 'bookmark' } }
    case 'connector_summary':
      return { name: 'all connectors', prefill: { source_kind: 'connector' } }
  }

  const kind = CONNECTOR_KINDS[widget.kind] ?? connectorOf(widget.kind, plugins)

  return kind === undefined
    ? null
    : {
        name: widget.title,
        prefill: {
          source_kind: 'connector',
          source_id: pinOf(widget.config),
          connector_kind: kind,
          signal: signalOf(widget),
        },
      }
}

/** The plugin whose connectors a widget is about, unless it is about none. */
function connectorOf(widget: string, plugins: PluginManifest[]): string | undefined {
  const plugin = ownerOfWidget(plugins, widget)
  const spec = plugin?.widget_specs.find(({ kind }) => kind === widget)

  return spec?.requires_connector ? plugin?.id : undefined
}

/** The signal that people look at the widget for. These are the keys that the plugins give them. */
function signalOf({ kind, config }: WidgetBody): string | undefined {
  switch (kind) {
    case 'proxmox_overview': {
      const { settings } = displayOf(kind, config)

      return settings.show_storage && !settings.show_nodes ? 'storage.used_pct' : 'node.mem_pct'
    }
    case 'tailscale_overview':
      return 'device.key_expiry'
    case 'grafana_alerts':
      return 'alerts.firing'
    case 'cliproxy_overview':
      return 'quota.remaining_pct'
    default:
      return undefined
  }
}

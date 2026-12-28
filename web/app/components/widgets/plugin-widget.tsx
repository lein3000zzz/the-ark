import { createElement } from 'react'

import type { WidgetBody } from '~/api/client'
import { PluginView } from '~/components/plugins/plugin-view'
import { ownWidget } from '~/lib/plugin-registry'
import { ownerOfWidget } from '~/lib/plugins'
import { usePluginList } from '~/lib/plugins-context'

import { ConnectorOverview, type OverviewWidgetProps } from './connector-overview'

interface PluginWidgetProps extends OverviewWidgetProps {
  widget: WidgetBody
}

/**
 * A widget that a plugin brings: the one that this app has for it or, for a plugin that it does not
 * know, what the plugin describes.
 */
export function PluginWidget({ widget, connectors, summaries }: PluginWidgetProps) {
  const list = usePluginList()
  const own = ownWidget(widget.kind)

  if (own) {
    return createElement(own, { connectors, summaries, config: widget.config })
  }

  const plugin = ownerOfWidget(list?.plugins ?? [], widget.kind)

  if (!plugin) {
    return (
      <p className="text-sm text-muted-foreground">
        {list
          ? 'The plugin for this widget is not there.'
          : 'The plugins could not be loaded. Open this page again to try once more.'}
      </p>
    )
  }

  return (
    <ConnectorOverview
      connectors={connectors}
      summaries={summaries}
      kind={plugin.id}
      system={plugin.name}
      config={widget.config}
    >
      {(snapshot, connector) =>
        snapshot.status !== 'error' && (
          <PluginView
            connector={connector.id}
            readAt={snapshot.recorded_at}
            widget={widget.id}
            actions={plugin.action_specs}
          />
        )
      }
    </ConnectorOverview>
  )
}

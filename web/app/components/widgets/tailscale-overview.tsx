import { Meter } from '~/components/meter'
import { tailscaleSummary } from '~/lib/tailscale'
import { share } from '~/lib/units'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'

/** Keys and devices that need someone are in the connector's own message, over the numbers. */
export function TailscaleOverview(props: OverviewWidgetProps) {
  return (
    <ConnectorOverview {...props} kind="tailscale" system="Tailscale">
      {({ payload }) => {
        const summary = tailscaleSummary(payload)

        return (
          summary && (
            <>
              <Meter
                label="Devices"
                percent={share(summary.devices_online, summary.devices_total)}
                of="online"
              />
              <Counts
                counts={[
                  {
                    label: 'Online',
                    value: `${summary.devices_online} / ${summary.devices_total}`,
                  },
                  {
                    label: 'Exit nodes',
                    value: `${summary.exit_nodes_online} / ${summary.exit_nodes_total}`,
                  },
                  { label: 'Updates', value: summary.updates_available },
                ]}
              />
            </>
          )
        )
      }}
    </ConnectorOverview>
  )
}

import { Meter } from '~/components/meter'
import { proxmoxSummary } from '~/lib/proxmox'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'

export function ProxmoxOverview(props: OverviewWidgetProps) {
  return (
    <ConnectorOverview {...props} kind="proxmox" system="Proxmox">
      {({ payload }) => {
        const summary = proxmoxSummary(payload)

        return (
          summary && (
            <>
              <div className="grid gap-3 sm:grid-cols-2">
                <Meter label="CPU" percent={summary.cpu_pct} />
                <Meter label="Memory" percent={summary.mem_pct} />
              </div>
              <Counts
                counts={[
                  { label: 'Nodes', value: `${summary.nodes_online} / ${summary.nodes_total}` },
                  { label: 'VMs', value: `${summary.vms_running} / ${summary.vms_total}` },
                  { label: 'LXCs', value: `${summary.lxcs_running} / ${summary.lxcs_total}` },
                ]}
              />
            </>
          )
        )
      }}
    </ConnectorOverview>
  )
}

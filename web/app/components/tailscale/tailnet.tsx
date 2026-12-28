import { useSearchParams } from 'react-router'

import type { ConnectorBody, SnapshotBody } from '~/api/client'
import { HistoryPanel, type Metric } from '~/components/connectors/history-panel'
import { NothingYet } from '~/components/connectors/notices'
import { StatCards } from '~/components/stat-cards'
import { keyWarnings, tailscalePayload, warningsOf, type TailscaleSummary } from '~/lib/tailscale'
import { formatCount } from '~/lib/units'

import { Devices } from './devices'

const METRICS: Metric[] = [
  { key: 'devices_online', label: 'Devices online', format: formatCount },
  { key: 'devices_total', label: 'All devices', format: formatCount },
  { key: 'exit_nodes_online', label: 'Exit nodes online', format: formatCount },
  { key: 'keys_expiring', label: 'Keys that expire soon', format: formatCount },
]

/** Everything about one tailnet. The links of the search name a device in it. */
export function Tailnet({
  connector,
  snapshot,
}: {
  connector: ConnectorBody
  snapshot: SnapshotBody
}) {
  const [params, setParams] = useSearchParams()
  const payload = tailscalePayload(snapshot.payload)
  const focused = params.get('device')

  if (!payload) {
    return <NothingYet />
  }

  const warnings = warningsOf(payload.summary, payload.expiry_warn_days)

  function forgetDevice() {
    if (focused) {
      setParams(
        (current) => {
          const next = new URLSearchParams(current)

          next.delete('device')

          return next
        },
        { replace: true, preventScrollReset: true, defaultShouldRevalidate: false },
      )
    }
  }

  return (
    <>
      {warnings.length > 0 && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>Someone has to look at this tailnet</b>
          {warnings.join(', ')}.
        </div>
      )}
      <Summary summary={payload.summary} />
      <HistoryPanel
        connector={connector.id}
        metrics={METRICS}
        readAt={connector.last_polled_at ?? undefined}
      />
      <Devices devices={payload.devices} focused={focused} onFilter={forgetDevice} />
    </>
  )
}

function Summary({ summary }: { summary: TailscaleSummary }) {
  return (
    <StatCards
      label="Tailnet"
      stats={[
        { label: 'Devices', value: summary.devices_total },
        { label: 'Online', value: summary.devices_online },
        { label: 'Offline', value: summary.devices_offline },
        {
          label: 'Exit nodes online',
          value: summary.exit_nodes_online,
          of: summary.exit_nodes_total,
        },
        { label: 'Key warnings', value: keyWarnings(summary), alarm: keyWarnings(summary) > 0 },
      ]}
    />
  )
}

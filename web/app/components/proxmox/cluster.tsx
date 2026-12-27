import { useState } from 'react'
import { useSearchParams } from 'react-router'

import type { ConnectorBody, SnapshotBody } from '~/api/client'
import { HistoryPanel, type Metric } from '~/components/connectors/history-panel'
import { NothingYet, Trouble } from '~/components/connectors/notices'
import { MessageNotice, type Message } from '~/components/form'
import {
  guestKey,
  nodeMetric,
  proxmoxPayload,
  readOnlyReason,
  type PowerAction,
  type ProxmoxGuest,
} from '~/lib/proxmox'
import { formatCount, formatLoad, formatPercent } from '~/lib/units'

import { ClusterSummary } from './cluster-summary'
import { Guests } from './guests'
import { Nodes } from './nodes'
import { PowerDialog } from './power-dialog'

const CLUSTER_METRICS: Metric[] = [
  { key: 'cpu_pct', label: 'Cluster CPU', format: formatPercent },
  { key: 'mem_pct', label: 'Cluster memory', format: formatPercent },
  { key: 'disk_pct', label: 'Cluster disk', format: formatPercent },
  { key: 'guests_running', label: 'Running guests', format: formatCount },
]

const metricsOf = (nodes: string[]): Metric[] => [
  ...CLUSTER_METRICS,
  ...nodes.flatMap((node) => [
    { key: nodeMetric(node, 'cpu_pct'), label: `${node}: CPU`, format: formatPercent },
    { key: nodeMetric(node, 'mem_pct'), label: `${node}: memory`, format: formatPercent },
    { key: nodeMetric(node, 'load1'), label: `${node}: load`, format: formatLoad },
  ]),
]

/** Everything about one cluster. The links of the search name a guest or a node in it. */
export function Cluster({
  connector,
  snapshot,
}: {
  connector: ConnectorBody
  snapshot: SnapshotBody
}) {
  const [params, setParams] = useSearchParams()
  const [power, setPower] = useState<{ guest: ProxmoxGuest; action: PowerAction } | null>(null)
  const [message, setMessage] = useState<Message | null>(null)
  const payload = proxmoxPayload(snapshot.payload)
  const names = payload?.nodes.map(({ name }) => name) ?? []

  if (!payload) {
    return <NothingYet />
  }

  /** What is in the address goes on without asking the server for the same page again. */
  function changeParams(change: (next: URLSearchParams) => void) {
    setParams(
      (current) => {
        const next = new URLSearchParams(current)

        change(next)

        return next
      },
      { replace: true, preventScrollReset: true, defaultShouldRevalidate: false },
    )
  }

  const node = params.get('node') ?? ''
  const focused = params.get('guest')

  return (
    <>
      <MessageNotice message={message} />
      <Trouble connector={connector} title="Something is wrong with this cluster" />
      <ClusterSummary summary={payload.summary} />
      <HistoryPanel
        connector={connector.id}
        metrics={metricsOf(names)}
        readAt={connector.last_polled_at ?? undefined}
      />
      <Nodes nodes={payload.nodes} storage={payload.storage} focused={node || null} />
      <Guests
        guests={payload.guests}
        nodes={names}
        node={node}
        onNode={(name) =>
          changeParams((next) => {
            next.delete('guest')

            if (name) {
              next.set('node', name)
            } else {
              next.delete('node')
            }
          })
        }
        focused={focused}
        onFilter={() => {
          if (focused) {
            changeParams((next) => next.delete('guest'))
          }
        }}
        readOnly={readOnlyReason(connector, payload.capabilities, snapshot.recorded_at)}
        onPower={(guest, action) => {
          setMessage(null)
          setPower({ guest, action })
        }}
      />
      {power && (
        <PowerDialog
          key={`${power.action} ${guestKey(power.guest)}`}
          connector={connector.id}
          guest={power.guest}
          action={power.action}
          // Not another one that was opened while this one waited for its answer.
          onClose={() => setPower((open) => (open === power ? null : open))}
          onResult={setMessage}
        />
      )}
    </>
  )
}

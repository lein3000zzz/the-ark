import type { ReactNode } from 'react'
import { Link } from 'react-router'

import type { ConnectorBody, SnapshotBody, WidgetBody } from '~/api/client'
import { StateChip } from '~/components/state-chip'
import { connectorPath, type ConnectorKind } from '~/lib/connector-page'
import type { Summaries } from '~/lib/overview'
import { pagePath } from '~/lib/plugins'
import { pinOf } from '~/lib/widget-config'

export interface OverviewWidgetProps {
  connectors: ConnectorBody[] | null
  summaries: Summaries | null
  /** What was chosen for the widget. Without it, it looks as a new one does. */
  config?: WidgetBody['config']
}

interface ConnectorOverviewProps extends OverviewWidgetProps {
  kind: ConnectorKind
  /** The name of the system. */
  system: string
  /** What to show of a snapshot, or null if there is nothing in it. */
  children: (snapshot: SnapshotBody, connector: ConnectorBody) => ReactNode
}

/** Each connector of a kind, or the one that was chosen, in short and with a link to all of it. */
export function ConnectorOverview({
  connectors,
  summaries,
  kind,
  system,
  config,
  children,
}: ConnectorOverviewProps) {
  if (!connectors) {
    return <p className="text-sm text-muted-foreground">The connectors could not be loaded.</p>
  }

  const own = connectors.filter((connector) => connector.kind === kind)

  if (own.length === 0) {
    return (
      <div className="grid justify-items-start gap-3 text-sm text-muted-foreground">
        <p>{system} is not connected yet.</p>
        <Link to={pagePath(kind)} className="lein-button lein-button-small">
          Connect {system}
        </Link>
      </div>
    )
  }

  const pin = pinOf(config)
  const shown = pin ? own.filter(({ id }) => id === pin) : own

  if (shown.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        The connector that this widget is about is gone. Edit the widget to choose another.
      </p>
    )
  }

  return (
    <ul className="divide-y divide-border">
      {shown.map((connector) => {
        const snapshot = connector.enabled ? summaries?.[connector.id] : undefined

        return (
          <li
            key={connector.id}
            className="grid grid-cols-[minmax(0,1fr)] gap-3 py-4 first:pt-0 last:pb-0"
          >
            <div className="flex items-center justify-between gap-3">
              <Link
                to={connectorPath(kind, connector.id)}
                className="min-w-0 truncate text-sm font-medium underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-neon"
              >
                {connector.name}
              </Link>
              {connector.enabled ? (
                <StateChip status={connector.last_status} />
              ) : (
                <span className="lein-chip">Paused</span>
              )}
            </div>
            {connector.enabled && connector.last_error && (
              <p className="text-xs break-words text-destructive">{connector.last_error}</p>
            )}
            {snapshot && children(snapshot, connector)}
          </li>
        )
      })}
    </ul>
  )
}

/** A few numbers side by side. */
export function Counts({ counts }: { counts: { label: string; value: ReactNode }[] }) {
  return (
    <dl className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
      {counts.map(({ label, value }, index) => (
        // A plugin may use a label twice, and they come in their order.
        // oxlint-disable-next-line react/no-array-index-key
        <div key={`${label} ${index}`}>
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

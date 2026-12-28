import type { ConnectorBody, WidgetBody } from '~/api/client'
import { StateChip } from '~/components/state-chip'
import { formatDateTime, formatLatency, formatTime } from '~/lib/health'
import type { Summaries } from '~/lib/overview'
import { formatDuration } from '~/lib/units'
import { displayOf, type Density } from '~/lib/widget-config'

interface ConnectorSummaryProps {
  connectors: ConnectorBody[] | null
  summaries?: Summaries | null
  /** What was chosen for the widget. Without it, it looks as a new one does. */
  config?: WidgetBody['config']
}

export function ConnectorSummary({ connectors, summaries, config }: ConnectorSummaryProps) {
  const { density } = displayOf('connector_summary', config)

  if (!connectors) {
    return <p className="text-sm text-muted-foreground">The connectors could not be loaded.</p>
  }

  if (connectors.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        Nothing is connected yet. Proxmox, Tailscale, Grafana and CLIProxy show up here once they
        are.
      </p>
    )
  }

  // As many columns as the widget has room for. Lines between them would then be in the way.
  const list =
    density === 'detailed'
      ? 'grid grid-cols-[repeat(auto-fill,minmax(min(100%,16rem),1fr))] gap-x-8 gap-y-5'
      : 'divide-y divide-border'
  const item = { compact: 'py-1.5', standard: 'py-2.5', detailed: '' }[density]

  return (
    <ul className={list}>
      {connectors.map((connector) => (
        <li
          key={connector.id}
          className={`grid grid-cols-[minmax(0,1fr)] content-start gap-1 ${item && `${item} first:pt-0 last:pb-0`}`}
        >
          <Connector
            connector={connector}
            latency={summaries?.[connector.id]?.latency_ms ?? null}
            density={density}
          />
        </li>
      ))}
    </ul>
  )
}

interface ConnectorProps {
  connector: ConnectorBody
  /** How long the last answer took, if there was one. */
  latency: number | null
  density: Density
}

function Connector({ connector, latency, density }: ConnectorProps) {
  const { name, kind, enabled, last_status, last_error, last_polled_at, poll_interval_sec } =
    connector

  return (
    <>
      <div className="flex items-center justify-between gap-3">
        <span className="min-w-0 truncate text-sm font-medium">{name}</span>
        {enabled ? <StateChip status={last_status} /> : <span className="lein-chip">Paused</span>}
      </div>
      {density === 'standard' && (
        <p className="text-xs text-muted-foreground">
          {kind}
          {last_polled_at && ` · read at ${formatTime(last_polled_at)}`}
        </p>
      )}
      {density === 'detailed' && (
        <dl className="lein-facts">
          <div>
            <dt>System</dt>
            <dd>{kind}</dd>
          </div>
          <div>
            <dt>Latency</dt>
            <dd className="tabular-nums">
              {enabled && latency !== null ? formatLatency(latency) : '–'}
            </dd>
          </div>
          <div>
            <dt>Last read</dt>
            <dd>{last_polled_at ? formatDateTime(last_polled_at) : 'Never'}</dd>
          </div>
          <div>
            <dt>Read every</dt>
            <dd>{formatDuration(poll_interval_sec)}</dd>
          </div>
        </dl>
      )}
      {density !== 'compact' && enabled && last_error && (
        <p className="text-xs break-words text-destructive">{last_error}</p>
      )}
    </>
  )
}

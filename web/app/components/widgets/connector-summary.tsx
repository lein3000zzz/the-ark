import type { ConnectorBody } from '~/api/client'
import { StateChip } from '~/components/state-chip'
import { formatTime } from '~/lib/health'

export function ConnectorSummary({ connectors }: { connectors: ConnectorBody[] | null }) {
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

  return (
    <ul className="divide-y divide-border">
      {connectors.map((connector) => (
        <li key={connector.id} className="grid gap-1 py-2.5 first:pt-0 last:pb-0">
          <div className="flex items-center justify-between gap-3">
            <span className="min-w-0 truncate text-sm font-medium">{connector.name}</span>
            {connector.enabled ? (
              <StateChip status={connector.last_status} />
            ) : (
              <span className="lein-chip">Paused</span>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {connector.kind}
            {connector.last_polled_at && ` · read at ${formatTime(connector.last_polled_at)}`}
          </p>
          {connector.enabled && connector.last_error && (
            <p className="text-xs break-words text-destructive">{connector.last_error}</p>
          )}
        </li>
      ))}
    </ul>
  )
}

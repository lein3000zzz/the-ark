import { useSearchParams } from 'react-router'

import type { ConnectorBody, SnapshotBody } from '~/api/client'
import { HistoryPanel, type Metric } from '~/components/connectors/history-panel'
import { Notes, NothingYet, Trouble } from '~/components/connectors/notices'
import { StatCards } from '~/components/stat-cards'
import { cliproxyPayload, type CLIProxyPayload, type CLIProxySummary } from '~/lib/cliproxy'
import { formatLatency } from '~/lib/health'
import { formatAmount, formatCount, formatPercent, formatSince } from '~/lib/units'
import { useNow } from '~/lib/use-now'

import { Accounts } from './accounts'
import { Quotas } from './quotas'
import { Usage } from './usage'

const PARTS = {
  accounts: 'Accounts',
  in_flight: 'Requests in flight',
  usage: 'Usage',
  api_keys: 'API keys',
  quotas: 'Quotas',
}

/** The metrics there are, which depends on the version of the proxy. */
function metricsOf(summary: CLIProxySummary): Metric[] {
  const all: (Metric & { known: boolean })[] = [
    {
      key: 'in_flight',
      label: 'Requests in flight',
      format: formatCount,
      known: summary.in_flight !== null,
    },
    {
      key: 'requests_total',
      label: 'Requests since the start',
      format: formatAmount,
      known: summary.requests_total !== null,
    },
    {
      key: 'tokens_total',
      label: 'Tokens since the start',
      format: formatAmount,
      known: summary.tokens_total !== null,
    },
    {
      key: 'recent_error_rate_pct',
      label: 'Error rate of the last hour',
      format: formatPercent,
      known: summary.requests_total !== null,
    },
    {
      key: 'error_rate_pct',
      label: 'Error rate since the start',
      format: formatPercent,
      known: summary.requests_total !== null,
    },
    {
      key: 'requests_failed',
      label: 'Failed requests since the start',
      format: formatAmount,
      known: summary.requests_total !== null,
    },
    {
      key: 'accounts_healthy',
      label: 'Active accounts',
      format: formatCount,
      known: summary.accounts_total !== null,
    },
    {
      key: 'accounts_cooldown',
      label: 'Accounts cooling down',
      format: formatCount,
      known: summary.accounts_total !== null,
    },
  ]

  return [
    ...all.filter(({ known }) => known),
    ...summary.lowest_quotas.map(({ provider, key }) => ({
      key,
      label: `${provider}: lowest quota left`,
      format: formatPercent,
    })),
  ]
}

/** Everything about one proxy. The links of the search name an account or a model in it. */
export function Proxy({
  connector,
  snapshot,
}: {
  connector: ConnectorBody
  snapshot: SnapshotBody
}) {
  const [params] = useSearchParams()
  const now = useNow(snapshot.recorded_at)
  const payload = cliproxyPayload(snapshot.payload)

  if (!payload) {
    return <NothingYet />
  }

  const { summary, quotas, accounts, usage, notes } = payload

  return (
    <>
      <Trouble connector={connector} title="Someone has to look at this proxy" />
      <Notes notes={notes} labels={PARTS} />
      <Summary
        payload={payload}
        reachable={connector.last_status !== 'error'}
        latency={snapshot.latency_ms}
        now={now}
      />
      <Quotas quotas={quotas} now={now} />
      <Accounts
        accounts={accounts}
        total={summary.accounts_total}
        now={now}
        focused={params.get('account')}
      />
      <HistoryPanel
        connector={connector.id}
        metrics={metricsOf(summary)}
        readAt={connector.last_polled_at ?? undefined}
      />
      <Usage usage={usage} focused={params.get('model')} />
    </>
  )
}

interface SummaryProps {
  payload: CLIProxyPayload
  reachable: boolean
  latency: number | null
  now: number
}

const amount = (value: number | null) => (value === null ? null : formatAmount(value))

function Summary({ payload, reachable, latency, now }: SummaryProps) {
  const { summary, usage, in_flight } = payload
  const { accounts_total, accounts_healthy, accounts_cooldown, accounts_error } = summary
  const oldest = in_flight?.oldest_started_at ?? null
  const recent = summary.recent_error_rate_pct

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-label="Summary">
      <p className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span
          className={`lein-chip ${
            reachable ? 'lein-chip-strong lein-chip-live' : 'border-destructive text-destructive'
          }`}
        >
          {reachable ? 'Reachable' : 'Not reachable'}
        </span>
        {reachable && latency !== null && <span>answers in {formatLatency(latency)}</span>}
        {summary.version && <span>CLIProxyAPI {summary.version}</span>}
        {Object.entries(in_flight?.by_provider ?? {}).map(([provider, number]) => (
          <span key={provider} className="lein-chip">
            {provider}: {number} in flight
          </span>
        ))}
      </p>
      <StatCards
        label="CLIProxy"
        stats={[
          {
            label: 'Requests in flight',
            value: summary.in_flight,
            detail: oldest && `the oldest ${formatSince(oldest, now)}`,
          },
          {
            label: 'Active accounts',
            value: accounts_healthy,
            of: accounts_total ?? undefined,
            detail: accounts_error ? `${accounts_error} with an error` : undefined,
            alarm: !!accounts_error,
          },
          { label: 'Cooling down', value: accounts_cooldown, alarm: !!accounts_cooldown },
          {
            label: 'Requests',
            value: amount(summary.requests_total),
            detail: usage.recent && `${formatAmount(usage.recent.requests)} in the last hour`,
          },
          {
            label: 'Tokens',
            value: amount(summary.tokens_total),
            detail:
              usage.tokens_input !== null &&
              usage.tokens_output !== null &&
              `${formatAmount(usage.tokens_input)} in, ${formatAmount(usage.tokens_output)} out`,
          },
          {
            label: 'Error rate',
            value: summary.error_rate_pct === null ? null : formatPercent(summary.error_rate_pct),
            detail: recent !== null && `${formatPercent(recent)} in the last hour`,
          },
        ]}
      />
      <p className="text-xs text-muted-foreground">
        Requests, tokens and the error rate are counted since the proxy was started.
      </p>
    </section>
  )
}

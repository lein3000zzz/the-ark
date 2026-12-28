import { RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type ConnectorBody,
  type SnapshotBody,
} from '~/api/client'
import { HistoryPanel, type Metric } from '~/components/connectors/history-panel'
import { Notes, NothingYet, Trouble } from '~/components/connectors/notices'
import { MessageNotice, type Message } from '~/components/form'
import { StatCards } from '~/components/stat-cards'
import { Tabs } from '~/components/tabs'
import {
  cliproxyPayload,
  tabOf,
  whyReadOnly,
  type CLIProxyAction,
  type CLIProxyPayload,
  type CLIProxySummary,
  type ProxyTab,
} from '~/lib/cliproxy'
import { refreshQuota, type Intent, type ProxyActions } from '~/lib/cliproxy-actions'
import { formatLatency } from '~/lib/health'
import { formatAmount, formatCount, formatPercent, formatSince } from '~/lib/units'
import { useApi } from '~/lib/use-api'
import { useNow } from '~/lib/use-now'

import { Accounts } from './accounts'
import { ActionButton } from './action-button'
import { ActionDialog } from './action-dialog'
import { ErrorLogs, Logs } from './logs'
import { Models } from './models'
import { Plugins } from './plugins'
import { Quotas } from './quotas'
import { Switches } from './switches'
import { Usage } from './usage'

const PARTS = {
  accounts: 'Accounts',
  in_flight: 'Requests in flight',
  usage: 'Usage',
  api_keys: 'API keys',
  quotas: 'Quotas',
  models: 'Models',
  plugins: 'Plugins',
}

const TABS: { id: ProxyTab; title: string }[] = [
  { id: 'quotas', title: 'Quotas & Limits' },
  { id: 'models', title: 'Models' },
  { id: 'accounts', title: 'Accounts & Plugins' },
  { id: 'logs', title: 'Logs & Config' },
]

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

/** Does things with a proxy, one at a time, and says how they went. */
function useActions(connector: string, readOnly: string | null) {
  const { run } = useApi()
  const [running, setRunning] = useState<CLIProxyAction | null>(null)
  const [asked, setAsked] = useState<Intent | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  /** Returns how it went, or nothing if it was not even tried. */
  async function perform({ body, label, about, done }: Intent): Promise<Message | null> {
    setMessage(null)
    setRunning(body)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/connectors/{id}/cliproxy/action', {
        params: { path: { id: connector } },
        body,
      }),
    )

    setRunning(null)

    if (!outcome) {
      return null
    }

    const what = about ? `${label}, ${about}` : label

    if (outcome.ok) {
      return { kind: 'done', text: `${what}: ${outcome.data.message ?? done}` }
    }

    const why =
      outcome.status === 0
        ? 'There was no answer. It may have been done all the same: look at the proxy before you try again.'
        : outcome.message

    return { kind: 'failed', text: `${what}: ${why}` }
  }

  const actions: ProxyActions = {
    readOnly,
    running,
    async act(intent) {
      if (intent.question) {
        setMessage(null)
        setAsked(intent)

        return false
      }

      const result = await perform(intent)

      setMessage(result)

      return result?.kind === 'done'
    },
  }

  return { actions, asked, message, perform, setAsked, setMessage }
}

/** Everything about one proxy. The links of the search name an account or a model in it. */
export function Proxy({
  connector,
  snapshot,
}: {
  connector: ConnectorBody
  snapshot: SnapshotBody
}) {
  const [params, setParams] = useSearchParams()
  const now = useNow(snapshot.recorded_at)
  const payload = cliproxyPayload(snapshot.payload)
  const { actions, asked, message, perform, setAsked, setMessage } = useActions(
    connector.id,
    whyReadOnly(connector),
  )

  if (!payload) {
    return <NothingYet />
  }

  const { summary, quotas, accounts, models, plugins, switches, usage, notes } = payload
  const tab = tabOf(params)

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

  return (
    <>
      <Trouble connector={connector} title="Someone has to look at this proxy" />
      <Notes notes={notes} labels={PARTS} />
      <Summary
        payload={payload}
        reachable={connector.last_status !== 'error'}
        latency={snapshot.latency_ms}
        now={now}
        actions={actions}
      />
      <MessageNotice message={message} />
      <Tabs
        label="Parts of the proxy"
        tabs={TABS}
        selected={tab}
        onSelect={(id) => {
          setMessage(null)
          changeParams((next) => {
            next.set('tab', id)

            // What a link led to is on another tab.
            for (const name of ['account', 'model', 'q']) {
              next.delete(name)
            }
          })
        }}
      >
        <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
          {tab === 'quotas' && (
            <>
              <Quotas
                accounts={accounts}
                quotas={quotas}
                plugins={plugins}
                actions={actions}
                now={now}
              />
              <HistoryPanel
                connector={connector.id}
                metrics={metricsOf(summary)}
                readAt={connector.last_polled_at ?? undefined}
              />
              <Usage usage={usage} focused={params.get('model')} />
            </>
          )}
          {tab === 'models' && (
            <Models
              models={models}
              total={summary.models_total}
              accounts={accounts}
              actions={actions}
              now={now}
              linked={params.get('q') ?? ''}
              onFilter={() => {
                if (params.has('q')) {
                  changeParams((next) => next.delete('q'))
                }
              }}
            />
          )}
          {tab === 'accounts' && (
            <>
              <Accounts
                accounts={accounts}
                total={summary.accounts_total}
                models={models}
                actions={actions}
                now={now}
                focused={params.get('account')}
              />
              <Plugins plugins={plugins} />
            </>
          )}
          {tab === 'logs' && (
            <>
              <Switches switches={switches} actions={actions} />
              {/* There is a log to read once the setting for it is on. */}
              <Logs key={`log ${switches.logging_to_file}`} connector={connector.id} />
              <ErrorLogs
                key={`errors ${switches.request_log}`}
                connector={connector.id}
                all={switches.request_log === true}
              />
            </>
          )}
        </div>
      </Tabs>
      {asked && (
        <ActionDialog
          key={JSON.stringify(asked.body)}
          intent={asked}
          onClose={() => setAsked((open) => (open === asked ? null : open))}
          onConfirm={async () => {
            const result = await perform(asked)

            // Closing the dialog did not take the command back, so the page says it too.
            setMessage(result)

            if (result?.kind === 'done') {
              setAsked((open) => (open === asked ? null : open))
            }

            return result
          }}
        />
      )}
    </>
  )
}

interface SummaryProps {
  payload: CLIProxyPayload
  reachable: boolean
  latency: number | null
  now: number
  actions: ProxyActions
}

const amount = (value: number | null) => (value === null ? null : formatAmount(value))

function Summary({ payload, reachable, latency, now, actions }: SummaryProps) {
  const { summary, usage, in_flight } = payload
  const { accounts_total, accounts_healthy, accounts_cooldown, accounts_error } = summary
  const oldest = in_flight?.oldest_started_at ?? null
  const recent = summary.recent_error_rate_pct

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-label="Summary">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span
            className={`lein-chip ${
              reachable ? 'lein-chip-strong lein-chip-live' : 'border-destructive text-destructive'
            }`}
          >
            {reachable ? 'Reachable' : 'Not reachable'}
          </span>
          {reachable && latency !== null && <span>answers in {formatLatency(latency)}</span>}
          {summary.version && <span className="lein-chip">CLIProxyAPI {summary.version}</span>}
          {summary.update_available && (
            <span className="lein-chip lein-chip-strong">
              Update to {summary.latest_version} available
            </span>
          )}
          {Object.entries(in_flight?.by_provider ?? {}).map(([provider, number]) => (
            <span key={provider} className="lein-chip">
              {provider}: {number} in flight
            </span>
          ))}
        </p>
        <ActionButton actions={actions} intent={refreshQuota()} icon={RefreshCw} />
      </div>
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

import { AccountChip } from '~/components/cliproxy/account-chip'
import { QuotaWindow } from '~/components/cliproxy/quota-window'
import { RecentRequests } from '~/components/cliproxy/recent-requests'
import { Meter } from '~/components/meter'
import {
  cliproxySummary,
  formatMetric,
  isLow,
  listedAccounts,
  listedQuotas,
  type CLIProxyAccount,
  type CLIProxyModel,
  type CLIProxyPayload,
  type CLIProxyQuota,
  type CLIProxySummary,
} from '~/lib/cliproxy'
import { connectorPath } from '~/lib/connector-page'
import { formatAmount, formatPercent, formatUntil, plural } from '~/lib/units'
import { useNow } from '~/lib/use-now'
import { displayOf, type Display } from '~/lib/widget-config'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'
import { More, Nothing, Part, Tile, Tiles, WARNING } from './parts'

/** As many as fit into a widget. The others have more left. */
const MOST_QUOTAS = 4
/** For the same reason. Which others wait is on the page of the proxy. */
const MOST_MODELS = 8

export function CLIProxyOverview(props: OverviewWidgetProps) {
  const display = displayOf('cliproxy_overview', props.config)

  return (
    <ConnectorOverview {...props} kind="cliproxy" system="CLIProxy">
      {({ payload, recorded_at }, { id }) => {
        const summary = cliproxySummary(payload)

        return (
          summary && (
            <Overview
              summary={summary}
              lists={payload}
              display={display}
              recordedAt={recorded_at}
              page={connectorPath('cliproxy', id)}
            />
          )
        )
      }}
    </ConnectorOverview>
  )
}

interface OverviewProps {
  summary: CLIProxySummary
  /** What else was loaded, which is only what is shown. */
  lists: Partial<Pick<CLIProxyPayload, 'in_flight' | 'accounts' | 'quotas' | 'models'>>
  display: Display<'cliproxy_overview'>
  recordedAt: string
  /** The address of all of it. */
  page: string
}

function Overview({ summary, lists, display, recordedAt, page }: OverviewProps) {
  const { density, settings } = display
  const { quotas, accounts, models, in_flight } = lists
  const now = useNow(recordedAt)

  return (
    <>
      {settings.quota_mode === 'all' && Array.isArray(quotas) ? (
        <AllQuotas quotas={listedQuotas(quotas)} now={now} />
      ) : (
        <LowestQuotas quotas={summary.lowest_quotas} />
      )}
      {settings.show_balances && Array.isArray(accounts) && <Balances accounts={accounts} />}
      {settings.show_stats && (
        <Stats
          summary={summary}
          detailed={density === 'detailed'}
          byProvider={in_flight?.by_provider ?? {}}
        />
      )}
      {settings.show_models && Array.isArray(models) && (
        <Models models={models} total={summary.models_total} now={now} page={page} />
      )}
      {settings.show_accounts && Array.isArray(accounts) && (
        <Accounts
          accounts={accounts}
          total={summary.accounts_total}
          most={settings.max_items}
          now={now}
          page={page}
        />
      )}
    </>
  )
}

function LowestQuotas({ quotas: all }: { quotas: CLIProxySummary['lowest_quotas'] }) {
  const quotas = all.toSorted((a, b) => a.remaining_pct - b.remaining_pct).slice(0, MOST_QUOTAS)

  return (
    quotas.length > 0 && (
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,10rem),1fr))] gap-3">
        {quotas.map((quota) => (
          <Meter
            key={quota.key}
            label={quota.provider}
            percent={quota.remaining_pct}
            of="left"
            detail={quota.window}
            alarm={isLow(quota)}
          />
        ))}
      </div>
    )
  )
}

function AllQuotas({ quotas, now }: { quotas: CLIProxyQuota[]; now: number }) {
  return (
    <Part title="Quotas">
      {quotas.length === 0 ? (
        <Nothing>No quota is known.</Nothing>
      ) : (
        <Tiles>
          {quotas.map((quota, index) => (
            // An account can have two windows of the same name.
            // oxlint-disable-next-line react/no-array-index-key
            <Tile key={`${quota.account_id} ${quota.group} ${quota.window} ${index}`}>
              <Owner provider={quota.provider} account={quota.account} />
              <QuotaWindow quota={quota} now={now} />
            </Tile>
          ))}
        </Tiles>
      )}
    </Part>
  )
}

/** Whose number it is. */
function Owner({ provider, account }: { provider: string; account: string }) {
  const text = [provider, account].filter(Boolean).join(' · ')

  return (
    <p className="truncate text-xs text-muted-foreground" title={text}>
      {text}
    </p>
  )
}

function Balances({ accounts }: { accounts: CLIProxyAccount[] }) {
  const balances = accounts
    .filter(({ status }) => status !== 'disabled')
    .flatMap(({ id, provider, label, quota_summary }) =>
      quota_summary.map((metric) => ({ id, provider, label, metric })),
    )

  return (
    <Part title="Balances">
      {balances.length === 0 ? (
        <Nothing>No provider says what is left on an account.</Nothing>
      ) : (
        <Tiles size="narrow">
          {balances.map(({ id, provider, label, metric }) => (
            <Tile key={`${id} ${metric.plugin} ${metric.key} ${metric.label}`}>
              <p className="text-lg break-words tabular-nums">{formatMetric(metric)}</p>
              <p className="text-xs break-words">{metric.label}</p>
              <Owner provider={provider} account={label} />
            </Tile>
          ))}
        </Tiles>
      )}
    </Part>
  )
}

interface StatsProps {
  summary: CLIProxySummary
  detailed: boolean
  /** How many requests are on their way to each provider. */
  byProvider: Record<string, number>
}

function Stats({ summary, detailed, byProvider }: StatsProps) {
  const { in_flight, accounts_healthy, accounts_total, requests_total, models_total } = summary
  const { error_rate_pct, recent_error_rate_pct } = summary
  // What went wrong last week is of no interest here, unless nothing else is known.
  const errors = recent_error_rate_pct ?? error_rate_pct
  const busy = Object.entries(byProvider).toSorted(([, a], [, b]) => b - a)

  return (
    <div className="grid gap-2">
      <Counts
        counts={[
          { label: 'In flight', value: in_flight ?? '–' },
          {
            label: 'Accounts',
            value: accounts_total === null ? '–' : `${accounts_healthy} / ${accounts_total}`,
          },
          {
            label: 'Requests',
            value: requests_total === null ? '–' : formatAmount(requests_total),
          },
          { label: 'Errors', value: errors === null ? '–' : formatPercent(errors) },
          ...(detailed ? [{ label: 'Models', value: models_total ?? '–' }] : []),
        ]}
      />
      {busy.length > 0 && (
        <ul className="flex flex-wrap gap-1" aria-label="In flight by provider">
          {busy.map(([provider, requests]) => (
            <li key={provider} className="lein-chip">
              {provider} <span className="text-foreground tabular-nums">{requests}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

interface ModelsProps {
  models: CLIProxyModel[]
  total: number | null
  now: number
  page: string
}

function Models({ models, total, now, page }: ModelsProps) {
  const available = models.filter(({ available_count }) => available_count > 0).length
  const cooling = models.filter(({ cooling_down }) => cooling_down.length > 0)

  return (
    <Part
      title="Models"
      aside={
        // A version that does not list them only names those that wait.
        total !== null && (
          <span>
            {available} of {total} available
          </span>
        )
      }
    >
      {cooling.length === 0 ? (
        <Nothing>
          {total === null
            ? 'Which models the accounts serve is not known.'
            : 'None is cooling down.'}
        </Nothing>
      ) : (
        <ul className="flex flex-wrap gap-1" aria-label="Models that are cooling down">
          {cooling.slice(0, MOST_MODELS).map(({ id, cooling_down, accounts_total }) => (
            <li key={id} className={`lein-chip max-w-full ${WARNING}`}>
              <span className="truncate">
                {id}
                {/* Another account may serve it in the meantime. */}
                {accounts_total > 1 && ` · ${cooling_down.length} of ${accounts_total} accounts`}
                {untilFirst(cooling_down, now)}
              </span>
            </li>
          ))}
        </ul>
      )}
      <More
        shown={Math.min(cooling.length, MOST_MODELS)}
        total={cooling.length}
        to={`${page}&tab=models`}
      />
    </Part>
  )
}

/** When the first of several is tried again. */
function untilFirst(waiting: CLIProxyModel['cooling_down'], now: number): string {
  const [first] = waiting
    .flatMap(({ retry_at }) => (retry_at ? [retry_at] : []))
    .toSorted((a, b) => Date.parse(a) - Date.parse(b))
  const until = formatUntil(first ?? null, now)

  return until ? ` · again ${until}` : ''
}

interface AccountsProps {
  accounts: CLIProxyAccount[]
  /** How many there are, of which some may have been left out. */
  total: number | null
  most: number
  now: number
  page: string
}

function Accounts({ accounts, total, most, now, page }: AccountsProps) {
  const shown = listedAccounts(accounts).slice(0, most)

  return (
    <Part title="Accounts">
      {shown.length === 0 ? (
        <Nothing>
          {total === null
            ? 'The accounts could not be read.'
            : 'The proxy has no accounts that someone signed in to.'}
        </Nothing>
      ) : (
        <Tiles size="wide">
          {shown.map((account) => (
            <Tile key={account.id}>
              <Account account={account} now={now} />
            </Tile>
          ))}
        </Tiles>
      )}
      <More
        shown={shown.length}
        total={Math.max(total ?? 0, accounts.length)}
        to={`${page}&tab=accounts`}
      />
    </Part>
  )
}

function Account({ account, now }: { account: CLIProxyAccount; now: number }) {
  const { provider, label, plan, tier, status, retry_at, model_cooldowns, recent_requests } =
    account
  const until = formatUntil(retry_at, now)
  const waits = [
    status === 'cooldown' && until && `Tried again ${until}`,
    model_cooldowns.length > 0 && `${plural(model_cooldowns.length, 'model')} cooling down`,
  ].filter(Boolean)

  return (
    <>
      <div className="flex items-start justify-between gap-2">
        <span className="min-w-0 truncate" title={label}>
          {label}
        </span>
        <AccountChip status={status} />
      </div>
      <div className="flex items-end justify-between gap-3">
        <div className="grid min-w-0 gap-0.5 text-xs text-muted-foreground">
          <p className="break-words">
            {[...new Set([provider, plan, tier])].filter(Boolean).join(' · ')}
          </p>
          {waits.length > 0 && <p className="text-destructive">{waits.join(' · ')}</p>}
        </div>
        <RecentRequests buckets={recent_requests} />
      </div>
    </>
  )
}

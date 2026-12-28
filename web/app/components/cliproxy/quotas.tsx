import { RefreshCw, RotateCcw } from 'lucide-react'

import { Meter } from '~/components/meter'
import {
  formatMetric,
  groupQuotas,
  isLow,
  quotaUntil,
  type AccountQuota,
  type CLIProxyAccount,
  type CLIProxyPlugin,
  type CLIProxyQuota,
} from '~/lib/cliproxy'
import { refreshQuota, resetCooldown, resetQuota, type ProxyActions } from '~/lib/cliproxy-actions'
import { formatDateTime } from '~/lib/health'
import { formatUntil, plural } from '~/lib/units'

import { ActionButton, ReadOnlyChip } from './action-button'

interface QuotasProps {
  accounts: CLIProxyAccount[]
  quotas: CLIProxyQuota[]
  plugins: CLIProxyPlugin[]
  actions: ProxyActions
  /** The time in milliseconds. */
  now: number
}

/** What is left of the quotas, by provider and account. */
export function Quotas({ accounts, quotas, plugins, actions, now }: QuotasProps) {
  const idle = quotas.filter(({ disabled }) => disabled).length
  const groups = groupQuotas(accounts, quotas)
  const names = new Map(plugins.map(({ id, name }) => [id, name]))

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-6" aria-labelledby="quotas-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="quotas-title" className="font-medium">
          Quotas and limits
        </h2>
        <span className="flex flex-wrap items-center gap-3">
          {idle > 0 && (
            <span className="text-xs text-muted-foreground">
              {plural(idle, 'window')} of disabled accounts left out
            </span>
          )}
          <ReadOnlyChip reason={actions.readOnly} />
        </span>
      </div>
      {groups.length === 0 ? (
        <div className="lein-notice">
          <b>No quota is known</b>
          Some providers say what is left along with their answers, so it shows up after the first
          requests. Others never do.
        </div>
      ) : (
        groups.map(([provider, known]) => (
          <section key={provider} className="grid gap-3" aria-label={provider}>
            <header className="flex flex-wrap items-center gap-3">
              <h3 className="min-w-0 truncate text-sm font-medium">{provider}</h3>
              <span className="text-xs text-muted-foreground">
                {plural(known.length, 'account')}
              </span>
              {known.some(({ windows }) => windows.some(isLow)) && (
                <span className="lein-chip border-destructive text-destructive">
                  Almost used up
                </span>
              )}
            </header>
            <ul className="grid gap-5 md:grid-cols-2 xl:grid-cols-3">
              {known.map((one) => (
                <li
                  key={one.account.id}
                  className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-4 p-5"
                >
                  <Account quota={one} names={names} actions={actions} now={now} />
                </li>
              ))}
            </ul>
          </section>
        ))
      )}
    </section>
  )
}

interface AccountProps {
  quota: AccountQuota
  /** The names of the plugins by their IDs. */
  names: Map<string, string>
  actions: ProxyActions
  now: number
}

function Account({ quota: { account, windows }, names, actions, now }: AccountProps) {
  const { label, plan, tier, quota_summary, quota_observed_at } = account
  const waits = account.status === 'cooldown' || account.model_cooldowns.length > 0
  const until = formatUntil(account.retry_at, now)
  const sources = [
    ...new Set([...windows, ...quota_summary].map(({ plugin }) => plugin).filter(Boolean)),
  ]

  return (
    <>
      <header className="grid gap-1.5">
        <h4 className="font-medium break-all">{label}</h4>
        <p className="flex flex-wrap items-center gap-1.5 empty:hidden">
          {plan && <span className="lein-chip lein-chip-strong">{plan}</span>}
          {tier && tier !== plan && <span className="lein-chip">{tier}</span>}
          {account.status === 'cooldown' && (
            <span className="lein-chip border-dashed border-destructive text-destructive">
              Cooling down{until && `, again ${until}`}
            </span>
          )}
          {sources.map((id) => (
            <span key={id} className="lein-chip" title="The plugin that was asked">
              {names.get(id) ?? id}
            </span>
          ))}
        </p>
      </header>
      {quota_summary.length > 0 && (
        <dl className="lein-facts" aria-label={`Balances of ${label}`}>
          {quota_summary.map((metric) => (
            <div key={`${metric.plugin} ${metric.key} ${metric.label}`}>
              <dt className="break-words">{metric.label}</dt>
              <dd className="text-end tabular-nums">{formatMetric(metric)}</dd>
            </div>
          ))}
        </dl>
      )}
      {windows.length > 0 && (
        <ul className="grid gap-4">
          {windows.map((window, index) => (
            // An account can have two windows of the same name.
            // oxlint-disable-next-line react/no-array-index-key
            <li key={`${window.plugin} ${window.group} ${window.window} ${index}`}>
              <Window quota={window} now={now} />
            </li>
          ))}
        </ul>
      )}
      {windows.length === 0 && quota_summary.length === 0 && (
        <p className="text-sm text-muted-foreground">Its provider has said nothing about it yet.</p>
      )}
      <footer className="grid gap-2 self-end">
        <div className="flex flex-wrap gap-2 empty:hidden">
          {account.supports_quota && account.auth_index && (
            <ActionButton actions={actions} intent={refreshQuota(account)} icon={RefreshCw} />
          )}
          {!actions.readOnly && account.auth_index && (
            <>
              {waits && (
                <ActionButton actions={actions} intent={resetCooldown(account)} icon={RotateCcw} />
              )}
              {account.supports_quota &&
                (sources.length > 1 ? sources : [sources[0]]).map((id) => (
                  <ActionButton
                    key={id ?? ''}
                    actions={actions}
                    intent={resetQuota(
                      account,
                      // Another plugin for the same provider might be asked otherwise.
                      id
                        ? { id, name: sources.length > 1 ? (names.get(id) ?? id) : '' }
                        : undefined,
                    )}
                    icon={RotateCcw}
                  />
                ))}
            </>
          )}
        </div>
        {quota_observed_at && (
          <p className="text-xs text-muted-foreground">
            Asked for at {formatDateTime(quota_observed_at)}
          </p>
        )}
      </footer>
    </>
  )
}

function Window({ quota, now }: { quota: CLIProxyQuota; now: number }) {
  const { account, group, window, description, remaining_pct, observed_at, renewed } = quota
  const until = quotaUntil(quota, now)

  return (
    <div
      className="grid gap-1.5"
      title={observed_at ? `Known since ${formatDateTime(observed_at)}` : undefined}
    >
      <Meter
        label={[group, window].filter(Boolean).join(' · ')}
        name={[account, group, window].filter(Boolean).join(' ')}
        percent={remaining_pct}
        of="left"
        detail={until ? `resets ${until}` : undefined}
        alarm={isLow(quota)}
      />
      {(description || renewed) && (
        <p className="text-xs break-words text-muted-foreground">
          {[description, renewed && 'Not used since it was reset'].filter(Boolean).join(' · ')}
        </p>
      )}
    </div>
  )
}

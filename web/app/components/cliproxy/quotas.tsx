import { Meter } from '~/components/meter'
import { groupQuotas, isLow, type CLIProxyQuota } from '~/lib/cliproxy'
import { formatDateTime } from '~/lib/health'
import { formatUntil, plural } from '~/lib/units'

interface QuotasProps {
  quotas: CLIProxyQuota[]
  /** The time in milliseconds. */
  now: number
}

/** What is left of the quotas, by provider. */
export function Quotas({ quotas, now }: QuotasProps) {
  const used = quotas.filter(({ disabled }) => !disabled)
  const idle = quotas.length - used.length

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="quotas-title">
      <div className="flex flex-wrap items-baseline justify-between gap-3">
        <h2 id="quotas-title" className="font-medium">
          Quotas
        </h2>
        {idle > 0 && (
          <p className="text-xs text-muted-foreground">
            {plural(idle, 'window')} of disabled accounts left out
          </p>
        )}
      </div>
      {used.length === 0 ? (
        <div className="lein-notice">
          <b>No quota is known</b>
          Some providers say what is left along with their answers, so it shows up after the first
          requests. Others never do.
        </div>
      ) : (
        <ul className="grid gap-5 md:grid-cols-2 xl:grid-cols-3">
          {groupQuotas(used).map(([provider, windows]) => (
            <li key={provider} className="lein-box grid min-w-0 content-start gap-4 p-5">
              <header className="flex items-center justify-between gap-3">
                <h3 className="min-w-0 truncate font-medium">{provider}</h3>
                {windows.some(isLow) && (
                  <span className="lein-chip shrink-0 border-destructive text-destructive">
                    Almost used up
                  </span>
                )}
              </header>
              <ul className="grid gap-4">
                {windows.map((window, index) => (
                  // An account can have two windows of the same name.
                  // oxlint-disable-next-line react/no-array-index-key
                  <li key={`${window.account_id} ${window.group} ${window.window} ${index}`}>
                    <Window quota={window} now={now} />
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function Window({ quota, now }: { quota: CLIProxyQuota; now: number }) {
  const { account, group, window, remaining_pct, resets_at, observed_at, renewed } = quota
  const until = formatUntil(resets_at, now)

  return (
    <div
      className="grid gap-1.5"
      title={observed_at ? `Known since ${formatDateTime(observed_at)}` : undefined}
    >
      <Meter
        label={account}
        name={[account, group, window].filter(Boolean).join(' ')}
        percent={remaining_pct}
        of="left"
        detail={until ? `resets ${until}` : undefined}
        alarm={isLow(quota)}
      />
      <p className="flex flex-wrap items-center gap-1">
        <span className="lein-chip">{window}</span>
        {group && <span className="lein-chip">{group}</span>}
        {renewed && (
          <span className="text-xs text-muted-foreground">Not used since it was reset</span>
        )}
      </p>
    </div>
  )
}

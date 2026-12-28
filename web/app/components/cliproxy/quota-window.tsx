import { Meter } from '~/components/meter'
import { isLow, quotaUntil, type CLIProxyQuota } from '~/lib/cliproxy'
import { formatDateTime } from '~/lib/health'

/** What is left of one limit, and until when. */
export function QuotaWindow({ quota, now }: { quota: CLIProxyQuota; now: number }) {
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

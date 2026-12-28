import { Meter } from '~/components/meter'
import { cliproxySummary, isLow } from '~/lib/cliproxy'
import { formatAmount, formatPercent } from '~/lib/units'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'

/** As many as fit into a widget. The others have more left. */
const MOST_QUOTAS = 4

export function CLIProxyOverview(props: OverviewWidgetProps) {
  return (
    <ConnectorOverview {...props} kind="cliproxy" system="CLIProxy">
      {({ payload }) => {
        const summary = cliproxySummary(payload)

        if (!summary) {
          return null
        }

        const { in_flight, accounts_healthy, accounts_total, requests_total } = summary
        const { lowest_quotas, error_rate_pct, recent_error_rate_pct } = summary
        // What went wrong last week is of no interest here, unless nothing else is known.
        const errors = recent_error_rate_pct ?? error_rate_pct
        const quotas = lowest_quotas
          .toSorted((a, b) => a.remaining_pct - b.remaining_pct)
          .slice(0, MOST_QUOTAS)

        return (
          <>
            {quotas.length > 0 && (
              <div className="grid gap-3 sm:grid-cols-2">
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
            )}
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
              ]}
            />
          </>
        )
      }}
    </ConnectorOverview>
  )
}

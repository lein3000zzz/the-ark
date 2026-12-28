import { Meter } from '~/components/meter'
import { grafanaSummary } from '~/lib/grafana'
import { plural, share } from '~/lib/units'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'

/** The names of what fires are in the connector's own message, over the numbers. */
export function GrafanaAlerts(props: OverviewWidgetProps) {
  return (
    <ConnectorOverview {...props} kind="grafana" system="Grafana">
      {({ payload }) => {
        const summary = grafanaSummary(payload)

        if (!summary) {
          return null
        }

        const { alerts_total, alerts_normal, alerts_firing, alerts_pending } = summary
        const { queries_total, queries_failed } = summary

        return (
          <>
            {alerts_total !== null && alerts_normal !== null && alerts_total > 0 && (
              <Meter
                label="Alert rules"
                percent={share(alerts_normal, alerts_total)}
                of="normal"
                detail={plural(alerts_total, 'rule')}
                alarm={!!alerts_firing}
              />
            )}
            <Counts
              counts={[
                {
                  label: 'Firing',
                  value: (
                    <span className={alerts_firing ? 'text-destructive' : ''}>
                      {alerts_firing ?? '–'}
                    </span>
                  ),
                },
                { label: 'Pending', value: alerts_pending ?? '–' },
                ...(queries_total > 0
                  ? [
                      {
                        label: 'Metrics',
                        value: `${queries_total - queries_failed} / ${queries_total}`,
                      },
                    ]
                  : []),
                { label: 'Dashboards', value: summary.dashboards_count ?? '–' },
              ]}
            />
          </>
        )
      }}
    </ConnectorOverview>
  )
}

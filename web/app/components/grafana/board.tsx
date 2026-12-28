import { useSearchParams } from 'react-router'

import type { ConnectorBody, SnapshotBody } from '~/api/client'
import { HistoryPanel, type Metric } from '~/components/connectors/history-panel'
import { Notes, NothingYet, Trouble } from '~/components/connectors/notices'
import { StatCards } from '~/components/stat-cards'
import {
  grafanaPayload,
  queryMetric,
  type GrafanaReading,
  type GrafanaSummary,
} from '~/lib/grafana'
import { formatCount, formatIn } from '~/lib/units'
import { useNow } from '~/lib/use-now'

import { Alerts } from './alerts'
import { Dashboards } from './dashboards'
import { QueryCards } from './query-cards'

const ALERT_METRICS: Metric[] = [
  { key: 'alerts_firing', label: 'Firing alerts', format: formatCount },
  { key: 'alerts_pending', label: 'Pending alerts', format: formatCount },
  { key: 'alerts_total', label: 'Alert rules', format: formatCount },
  { key: 'dashboards_count', label: 'Dashboards', format: formatCount },
  { key: 'datasources_count', label: 'Data sources', format: formatCount },
]

const metricsOf = (readings: GrafanaReading[]): Metric[] => [
  ...ALERT_METRICS,
  ...readings.map(({ id, title, unit }) => ({
    key: queryMetric(id),
    label: title,
    format: formatIn(unit),
  })),
]

const PARTS = { alerts: 'Alerts', dashboards: 'Dashboards', datasources: 'Data sources' }

/** Everything about one Grafana. The links of the search name an alert in it. */
export function Board({
  connector,
  snapshot,
}: {
  connector: ConnectorBody
  snapshot: SnapshotBody
}) {
  const [params] = useSearchParams()
  const now = useNow(snapshot.recorded_at)
  const payload = grafanaPayload(snapshot.payload)
  const readAt = connector.last_polled_at ?? undefined

  if (!payload) {
    return <NothingYet />
  }

  const { summary, alerts, rule_problems, queries, dashboards, notes } = payload

  return (
    <>
      <Trouble connector={connector} title="Someone has to look at this Grafana" />
      <Notes notes={notes} labels={PARTS} />
      <Summary summary={summary} />
      <Alerts
        alerts={alerts}
        problems={rule_problems}
        summary={summary}
        now={now}
        focused={params.get('alert')}
      />
      <QueryCards
        connector={connector.id}
        readings={queries}
        recordedAt={snapshot.recorded_at}
        readAt={readAt}
      />
      <HistoryPanel connector={connector.id} metrics={metricsOf(queries)} readAt={readAt} />
      <Dashboards dashboards={dashboards} total={summary.dashboards_count} />
    </>
  )
}

function Summary({ summary }: { summary: GrafanaSummary }) {
  return (
    <StatCards
      label="Grafana"
      stats={[
        {
          label: 'Firing alerts',
          value: summary.alerts_firing,
          of: summary.alerts_total ?? undefined,
          alarm: !!summary.alerts_firing,
        },
        { label: 'Pending alerts', value: summary.alerts_pending },
        { label: 'Dashboards', value: summary.dashboards_count },
        { label: 'Data sources', value: summary.datasources_count },
        {
          label: 'Grafana version',
          value: summary.version || null,
          detail: summary.database === 'ok' ? 'Database is ok' : `Database: ${summary.database}`,
        },
      ]}
    />
  )
}

import { Star } from 'lucide-react'
import { useMemo } from 'react'

import { Sparkline } from '~/components/charts/sparkline'
import { ExternalLink } from '~/components/external-link'
import { Meter } from '~/components/meter'
import { connectorPath } from '~/lib/connector-page'
import {
  grafanaSummary,
  lastHour,
  listedAlerts,
  listedDashboards,
  type GrafanaAlert,
  type GrafanaDashboard,
  type GrafanaPayload,
  type GrafanaReading,
  type GrafanaSummary,
} from '~/lib/grafana'
import { formatDateTime } from '~/lib/health'
import { formatIn, formatSince, plural, share } from '~/lib/units'
import { useNow } from '~/lib/use-now'
import { displayOf, type Density, type Display } from '~/lib/widget-config'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'
import { ALARM, More, Nothing, Part, Tile, Tiles } from './parts'

/** As many links as are found at a glance. The others are on the connector's own page. */
const MOST_DASHBOARDS = 8

export function GrafanaAlerts(props: OverviewWidgetProps) {
  const display = displayOf('grafana_alerts', props.config)

  return (
    <ConnectorOverview {...props} kind="grafana" system="Grafana">
      {({ payload, recorded_at }, { id }) => {
        const summary = grafanaSummary(payload)

        return (
          summary && (
            <Overview
              summary={summary}
              lists={payload}
              display={display}
              recordedAt={recorded_at}
              page={connectorPath('grafana', id)}
            />
          )
        )
      }}
    </ConnectorOverview>
  )
}

interface OverviewProps {
  summary: GrafanaSummary
  /** What else was loaded, which is only what is shown. */
  lists: Partial<Pick<GrafanaPayload, 'alerts' | 'queries' | 'dashboards'>>
  display: Display<'grafana_alerts'>
  recordedAt: string
  /** The address of all of it. */
  page: string
}

function Overview({ summary, lists, display, recordedAt, page }: OverviewProps) {
  const { density, settings } = display
  const { alerts, queries, dashboards } = lists
  const now = useNow(recordedAt)

  return (
    <>
      {settings.show_stats && <Stats summary={summary} density={density} />}
      {settings.show_firing_list && Array.isArray(alerts) && (
        <Alerts
          alerts={listedAlerts(alerts)}
          known={summary.alerts_firing !== null}
          most={settings.max_items}
          now={now}
          page={page}
        />
      )}
      {settings.show_metrics && Array.isArray(queries) && <Metrics readings={queries} />}
      {settings.show_dashboards && Array.isArray(dashboards) && (
        <Dashboards
          dashboards={listedDashboards(dashboards)}
          known={summary.dashboards_count !== null}
          page={page}
        />
      )}
    </>
  )
}

function Stats({ summary, density }: { summary: GrafanaSummary; density: Density }) {
  const { alerts_total, alerts_normal, alerts_firing, alerts_pending } = summary
  const { queries_total, queries_failed } = summary

  return (
    <>
      {density !== 'compact' &&
        alerts_total !== null &&
        alerts_normal !== null &&
        alerts_total > 0 && (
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
          // Otherwise it is what the bar shows.
          ...(density === 'standard' ? [] : [{ label: 'Normal', value: alerts_normal ?? '–' }]),
          ...(queries_total > 0 && density !== 'compact'
            ? [{ label: 'Metrics', value: `${queries_total - queries_failed} / ${queries_total}` }]
            : []),
          { label: 'Dashboards', value: summary.dashboards_count ?? '–' },
        ]}
      />
    </>
  )
}

interface AlertsProps {
  alerts: GrafanaAlert[]
  /** Whether Grafana said what fires at all. */
  known: boolean
  most: number
  now: number
  page: string
}

function Alerts({ alerts, known, most, now, page }: AlertsProps) {
  const shown = alerts.slice(0, most)

  return (
    <Part title="Alerts">
      {shown.length === 0 ? (
        <Nothing>{known ? 'Nothing fires.' : 'Nobody knows whether something fires.'}</Nothing>
      ) : (
        <Tiles size="wide">
          {shown.map((alert, index) => (
            // Two alerts of one rule may have the same labels, such as none.
            // oxlint-disable-next-line react/no-array-index-key
            <Tile key={`${alert.rule_uid} ${alert.name} ${index}`}>
              <Alert alert={alert} now={now} />
            </Tile>
          ))}
        </Tiles>
      )}
      <More shown={shown.length} total={alerts.length} to={page} />
    </Part>
  )
}

function Alert({ alert, now }: { alert: GrafanaAlert; now: number }) {
  const { name, state, labels, summary, active_since, silenced, rule_url } = alert
  const firing = state === 'firing'
  const since = formatSince(active_since, now)

  return (
    <>
      <p className="min-w-0 break-words">
        <ExternalLink to={rule_url}>{name}</ExternalLink>
      </p>
      <p className="flex flex-wrap items-center gap-1.5">
        <span className={`lein-chip ${firing ? ALARM : ''}`}>{firing ? 'Firing' : 'Pending'}</span>
        {labels.severity && (
          <span className="lein-chip" title="Severity">
            {labels.severity}
          </span>
        )}
        {silenced && <span className="lein-chip">Silenced</span>}
        {since && active_since && (
          <span
            className="text-xs text-muted-foreground tabular-nums"
            title={formatDateTime(active_since)}
          >
            {since}
          </span>
        )}
      </p>
      {summary && (
        <p className="truncate text-xs text-muted-foreground" title={summary}>
          {summary}
        </p>
      )}
    </>
  )
}

function Metrics({ readings }: { readings: GrafanaReading[] }) {
  return (
    <Part title="Metrics">
      {readings.length === 0 ? (
        <Nothing>Edit the connector to add numbers from the data sources of Grafana.</Nothing>
      ) : (
        <Tiles>
          {readings.map((reading) => (
            <Tile key={reading.id}>
              <Metric reading={reading} />
            </Tile>
          ))}
        </Tiles>
      )}
    </Part>
  )
}

function Metric({ reading }: { reading: GrafanaReading }) {
  const { title, unit, error, value, times } = reading
  const line = useMemo(() => lastHour(reading), [reading])

  return (
    <>
      <p className="truncate text-xs text-muted-foreground" title={title}>
        {title}
      </p>
      <p className="text-lg tabular-nums">{value === null ? '–' : formatIn(unit)(value)}</p>
      {error ? (
        <p className="text-xs break-words text-destructive">{error}</p>
      ) : (
        times.length > 1 && <Sparkline data={line} label={`${title} over the last hour`} />
      )}
    </>
  )
}

interface DashboardsProps {
  dashboards: GrafanaDashboard[]
  /** Whether Grafana said which there are. */
  known: boolean
  page: string
}

function Dashboards({ dashboards, known, page }: DashboardsProps) {
  const shown = dashboards.slice(0, MOST_DASHBOARDS)

  return (
    <Part title="Dashboards">
      {shown.length === 0 ? (
        <Nothing>{known ? 'There are none.' : 'The dashboards could not be read.'}</Nothing>
      ) : (
        <ul className="flex flex-wrap gap-x-5 gap-y-1.5 text-sm">
          {shown.map(({ uid, title, starred, url }, index) => (
            <li key={uid || `${title} ${index}`} className="flex min-w-0 items-center gap-1.5">
              <ExternalLink to={url}>{title}</ExternalLink>
              {starred && (
                <Star size={11} className="shrink-0 text-muted-foreground" aria-label="Starred" />
              )}
            </li>
          ))}
        </ul>
      )}
      <More shown={shown.length} total={dashboards.length} to={page} />
    </Part>
  )
}

import { useMemo, useState } from 'react'

import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { Choice } from '~/components/choice'
import { HistoryChart, HistoryFailure } from '~/components/connectors/history-panel'
import { RANGES, type HistoryRange } from '~/lib/chart'
import { lastHour, queryMetric, type GrafanaReading } from '~/lib/grafana'
import { formatDateTime } from '~/lib/health'
import { formatIn } from '~/lib/units'
import { useHistory, type LoadedHistory } from '~/lib/use-history'

const HEIGHT = 150
const HOUR = 60 * 60

interface QueryCardsProps {
  connector: string
  readings: GrafanaReading[]
  /** When the numbers were read. */
  recordedAt: string
  readAt: string | undefined
}

/** The numbers that were chosen, each with its own chart, over the same time. */
export function QueryCards({ connector, readings, recordedAt, readAt }: QueryCardsProps) {
  const [range, setRange] = useState<HistoryRange>('1h')
  // Grafana sends the last hour along. Further back is what was kept here.
  const { history, failed, retry } = useHistory(connector, range === '1h' ? null : range, readAt)

  if (readings.length === 0) {
    return (
      <section className="lein-notice" aria-label="Metrics">
        <b>There are no metrics yet</b>
        Edit this connector to add numbers from the data sources of Grafana, such as Prometheus.
      </section>
    )
  }

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="metrics-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="metrics-title" className="font-medium">
          Metrics
        </h2>
        <Choice label="Time range" options={RANGES} selected={range} onSelect={setRange} />
      </div>
      {failed && <HistoryFailure onRetry={retry} />}
      <ul className="grid gap-5 md:grid-cols-2 xl:grid-cols-3">
        {readings.map((reading) => (
          <li
            key={reading.id}
            className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-4 p-5"
          >
            <Card
              reading={reading}
              range={range}
              history={history}
              failed={failed}
              recordedAt={recordedAt}
            />
          </li>
        ))}
      </ul>
    </section>
  )
}

interface CardProps {
  reading: GrafanaReading
  range: HistoryRange
  history: LoadedHistory | null
  failed: boolean
  recordedAt: string
}

function Card({ reading, range, history, failed, recordedAt }: CardProps) {
  const { id, title, unit, error, value, at, series, series_total } = reading
  const format = formatIn(unit)

  return (
    <>
      <header className="grid gap-1">
        <h3 className="truncate text-sm text-muted-foreground" title={title}>
          {title}
        </h3>
        <p className="text-2xl tabular-nums">{value === null ? '–' : format(value)}</p>
        {error ? (
          <p className="text-xs break-words text-destructive">{error}</p>
        ) : (
          value === null && (
            <p className="text-xs text-muted-foreground">
              {at ? `Nothing since ${formatDateTime(at)}` : 'The query brought nothing.'}
            </p>
          )
        )}
      </header>
      {range === '1h' ? (
        !error && <LastHour reading={reading} to={Date.parse(recordedAt) / 1000} />
      ) : history ? (
        <HistoryChart
          history={history}
          metric={{ key: queryMetric(id), label: drawnName(reading), format }}
          height={HEIGHT}
        />
      ) : (
        !failed && <div className="lein-placeholder" style={{ height: HEIGHT }} aria-busy />
      )}
      {series.length > 1 && (
        <details className="lein-fold text-sm">
          <summary>{series_total} series, of which the first is drawn</summary>
          <dl className="lein-facts pt-2">
            {series.map((one, index) => (
              // The names come from Grafana, which may give the same one twice.
              // oxlint-disable-next-line react/no-array-index-key
              <div key={`${one.name} ${index}`}>
                <dt className="break-all">{one.name}</dt>
                <dd className="tabular-nums">{one.value === null ? '–' : format(one.value)}</dd>
              </div>
            ))}
          </dl>
        </details>
      )}
    </>
  )
}

/** Which of several series is drawn. A single one may be named after its whole expression. */
const drawnName = ({ title, series }: GrafanaReading): string =>
  (series.length > 1 && series[0]?.name) || title

function LastHour({ reading, to }: { reading: GrafanaReading; to: number }) {
  return (
    <TimeSeriesChart
      label={`${drawnName(reading)}, times in UTC`}
      data={useMemo(() => lastHour(reading), [reading])}
      from={to - HOUR}
      to={to}
      format={formatIn(reading.unit)}
      height={HEIGHT}
    />
  )
}

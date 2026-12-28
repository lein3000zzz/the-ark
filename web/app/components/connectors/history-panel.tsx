import { useMemo, useState } from 'react'

import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { Choice } from '~/components/choice'
import { SelectField } from '~/components/form-select'
import { metricOf, RANGES, type HistoryRange } from '~/lib/chart'
import { useHistory, type LoadedHistory } from '~/lib/use-history'

const HEIGHT = 220

export interface Metric {
  key: string
  label: string
  /** Writes a value with its unit. Must stay the same function between renders. */
  format: (value: number) => string
}

interface HistoryPanelProps {
  connector: string
  /** At least one. The first is shown at first. */
  metrics: Metric[]
  /** When the connector was read last. What came since is loaded then. */
  readAt: string | undefined
}

/** A connector's metrics over time, one at a time. */
export function HistoryPanel({ connector, metrics, readAt }: HistoryPanelProps) {
  const [range, setRange] = useState<HistoryRange>('24h')
  const [chosen, setChosen] = useState(metrics[0]?.key)
  const { history, failed, retry } = useHistory(connector, range, readAt)

  // A node may be gone since its metric was chosen.
  const metric = metrics.find(({ key }) => key === chosen) ?? metrics[0]

  if (!metric) {
    return null
  }

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-label="History"
    >
      <div className="flex flex-wrap items-end justify-between gap-4">
        <SelectField
          label="History of"
          value={metric.key}
          onChange={({ target }) => setChosen(target.value)}
          options={metrics.map(({ key, label }) => ({ value: key, label }))}
        />
        <Choice label="Time range" options={RANGES} selected={range} onSelect={setRange} />
      </div>
      {failed && <HistoryFailure onRetry={retry} />}
      {history ? (
        <HistoryChart history={history} metric={metric} height={HEIGHT} />
      ) : (
        !failed && <div className="lein-placeholder" style={{ height: HEIGHT }} aria-busy />
      )}
    </section>
  )
}

export function HistoryFailure({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="lein-notice lein-notice-danger" role="alert">
      <b>The history could not be loaded</b>
      <span>
        <button type="button" className="lein-button lein-button-small mt-2" onClick={onRetry}>
          Try again
        </button>
      </span>
    </div>
  )
}

interface HistoryChartProps {
  history: LoadedHistory
  metric: Metric
  height: number
}

/** One metric of a history that was loaded. */
export function HistoryChart({
  history: { from, to, body },
  metric: { key, label, format },
  height,
}: HistoryChartProps) {
  return (
    <TimeSeriesChart
      label={`${label}, times in UTC`}
      data={useMemo(() => metricOf(body, key), [body, key])}
      from={from}
      to={to}
      format={format}
      height={height}
    />
  )
}

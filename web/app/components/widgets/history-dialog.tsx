import { useEffect, useMemo, useState } from 'react'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type BookmarkBody, type HistoryBody } from '~/api/client'
import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { Dialog } from '~/components/dialog'
import { formatShare, mean, metricOf, RANGES, type HistoryRange } from '~/lib/chart'
import { formatLatency } from '~/lib/health'

const HEIGHT = 220

interface Loaded {
  range: HistoryRange
  /** When it was loaded, in seconds since 1970: the right end of the chart. */
  at: number
  /** Null when it could not be loaded. */
  history: HistoryBody | null
}

/** How long a bookmark's service took to answer, over time. */
export function HistoryDialog({
  bookmark,
  onClose,
}: {
  bookmark: BookmarkBody
  onClose: () => void
}) {
  const [range, setRange] = useState<HistoryRange>('24h')
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const { id } = bookmark

  useEffect(() => {
    let closed = false

    async function load() {
      const outcome = await attempt(
        createBrowserClient().GET('/api/v1/bookmarks/{id}/history', {
          params: { path: { id }, query: { range } },
        }),
      )

      if (!closed) {
        setLoaded({ range, at: Date.now() / 1000, history: outcome.ok ? outcome.data : null })
      }
    }

    void load()

    return () => {
      closed = true
    }
  }, [id, range])

  return (
    <Dialog title={`${bookmark.title}: latency`} wide onClose={onClose}>
      <div className="grid gap-4">
        <div className="lein-choice justify-self-start" role="radiogroup" aria-label="Time range">
          {RANGES.map(({ id: value, label }) => (
            <label key={value}>
              <input
                type="radio"
                name="range"
                value={value}
                checked={range === value}
                onChange={() => setRange(value)}
              />
              {label}
            </label>
          ))}
        </div>
        {loaded?.range === range ? (
          <History loaded={loaded} />
        ) : (
          <div className="lein-placeholder" style={{ height: HEIGHT }} aria-busy />
        )}
        <form method="dialog" className="flex justify-end">
          <button className="lein-button">Close</button>
        </form>
      </div>
    </Dialog>
  )
}

function History({ loaded: { range, at, history } }: { loaded: Loaded }) {
  const latency = useMemo(() => history && metricOf(history, 'latency_ms'), [history])
  const seconds = RANGES.find(({ id }) => id === range)?.seconds ?? 0

  if (!history || !latency) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        The history could not be loaded. Choose a range to try again.
      </div>
    )
  }

  const up = mean(metricOf(history, 'up').values)
  const average = mean(latency.values)

  return (
    <>
      <dl className="flex flex-wrap gap-x-8 gap-y-2 text-sm">
        <div>
          <dt className="text-muted-foreground">Answered</dt>
          <dd className="text-lg">{up === null ? '–' : formatShare(up)}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Average latency</dt>
          <dd className="text-lg">{average === null ? '–' : formatLatency(average)}</dd>
        </div>
      </dl>
      <TimeSeriesChart
        label="Latency, times in UTC"
        data={latency}
        from={at - seconds}
        to={at}
        format={formatLatency}
        height={HEIGHT}
      />
    </>
  )
}

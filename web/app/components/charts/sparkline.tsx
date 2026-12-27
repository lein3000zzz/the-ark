import { useMemo } from 'react'
import type uPlot from 'uplot'

import { lonely, withZero, type ChartData } from '~/lib/chart'

import { usePlot, type ChartColors } from './use-plot'

const HEIGHT = 28

const options = (colors: ChartColors): Omit<uPlot.Options, 'width' | 'height'> => ({
  padding: [3, 3, 3, 3],
  legend: { show: false },
  cursor: { show: false },
  axes: [{ show: false }, { show: false }],
  scales: { x: { time: false }, y: { range: (_, low, high) => withZero(low, high) } },
  series: [
    {},
    {
      stroke: colors.line,
      width: 1.5,
      points: {
        show: false,
        size: 4,
        fill: colors.line,
        filter: (chart, series) => lonely([...(chart.data[series] ?? [])]),
      },
    },
  ],
})

/** The shape of a metric over time, without axes. What it shows has to be said in words too. */
export function Sparkline({ data, label }: { data: ChartData; label: string }) {
  const { host } = usePlot({
    height: HEIGHT,
    data: useMemo(() => [data.times, data.values], [data]),
    options,
  })

  return (
    // The picture is drawn on a canvas in here.
    <div
      ref={host}
      className="w-full overflow-hidden"
      style={{ height: HEIGHT }}
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
      role="img"
      aria-label={label}
    />
  )
}

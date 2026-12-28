import { useId, useMemo, useState, type KeyboardEvent } from 'react'
import type uPlot from 'uplot'

import { formatTick, lonely, withZero, type ChartData } from '~/lib/chart'
import { formatDateTime } from '~/lib/health'

import { usePlot, type ChartColors } from './use-plot'

interface TimeSeriesChartProps {
  /** What the values are, such as Latency. */
  label: string
  data: ChartData
  /** The ends of the time axis, in seconds since 1970. */
  from: number
  to: number
  /** Writes a value with its unit. Must stay the same function between renders. */
  format: (value: number) => string
  height?: number
}

interface Hover {
  index: number
  left: number
  /** Which side of the line has room for the text. */
  flip: boolean
}

const FONT = '11px system-ui, sans-serif'

/**
 * One metric over time, with the range between its lowest and highest values behind the line.
 * Metrics of different kinds go into charts of their own, one above the other.
 */
export function TimeSeriesChart({
  label,
  data,
  from,
  to,
  format,
  height = 220,
}: TimeSeriesChartProps) {
  const id = useId()
  const [hover, setHover] = useState<Hover | null>(null)
  const [asTable, setAsTable] = useState(false)

  // A value that stands for some minutes may begin before the time that was asked for, and the
  // server's clock may be ahead.
  const start = Math.min(from, data.times[0] ?? from)
  const end = Math.max(to, data.times.at(-1) ?? to)

  const options = useMemo(
    () =>
      (colors: ChartColors, plots: typeof uPlot): Omit<uPlot.Options, 'width' | 'height'> => ({
        padding: [8, 8, 0, 0],
        legend: { show: false },
        tzDate: (seconds) => plots.tzDate(new Date(seconds * 1000), 'Etc/UTC'),
        scales: {
          x: { range: () => [start, end] },
          y: { range: (_, low, high) => withZero(low, high) },
        },
        cursor: {
          y: false,
          drag: { x: false, y: false },
          points: { size: 9, width: 2, stroke: colors.surface, fill: colors.line },
        },
        axes: [
          {
            stroke: colors.text,
            font: FONT,
            size: 28,
            grid: { show: false },
            ticks: { stroke: colors.grid, width: 1, size: 4 },
            values: (_, marks, _axis, _space, step) =>
              marks.map((mark) => formatTick(mark, step || end - start)),
          },
          {
            stroke: colors.text,
            font: FONT,
            // As wide as the longest of the labels, whose units may be long.
            size: (_, labels) => Math.max(64, ...(labels ?? []).map((text) => text.length * 7 + 5)),
            grid: { stroke: colors.grid, width: 1 },
            ticks: { show: false },
            values: (_, marks) => marks.map(format),
          },
        ],
        series: [
          {},
          { width: 0, points: { show: false } },
          { width: 0, points: { show: false } },
          {
            stroke: colors.line,
            width: 2,
            points: {
              show: false,
              size: 6,
              fill: colors.line,
              filter: (chart, series) => lonely([...(chart.data[series] ?? [])]),
            },
          },
        ],
        bands: [{ series: [2, 1], fill: colors.band }],
        hooks: {
          setCursor: [
            (chart) => {
              const { idx, left } = chart.cursor

              if (idx == null || left == null || left < 0) {
                setHover(null)

                return
              }

              const at = Math.round(chart.valToPos(chart.data[0][idx] ?? 0, 'x'))

              setHover({
                index: idx,
                left: at + chart.bbox.left / devicePixelRatio,
                flip: at > chart.bbox.width / devicePixelRatio / 2,
              })
            },
          ],
        },
      }),
    [start, end, format],
  )
  const { host, plot } = usePlot({
    height,
    data: useMemo(
      () => [data.times, data.low ?? data.values, data.high ?? data.values, data.values],
      [data],
    ),
    options,
  })

  /** The arrow keys do what the pointer does. */
  function onKeyDown(event: KeyboardEvent) {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key]
    const chart = plot.current

    if (step === undefined || !chart || data.times.length === 0) {
      return
    }

    event.preventDefault()

    const last = data.times.length - 1
    const index = Math.min(Math.max((hover?.index ?? (step > 0 ? -1 : last + 1)) + step, 0), last)

    chart.setCursor({ left: chart.valToPos(data.times[index]!, 'x'), top: 0 })
  }

  return (
    <figure className="grid gap-2">
      <figcaption id={`${id}-label`} className="text-sm text-muted-foreground">
        {label}
      </figcaption>
      <div className="relative">
        {/* The picture is drawn on a canvas in here, and the arrow keys read values off it. */}
        {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions */}
        <div
          ref={host}
          className="w-full overflow-hidden focus-visible:outline-2 focus-visible:outline-neon"
          style={{ height }}
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
          role="img"
          aria-labelledby={`${id}-label`}
          aria-describedby={`${id}-value`}
          // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
          tabIndex={0}
          onKeyDown={onKeyDown}
          onBlur={() => plot.current?.setCursor({ left: -10, top: -10 })}
        />
        {data.values.every((value) => value === null) && (
          <p className="pointer-events-none absolute inset-0 grid place-items-center text-sm text-muted-foreground">
            Nothing was measured in this time.
          </p>
        )}
        <output
          id={`${id}-value`}
          className={hover ? 'lein-tooltip pointer-events-none absolute top-2' : 'sr-only'}
          style={
            hover
              ? {
                  left: hover.left,
                  translate: hover.flip ? 'calc(-100% - 0.6rem)' : '0.6rem',
                }
              : undefined
          }
        >
          {hover && <Reading data={data} index={hover.index} format={format} />}
        </output>
      </div>
      <details
        className="text-sm text-muted-foreground"
        onToggle={(event) => setAsTable(event.currentTarget.open)}
      >
        <summary className="cursor-pointer">As a table</summary>
        {asTable && <Table label={label} data={data} format={format} />}
      </details>
    </figure>
  )
}

interface ReadingProps {
  data: ChartData
  index: number
  format: (value: number) => string
}

function describe({ data, index, format }: ReadingProps): string {
  const value = data.values[index]
  const low = data.low?.[index]
  const high = data.high?.[index]

  if (value == null) {
    return 'No answer'
  }

  return low != null && high != null && low !== high
    ? `${format(value)} (${format(low)} to ${format(high)})`
    : format(value)
}

const timeOf = (seconds: number) => formatDateTime(new Date(seconds * 1000).toISOString())

function Reading(props: ReadingProps) {
  return (
    <>
      <b className="block font-medium">{describe(props)}</b>
      {timeOf(props.data.times[props.index] ?? 0)}
    </>
  )
}

function Table({ label, data, format }: Omit<ReadingProps, 'index'> & { label: string }) {
  return (
    <div className="mt-2 max-h-60 overflow-y-auto">
      <table className="lein-table">
        <thead>
          <tr>
            <th scope="col">Time</th>
            <th scope="col">{label}</th>
          </tr>
        </thead>
        <tbody>
          {data.times.map((time, index) => (
            <tr key={time}>
              <td>{timeOf(time)}</td>
              <td>{describe({ data, index, format })}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

import type { HistoryBody } from '~/api/client'

export type HistoryRange = HistoryBody['range']

export const RANGES: { id: HistoryRange; label: string; seconds: number }[] = [
  { id: '1h', label: '1 hour', seconds: 60 * 60 },
  { id: '24h', label: '24 hours', seconds: 24 * 60 * 60 },
  { id: '7d', label: '7 days', seconds: 7 * 24 * 60 * 60 },
  { id: '30d', label: '30 days', seconds: 30 * 24 * 60 * 60 },
]

/** One metric over time. A null is a time without a value. */
export interface ChartData {
  /** Seconds since 1970, rising. */
  times: number[]
  values: (number | null)[]
  /** The lowest and highest of each time, when a value stands for more than one. */
  low?: (number | null)[]
  high?: (number | null)[]
}

export function metricOf(history: HistoryBody, key: string): ChartData {
  const series = history.series.find((candidate) => candidate.key === key)
  const none = history.times.map(() => null)

  if (!series) {
    return { times: history.times, values: none }
  }

  return history.step_sec > 0
    ? { times: history.times, values: series.avg, low: series.min, high: series.max }
    : { times: history.times, values: series.avg }
}

/** The ends of the value axis. Zero is on it, as a small change must not look like a big one. */
export function withZero(low: number | null, high: number | null): [number, number] {
  const bottom = Math.min((low ?? 0) * 1.1, 0)
  const top = Math.max((high ?? 0) * 1.1, 0)

  return bottom === top ? [0, 1] : [bottom, top]
}

/** The mean of what there is, or null. */
export function mean(values: (number | null)[]): number | null {
  const known = values.filter((value) => value !== null)

  return known.length > 0 ? known.reduce((sum, value) => sum + value, 0) / known.length : null
}

/** The values with nothing on either side. A line through them has no length to be seen. */
export function lonely(values: (number | null | undefined)[]): number[] {
  return values.flatMap((value, index) =>
    value != null && values[index - 1] == null && values[index + 1] == null ? [index] : [],
  )
}

/** The part of the time that something was up. */
export function formatShare(share: number): string {
  // Not rounded up to 100, which would hide an outage.
  return `${(Math.floor(share * 1000) / 10).toFixed(share === 1 ? 0 : 1)}%`
}

const DAY = 24 * 60 * 60

/** The label of a moment on an axis whose marks are this many seconds apart, in UTC. */
export function formatTick(seconds: number, step: number): string {
  const text = new Date(seconds * 1000).toISOString()

  return step >= DAY ? text.slice(5, 10) : text.slice(11, 16)
}

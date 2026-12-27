import type { HealthReport } from '~/api/client'

export type HealthState = 'ok' | 'degraded' | 'unreachable'

export interface HealthView {
  state: HealthState
  label: string
  detail: string
}

export function describeHealth(health: HealthReport | null): HealthView {
  if (!health) {
    return { state: 'unreachable', label: 'Unreachable', detail: 'The API does not answer.' }
  }

  if (health.status === 'ok') {
    return { state: 'ok', label: 'Operational', detail: 'Everything is up.' }
  }

  return { state: 'degraded', label: 'Degraded', detail: 'The database does not answer.' }
}

/** The time in UTC, the same text on the server and in every browser. */
export function formatTime(timestamp: string): string {
  const date = new Date(timestamp)

  return Number.isNaN(date.getTime()) ? 'unknown' : `${date.toISOString().slice(11, 19)} UTC`
}

/** The date and time in UTC, also the same text everywhere. */
export function formatDateTime(timestamp: string): string {
  const date = new Date(timestamp)

  return Number.isNaN(date.getTime())
    ? 'unknown'
    : `${date.toISOString().slice(0, 16).replace('T', ' ')} UTC`
}

export function formatLatency(milliseconds: number): string {
  return `${milliseconds < 10 ? Number(milliseconds.toFixed(1)) : Math.round(milliseconds)} ms`
}

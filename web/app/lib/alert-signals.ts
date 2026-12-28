import type { AlertSignalBody } from '~/api/client'

import type { AlertSource } from './alerts'
import { formatIn } from './units'

/** Whether a source is up. That is what a rule without a signal looks at too. */
export const UP = 'up'
export const ASSERTIONS = 'assertion.passed'

const ARK_EVENTS: Record<string, string> = {
  'auth.new_signin': 'New sign-in',
  'auth.new_device': 'New trusted device',
  'action.executed': 'Action carried out',
  'update.available': 'Update available',
  'update.failed': 'Update failed',
}

export const arkEventLabel = (key: string): string =>
  Object.hasOwn(ARK_EVENTS, key) ? ARK_EVENTS[key]! : key

/** What every bookmark has, as nothing says so while none of them is checked. */
const USUAL: Record<string, string> = {
  [UP]: 'Service is up',
  [ASSERTIONS]: 'Answer is as expected',
  latency_ms: 'Response time',
  tls_expires_at: 'Certificate expires',
}

export const usualLabel = (key: string): string => (Object.hasOwn(USUAL, key) ? USUAL[key]! : key)

interface Reading {
  entity: string
  label: string
  value: number
}

/** One signal, from however many sources and entities it comes. */
export interface SignalChoice {
  key: string
  label: string
  unit: string
  kind: AlertSignalBody['kind']
  /** What it can be narrowed down to, without the source as a whole. */
  entities: { entity: string; label: string }[]
  readings: Reading[]
}

/** The signals of some sources, each of them once. */
export function groupSignals(sources: Pick<AlertSource, 'signals'>[]): SignalChoice[] {
  const choices = new Map<string, SignalChoice>()

  for (const { key, label, unit, kind, entity, entity_label, value } of sources.flatMap(
    ({ signals }) => signals,
  )) {
    const choice = choices.get(key) ?? { key, label, unit, kind, entities: [], readings: [] }
    const name = entity_label || entity

    choices.set(key, choice)
    choice.readings.push({ entity, label: name, value })

    if (entity && !choice.entities.some((known) => known.entity === entity)) {
      choice.entities.push({ entity, label: name })
    }
  }

  return [...choices.values()].map((choice) => ({
    ...choice,
    entities: choice.entities.toSorted((a, b) => a.label.localeCompare(b.label, 'en')),
  }))
}

/** Compares a text with a pattern in which * is anything, whatever the case, as the API does. */
export function matchesPattern(pattern: string, text: string): boolean {
  const [first = '', ...parts] = pattern.toLowerCase().split('*')
  const last = parts.pop()
  let rest = text.toLowerCase()

  if (last === undefined) {
    return rest === first
  }

  if (!rest.startsWith(first)) {
    return false
  }

  rest = rest.slice(first.length)

  for (const part of parts) {
    const at = rest.indexOf(part)

    if (at < 0) {
      return false
    }

    rest = rest.slice(at + part.length)
  }

  return rest.endsWith(last)
}

/** The least and the most that a signal is now, for the entities that a pattern is about. */
export function currentOf(
  { readings }: SignalChoice,
  pattern = '',
): { low: number; high: number } | null {
  const wanted = pattern.trim()
  const values = readings
    .filter(
      ({ entity, label }) =>
        wanted === '' || matchesPattern(wanted, entity) || matchesPattern(wanted, label),
    )
    .map(({ value }) => value)

  return values.length > 0 ? { low: Math.min(...values), high: Math.max(...values) } : null
}

const isPercent = (unit: string): boolean => ['%', 'percent'].includes(unit.toLowerCase())

/** A value that was measured, in a few characters. */
export const formatReading = (value: number, unit: string): string => formatIn(unit)(value)

/** A value that someone chose, with all of its digits. */
export function formatExact(value: number, unit: string): string {
  if (isPercent(unit)) {
    return `${value}%`
  }

  return unit ? `${value} ${unit}` : String(value)
}

export function describeCurrent(choice: SignalChoice, pattern: string): string | null {
  const current = currentOf(choice, pattern)

  if (!current) {
    return null
  }

  const low = formatReading(current.low, choice.unit)
  const high = formatReading(current.high, choice.unit)

  return low === high ? `Now ${low}` : `Now from ${low} to ${high}`
}

type Op = 'gt' | 'gte' | 'lt' | 'lte'

/** Whether it is high numbers that are bad. */
export const isRising = (op: Op): boolean => op === 'gt' || op === 'gte'

/** Of these, a little is bad. */
const LEFT = /(^|[^a-z])(remaining|left|free)([^a-z]|$)/i
const COUNTED = /(^|[^a-z])(online|healthy|available)([^a-z]|$)/i

const isScarce = ({ key, label, unit }: SignalChoice): boolean =>
  [key, label].some((text) => LEFT.test(text) || (!isPercent(unit) && COUNTED.test(text)))

/** Two digits are enough for a number that nobody has thought about yet. */
function round(value: number, up: boolean): number {
  const whole = Number.isInteger(value) && Math.abs(value) < 100
  const step = value === 0 || whole ? 1 : 10 ** (Math.floor(Math.log10(Math.abs(value))) - 1)
  const steps = Number((value / step).toFixed(6))

  return Number(((up ? Math.ceil(steps) : Math.floor(steps)) * step).toPrecision(12))
}

/**
 * Where it is over again: a little back from the value at which it fires, so that a number that goes
 * up and down around that one does not fire again and again.
 */
export function clearFor(fire: number, unit: string, op: Op): number {
  const rising = isRising(op)

  if (isPercent(unit) && fire > 0 && fire < 100) {
    return Number(
      (rising
        ? Math.max(fire - 5, fire / 2)
        : Math.min(fire + 10, fire * 2, (fire + 100) / 2)
      ).toPrecision(12),
    )
  }

  const back = Number((fire + (rising ? -1 : 1) * Math.abs(fire) * 0.1).toPrecision(12))

  // Half a device is nothing to count with.
  if (Number.isInteger(fire) && Math.abs(fire) < 100) {
    return rising ? Math.ceil(back) : Math.floor(back)
  }

  return rising ? Math.min(round(back, true), fire) : Math.max(round(back, false), fire)
}

/** What to begin with: what is usual for a percentage, and otherwise about 20 % beyond now. */
export function suggestThreshold(
  choice: SignalChoice,
  pattern = '',
  op: Op = isScarce(choice) ? 'lt' : 'gt',
): { op: Op; fire: number | null; clear: number | null } {
  const rising = isRising(op)
  const found = (fire: number) => ({ op, fire, clear: clearFor(fire, choice.unit, op) })

  if (isPercent(choice.unit)) {
    return found(rising ? 90 : 10)
  }

  const current = currentOf(choice, pattern)

  if (!current) {
    return { op, fire: null, clear: null }
  }

  const value = rising ? current.high : current.low
  const beyond = Number((value + (rising ? 0.2 : -0.2) * Math.abs(value)).toPrecision(12))

  // A count goes by whole steps, of which the next one is beyond a small one.
  if (Number.isInteger(value) && Math.abs(value) < 100) {
    return found(rising ? Math.floor(beyond) : Math.ceil(beyond) || 1)
  }

  return found(round(beyond, rising))
}

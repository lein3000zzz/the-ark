import type { BookmarkBody } from '~/api/client'
import { textOf } from '~/components/form'

export type Assertions = BookmarkBody['probe_assertions']
export type JSONOp = NonNullable<Assertions['json_op']>

export const JSON_OPS: { value: JSONOp; label: string }[] = [
  { value: 'exists', label: 'exists' },
  { value: 'eq', label: '=' },
  { value: 'neq', label: '≠' },
  { value: 'gt', label: '>' },
  { value: 'gte', label: '≥' },
  { value: 'lt', label: '<' },
  { value: 'lte', label: '≤' },
]

export const isJSONOp = (value: string): value is JSONOp =>
  JSON_OPS.some((option) => option.value === value)

/** As many as the API takes. */
const MOST_STATUSES = 20
const LONGEST_LATENCY_MS = 10_000

/** What is wrong with a field of the form. */
export interface Problem {
  field: string
  text: string
}

type Read<T> = { ok: true; value: T } | { ok: false; text: string }

const refused = (text: string) => ({ ok: false, text }) as const

/** Reads statuses such as "200, 401, 403". Without any, there are none to expect. */
export function parseStatuses(text: string): Read<number[]> {
  const words = text.split(/[\s,;]+/).filter(Boolean)
  const wrong = words.find((word) => !/^[2-5]\d\d$/.test(word))

  if (wrong !== undefined) {
    return refused(`${wrong} is not a status from 200 to 599. Write them as in 200, 401, 403.`)
  }

  const statuses = [...new Set(words.map(Number))].toSorted((a, b) => a - b)

  return statuses.length > MOST_STATUSES
    ? refused(
        `These are ${statuses.length} statuses, and at most ${MOST_STATUSES} can be expected.`,
      )
    : { ok: true, value: statuses }
}

function parseLatency(text: string): Read<number | undefined> {
  const trimmed = text.trim()

  if (trimmed === '') {
    return { ok: true, value: undefined }
  }

  const latency = Number(trimmed)

  return /^\d+$/.test(trimmed) && latency >= 1 && latency <= LONGEST_LATENCY_MS
    ? { ok: true, value: latency }
    : refused(`The latency must be a whole number from 1 to ${LONGEST_LATENCY_MS}.`)
}

/**
 * What the form expects of an answer, without what is empty. What does not go together, such as a
 * value without a path, is left for the API to refuse.
 */
export function readAssertions(
  form: FormData,
): { ok: true; assertions: Assertions } | { ok: false; problem: Problem } {
  const statuses = parseStatuses(textOf(form, 'expected_statuses'))

  if (!statuses.ok) {
    return { ok: false, problem: { field: 'expected_statuses', text: statuses.text } }
  }

  const latency = parseLatency(textOf(form, 'max_latency_ms'))

  if (!latency.ok) {
    return { ok: false, problem: { field: 'max_latency_ms', text: latency.text } }
  }

  const assertions: Assertions = {}
  const path = textOf(form, 'json_path').trim()
  const op = textOf(form, 'json_op')

  if (statuses.value.length > 0) assertions.expected_statuses = statuses.value
  if (latency.value !== undefined) assertions.max_latency_ms = latency.value
  // A comparison is always chosen, and means nothing by itself.
  if (path && isJSONOp(op)) assertions.json_op = op
  if (path) assertions.json_path = path

  for (const name of [
    'body_contains',
    'body_not_contains',
    'json_value',
    'header_name',
    'header_contains',
  ] as const) {
    const text = textOf(form, name)
    if (text !== '') assertions[name] = text
  }

  return { ok: true, assertions }
}

export const expectsAnything = (assertions: Assertions | undefined): boolean =>
  Object.values(assertions ?? {}).some((value) =>
    Array.isArray(value) ? value.length > 0 : value !== '',
  )

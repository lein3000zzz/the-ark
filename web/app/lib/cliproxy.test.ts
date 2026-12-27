import { describe, expect, it } from 'vitest'

import {
  cliproxyPayload,
  cliproxySummary,
  filterAccounts,
  groupQuotas,
  isLow,
  type CLIProxyAccount,
  type CLIProxyQuota,
} from './cliproxy'
import { withZero } from './chart'
import { formatAmount, formatIn, formatSince, formatUntil } from './units'

const quota = (provider: string, remaining_pct: number) =>
  ({ provider, remaining_pct }) as CLIProxyQuota

describe('quotas', () => {
  it('are put together by provider, the lowest first', () => {
    const all = [quota('acme', 80), quota('globex', 50), quota('acme', 5)]

    expect(groupQuotas(all)).toEqual([
      ['acme', [quota('acme', 5), quota('acme', 80)]],
      ['globex', [quota('globex', 50)]],
    ])
  })

  it('are low as the API has it', () => {
    expect(isLow(quota('a', 9.99))).toBe(true)
    expect(isLow(quota('a', 10))).toBe(false)
  })
})

const account = (label: string, status: string) =>
  ({ provider: 'acme', label, plan: 'pro', status, message: '' }) as CLIProxyAccount

it('finds accounts by words', () => {
  const all = [account('Ada', 'active'), account('Bob', 'cooldown')]

  expect(filterAccounts(all, '')).toEqual(all)
  expect(filterAccounts(all, 'ACME cool')).toEqual([all[1]])
  expect(filterAccounts(all, 'globex')).toEqual([])
})

it('does not take a snapshot of another shape', () => {
  const summary = { lowest_quotas: [] }
  const usage = { models: [], api_keys: [] }
  const lists = { accounts: [], quotas: [], notes: [] }

  expect(cliproxySummary({ summary: {} })).toBeNull()
  expect(cliproxyPayload(undefined)).toBeNull()
  expect(cliproxyPayload({ summary, usage })).toBeNull()
  expect(cliproxyPayload({ summary, usage: {}, ...lists })).toBeNull()
  expect(cliproxyPayload({ summary, usage, ...lists })).not.toBeNull()
})

describe('units', () => {
  it('writes numbers of any size', () => {
    expect(
      [0, 0.1234, 42.55, 999, 999.9, 1000, 1234, 999_949, 999_950, 5.6e9, -1500, 1e18].map(
        formatAmount,
      ),
    ).toEqual([
      '0',
      '0.123',
      '42.5',
      '999',
      '1k',
      '1k',
      '1.2k',
      '999.9k',
      '1M',
      '5.6G',
      '-1.5k',
      '1000000T',
    ])
  })

  it('writes values in a unit, always with the same function', () => {
    expect(formatIn('%')(12.34)).toBe('12.3%')
    expect([99.97, 99.999, 100, 100.4].map(formatIn('%'))).toEqual([
      '99.97%',
      '99.99%',
      '100%',
      '100%',
    ])
    expect(formatIn('bytes')(2048)).toBe('2 KiB')
    expect(formatIn('bytes')(-2048)).toBe('-2 KiB')
    expect(formatIn('req/s')(1500)).toBe('1.5k req/s')
    expect(formatIn('')(3)).toBe('3')
    expect(formatIn('req/s')).toBe(formatIn('req/s'))
  })

  it('writes how long it is until something, and since', () => {
    const now = Date.parse('2026-01-01T12:00:00Z')

    expect(formatUntil('2026-01-01T14:05:00Z', now)).toBe('in 2 h 5 min')
    expect(formatUntil('2026-01-01T12:00:00Z', now)).toBeNull()
    expect(formatUntil(null, now)).toBeNull()
    expect(formatSince('2026-01-01T11:30:00Z', now)).toBe('for 30 min')
    expect(formatSince('2026-01-01T12:00:09Z', now)).toBe('for 0 s')
    expect(formatSince(null, now)).toBeNull()
  })
})

it('has zero on every axis, and what is below it', () => {
  expect(withZero(5, 10)).toEqual([0, 11])
  expect(withZero(null, null)).toEqual([0, 1])
  expect(withZero(0, 0)).toEqual([0, 1])
  expect(withZero(-10, -5)).toEqual([-11, 0])
  expect(withZero(-10, 10)).toEqual([-11, 11])
})

import { describe, expect, it } from 'vitest'

import {
  appendLogs,
  cliproxyPayload,
  cliproxySummary,
  filterAccounts,
  filterModels,
  formatMetric,
  groupQuotas,
  isLow,
  modelsOf,
  namesAccount,
  quotaUntil,
  sharingFile,
  tabOf,
  whyReadOnly,
  type CLIProxyAccount,
  type CLIProxyMetric,
  type CLIProxyModel,
  type CLIProxyQuota,
  type ModelState,
} from './cliproxy'
import { refreshQuota, resetQuota, setStatus } from './cliproxy-actions'
import { withZero } from './chart'
import { formatAmount, formatIn, formatSince, formatUntil } from './units'

const quota = (account_id: string, remaining_pct: number) =>
  ({ account_id, remaining_pct }) as CLIProxyQuota

const owner = (id: string, provider: string, more: Partial<CLIProxyAccount> = {}) =>
  ({ id, provider, quota_summary: [], supports_quota: false, ...more }) as CLIProxyAccount

const metric = (value: number, more: Partial<CLIProxyMetric>) =>
  formatMetric({ value, unit: '', format: 'number', currency: '', ...more } as CLIProxyMetric)

const model = (id: string, more: Partial<CLIProxyModel>) =>
  ({
    id,
    display_name: '',
    owned_by: '',
    providers: ['acme'],
    accounts: [],
    available_count: 0,
    excluded_by: [],
    cooling_down: [],
    ...more,
  }) as unknown as CLIProxyModel

const tabAt = (query: string) => tabOf(new URLSearchParams(query))

const namesOf = (auth_index: string, file_name: string) =>
  namesAccount({ auth_index, file_name } as CLIProxyAccount)

const logs = (lines: string[], next_cursor: string, more = {}) => ({
  logging_to_file: true,
  lines,
  next_cursor,
  cursor_reset: false,
  ...more,
})

describe('quotas', () => {
  it('are put together by provider and account, the lowest first', () => {
    const accounts = [
      owner('a', 'acme'),
      owner('b', 'acme', { supports_quota: true }),
      owner('c', 'globex'),
      owner('d', 'globex'),
      owner('e', 'globex', { status: 'disabled' }),
    ]
    const all = [quota('a', 80), quota('c', 50), quota('a', 5), quota('e', 1)]

    expect(groupQuotas(accounts, all)).toEqual([
      [
        'acme',
        [
          { account: accounts[0], windows: [quota('a', 5), quota('a', 80)] },
          { account: accounts[1], windows: [] },
        ],
      ],
      ['globex', [{ account: accounts[2], windows: [quota('c', 50)] }]],
    ])
  })

  it('end by the clock of the provider', () => {
    const now = Date.parse('2026-01-01T12:00:00Z')
    const window = { resets_at: '2026-01-01T12:30:00Z', server_time_offset_ms: 600_000 }

    expect(quotaUntil(window as CLIProxyQuota, now)).toBe('in 20 min')
  })

  it('have balances with their currency or unit', () => {
    expect(metric(1234.567, { format: 'currency', currency: 'USD' })).toBe('$1,234.57')
    expect(metric(5, { format: 'currency', currency: '?' })).toBe('5 ?')
    expect(metric(1234.567, { unit: 'credits' })).toBe('1,234.57 credits')
    expect(metric(12, { unit: '%' })).toBe('12%')
    expect(metric(0, {})).toBe('0')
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
  // As from before there were models and settings in it.
  expect(cliproxyPayload({ summary, usage, ...lists })).toBeNull()

  const news = { models: [], plugins: [], switches: {}, capabilities: {} }

  expect(cliproxyPayload({ summary, usage, ...lists, ...news })).not.toBeNull()
  expect(cliproxyPayload({ summary, usage, ...lists, ...news, switches: [] })).toBeNull()
})

describe('models', () => {
  const all = [
    model('big-1', {
      available_count: 1,
      accounts: ['a'],
      cooling_down: [{ account_id: 'b', reason: '', retry_at: null }],
    }),
    model('small-1', { providers: ['globex'], excluded_by: ['a'], display_name: 'Tiny' }),
  ]
  const find = (query: string, provider = '', state: ModelState = 'all') =>
    filterModels(all, { query, provider, state }).map(({ id }) => id)

  it('are found by words, provider and state', () => {
    expect(find('')).toEqual(['big-1', 'small-1'])
    expect(find('TINY glob')).toEqual(['small-1'])
    expect(find('', 'acme')).toEqual(['big-1'])
    expect(find('', '', 'available')).toEqual(['big-1'])
    expect(find('', '', 'cooling')).toEqual(['big-1'])
    expect(find('', '', 'excluded')).toEqual(['small-1'])
    expect(find('1', 'globex', 'available')).toEqual([])
  })

  it('belong to accounts', () => {
    expect(modelsOf(all, 'a')).toEqual([all[0]])
  })
})

it('opens the tab that an address is about', () => {
  expect(tabAt('')).toBe('quotas')
  expect(tabAt('tab=models&q=x')).toBe('models')
  expect(tabAt('tab=nonsense')).toBe('quotas')
  expect(tabAt('account=a')).toBe('accounts')
  expect(tabAt('model=big-1')).toBe('quotas')
})

it('says why nothing can be changed', () => {
  const config = { allow_management_actions: true }

  expect(whyReadOnly({ enabled: true, config })).toBeNull()
  expect(whyReadOnly({ enabled: false, config })).toContain('paused')
  expect(whyReadOnly({ enabled: true, config: {} })).toContain('off')
})

it('names an account only by what the proxy knows it by', () => {
  expect(namesOf('a1', 'a.json')).toEqual({ auth_index: 'a1' })
  expect(namesOf('', 'a.json')).toEqual({ name: 'a.json' })
  expect(namesOf('', 'a-[hidden].json')).toBeNull()
  expect(namesOf('', '')).toBeNull()
})

it('goes on with a log where it ended', () => {
  const before = logs(['a'], 'one')

  expect(appendLogs(null, before)).toEqual(before)
  expect(appendLogs(before, logs(['b'], 'two'))).toEqual(logs(['a', 'b'], 'two'))
  expect(appendLogs(before, logs([], ''))).toEqual(logs(['a'], 'one'))
  expect(appendLogs(before, logs(['z'], 'two', { cursor_reset: true })).lines).toEqual(['z'])
  expect(appendLogs(logs(['a'], ''), logs(['z'], '')).lines).toEqual(['z'])
})

it('asks before it does what cannot be taken back', () => {
  const ada = { auth_index: 'a1', file_name: 'a.json', label: 'Ada' } as CLIProxyAccount

  expect(refreshQuota().body).toEqual({ action: 'refresh_quota' })
  expect(refreshQuota(ada).question).toBeUndefined()
  expect(resetQuota(ada).body).toEqual({ action: 'reset_quota', auth_index: 'a1' })
  expect(resetQuota(ada, { id: 'one', name: 'One' }).body).toHaveProperty('plugin_id', 'one')
  expect(resetQuota(ada).question?.danger).toBe(true)
  expect(setStatus(ada, true).question?.danger).toBe(true)
  expect(setStatus(ada, true).body).toHaveProperty('disabled', true)
  expect(setStatus(ada, false).question).toBeUndefined()
  expect(setStatus({ ...ada, runtime_only: true }, true).question?.text).toContain('no longer')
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

it('says which accounts are turned off together', () => {
  const one = { id: '1', auth_index: '1', file_name: 'x.json', label: 'Ada' } as CLIProxyAccount
  const two = { ...one, id: '2', label: 'Bob' }
  const all = [one, two, { ...one, id: '3', file_name: 'y.json' }]

  expect(sharingFile(all, one)).toEqual([two])
  expect(sharingFile([{ ...one, id: '4', file_name: '' }], { ...one, file_name: '' })).toEqual([])
  expect(setStatus(one, true, [two]).question?.text).toContain('Bob')
  expect(setStatus(one, false, [two]).question?.text).toContain('on together')
  expect(resetQuota(one, { id: 'one', name: '' }).label).toBe('Reset quota')
  expect(resetQuota(one, { id: 'one', name: '' }).body).toHaveProperty('plugin_id', 'one')
})

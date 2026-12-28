import { describe, expect, it } from 'vitest'

import { CLIProxyOverview } from '~/components/widgets/cliproxy-overview'
import type { CLIProxyPayload } from '~/lib/cliproxy'
import { connectorOf, renderPage, snapshotOf } from '~/lib/render.fixture'

import { CLIPROXY_FORM } from './cliproxy-form'
import { Proxy } from './proxy'

const connector = connectorOf({ kind: 'cliproxy', name: 'Lab' })

const account = {
  id: 'a1',
  auth_index: 'a1',
  file_name: 'ada.json',
  runtime_only: false,
  provider: 'acme',
  label: 'ada@example.com',
  plan: 'pro',
  status: 'cooldown' as const,
  message: '<i>limit</i> reached',
  retry_at: '2026-01-02T03:34:05Z',
  model_cooldowns: [{ model: 'big-1', reason: 'quota', retry_at: '2026-01-02T03:14:05Z' }],
  requests: 2000,
  failed: 100,
  updated_at: '2026-01-02T01:00:00Z',
  tier: 'Tier 3',
  tier_id: 't-3',
  priority: 5,
  weight: null,
  recent_requests: [
    { success: 0, failed: 0 },
    { success: 30, failed: 2 },
  ],
  supports_quota: true,
  quota_summary: [
    {
      key: 'balance',
      label: 'Balance',
      value: 1234.5,
      unit: '',
      format: 'currency' as const,
      currency: 'EUR',
      plugin: 'quota-one',
    },
  ],
  quota_observed_at: '2026-01-02T03:00:00Z',
  models_count: 2,
  excluded_models: ['*-preview'],
}

const quota = {
  account_id: 'a1',
  provider: 'acme',
  account: 'ada@example.com',
  group: '',
  window: '5h',
  description: 'Rolling window',
  plugin: 'quota-one',
  remaining_pct: 4.5,
  resets_at: '2026-01-02T05:14:05Z',
  observed_at: null,
  // Where the provider is, it is ten minutes later.
  server_time_offset_ms: 600_000,
  renewed: false,
  disabled: false,
}

const payload: CLIProxyPayload = {
  summary: {
    version: '6.9.49',
    latest_version: '6.9.50',
    update_available: true,
    models_total: 2,
    in_flight: 3,
    accounts_total: 2,
    accounts_healthy: 1,
    accounts_cooldown: 1,
    accounts_error: 0,
    accounts_disabled: 0,
    requests_total: 2500,
    requests_failed: 100,
    error_rate_pct: 4,
    tokens_total: 1_234_567,
    recent_error_rate_pct: 12,
    lowest_quotas: [
      {
        provider: 'acme',
        key: 'quota.acme.remaining_pct',
        account: 'ada@example.com',
        window: '5h',
        remaining_pct: 4.5,
        resets_at: null,
      },
    ],
  },
  in_flight: { total: 3, oldest_started_at: '2026-01-02T03:02:05Z', by_provider: { acme: 3 } },
  accounts: [account, { ...account, id: 'a2', label: 'Bob', status: 'active', message: '' }],
  quotas: [quota, { ...quota, group: 'Small models', remaining_pct: 80, disabled: true }],
  usage: {
    requests_total: 2500,
    requests_failed: 100,
    error_rate_pct: 4,
    tokens_total: 1_234_567,
    tokens_input: 1_000_000,
    tokens_output: 234_567,
    tokens_cached: 0,
    tokens_reasoning: 0,
    recent: { requests: 50, failed: 6, error_rate_pct: 12 },
    models: [
      {
        model: 'big-1',
        requests: 2500,
        failed: 100,
        error_rate_pct: 4,
        tokens_total: 1_234_567,
        tokens_input: 1_000_000,
        tokens_output: 234_567,
        tokens_cached: 0,
      },
    ],
    api_keys: [
      {
        name: 'home…',
        kind: 'client',
        provider: '',
        host: '',
        requests: 2500,
        failed: 100,
        error_rate_pct: 4,
        tokens_total: 1_234_567,
      },
      {
        name: 'abc…',
        kind: 'provider',
        provider: 'globex',
        host: 'api.globex.example',
        requests: 1,
        failed: 0,
        error_rate_pct: 0,
        tokens_total: null,
      },
    ],
  },
  models: [
    {
      id: 'big-1',
      display_name: 'Big One',
      owned_by: 'acme labs',
      providers: ['acme'],
      accounts: ['a1', 'a2'],
      accounts_total: 2,
      available_count: 1,
      excluded_by: [],
      cooling_down: [{ account_id: 'a1', reason: 'quota', retry_at: '2026-01-02T03:14:05Z' }],
    },
    {
      id: 'old-1',
      display_name: '',
      owned_by: '',
      providers: ['globex'],
      accounts: [],
      accounts_total: 0,
      available_count: 0,
      excluded_by: ['a2'],
      cooling_down: [],
    },
  ],
  plugins: [
    {
      id: 'quota-one',
      name: 'Quota One',
      version: '1.2.0',
      enabled: true,
      effective_enabled: true,
      priority: 10,
      supports_oauth: true,
      supports_quota: true,
      quota_provider: 'acme',
    },
  ],
  switches: {
    switch_project: true,
    switch_preview_model: false,
    debug: false,
    request_log: false,
    logging_to_file: true,
    usage_statistics_enabled: null,
  },
  capabilities: { allow_management_actions: false },
  notes: [],
}

const page = (more: Partial<CLIProxyPayload> = {}, address?: string, one = connector) =>
  renderPage(<Proxy connector={one} snapshot={snapshotOf({ ...payload, ...more })} />, address)

/** The page of a proxy that may be changed. */
const openPage = (address?: string) =>
  page({}, address, { ...connector, config: { allow_management_actions: true } })

describe('Proxy', () => {
  it('shows the numbers, the quotas and the accounts', () => {
    const html = page()

    expect(html).toContain('Reachable')
    expect(html).toContain('CLIProxyAPI 6.9.49')
    expect(html).toContain('the oldest for 2 min')
    expect(html).toContain('2.5k')
    expect(html).toContain('1.2M')
    expect(html).toContain('4.5% left')
    expect(html).toContain('resets in 2 h 0 min')
    expect(html).toContain('aria-label="ada@example.com 5h"')
    expect(html).toContain('Rolling window')
    expect(html).toContain('€1,234.50')
    expect(html).toContain('Tier 3')
    expect(html).toContain('Quota One')
    expect(html).toContain('Almost used up')
    expect(html).toContain('1 window of disabled accounts left out')
    expect(html).not.toContain('Small models')
    expect(html).toContain('Cooling down, again in 30 min')
    expect(html).toContain('Update to 6.9.50 available')
    expect(html).toContain('The proxy, at globex, api.globex.example')
    expect(html).toContain('<option value="quota.acme.remaining_pct">')
  })

  it('has a tab for the accounts and the plugins', () => {
    const html = page({}, '/?tab=accounts')

    expect(html).toContain('Cooling down')
    expect(html).toContain('&lt;i&gt;limit&lt;/i&gt; reached')
    expect(html).toContain('Tried again in 30 min')
    expect(html).toContain('big-1: quota, again in 10 min')
    expect(html).toContain('Priority 5')
    expect(html).toContain('32 requests in the last hour, 2 failed')
    expect(html).toContain('Quota: acme')
    expect(html).toContain('1.2.0')
    expect(html).toContain('Read-only')
    expect(html).not.toContain('Disable')
    expect(html).not.toContain('Verify')
  })

  it('has a tab for the models, which a link can search in', () => {
    const html = page({}, '/?tab=models&q=OLD')

    expect(html).toContain('value="OLD"')
    expect(html).toContain('1 of 2')
    expect(html).toContain('Excluded by 1')
    expect(html).not.toContain('Big One')
    expect(page({}, '/?tab=models')).toContain('1 of 2 accounts')
    expect(page({}, '/?tab=models')).toContain('ada@example.com: quota, again in 10 min')
    expect(page({}, '/?tab=models')).toContain('Refresh models')
  })

  it('has a tab for the settings and the logs', () => {
    const html = page({}, '/?tab=logs')

    expect(html).toContain('Not known')
    expect(html).toContain('aria-label="Reading the log"')
    expect(html).not.toContain('role="switch"')
    expect(openPage('/?tab=logs').match(/role="switch"/g)).toHaveLength(5)
    expect(openPage('/?tab=logs').match(/checked=""/g)).toHaveLength(2)
  })

  it('offers what is allowed, and reading again always', () => {
    const locked = page()
    const open = openPage()

    expect(locked).toContain('Refresh quotas')
    expect(locked).toContain('aria-label="Refresh: ada@example.com"')
    expect(locked).toContain('Management actions are turned off for this connector.')
    expect(locked).not.toContain('Reset')

    expect(open).toContain('aria-label="Reset cooldown: ada@example.com"')
    expect(open).toContain('aria-label="Reset quota: ada@example.com"')
    expect(open).not.toContain('Read-only')

    const accounts = openPage('/?tab=accounts')

    expect(accounts).toContain('aria-label="Verify: Bob"')
    expect(accounts).toContain('aria-label="Disable: Bob"')
    expect(accounts).toContain('Renew tokens')
  })

  it('does not write zero for what a version does not say', () => {
    const { summary, usage } = payload
    const html = page({
      in_flight: null,
      summary: { ...summary, in_flight: null, tokens_total: null },
      usage: { ...usage, tokens_total: null, tokens_input: null, models: [] },
    })

    expect(html).toContain('counts neither models nor tokens')
    expect(html).not.toContain('value="tokens_total"')
    expect(html).not.toContain('value="in_flight"')
    expect(html).toContain('–')
  })

  it('marks what a link leads to', () => {
    expect(page({}, '/?account=a2')).toMatch(/aria-current="true"[^]*Bob/)
    expect(page({}, '/?model=big-1').match(/aria-current/g)).toHaveLength(1)
    expect(page()).not.toContain('aria-current')
  })

  it('says so when there is nothing', () => {
    expect(page({ quotas: [], accounts: [] })).toContain('No quota is known')
    expect(page({ quotas: [], accounts: [{ ...account, quota_summary: [] }] })).toContain(
      'Its provider has said nothing about it yet.',
    )
    expect(renderPage(<Proxy connector={connector} snapshot={snapshotOf({})} />)).toContain(
      'nothing to show yet',
    )
  })
})

it('has a form that never shows the key', () => {
  const data = new FormData()

  data.set('base_url', ' http://proxy:8317 ')
  data.set('management_key', ' k ')
  data.set('tls_skip_verify', 'on')

  expect(CLIPROXY_FORM.read(data)).toEqual({
    config: {
      base_url: 'http://proxy:8317',
      tls_skip_verify: true,
      allow_management_actions: false,
    },
    secret: { management_key: 'k' },
  })

  data.set('allow_management_actions', 'on')
  expect(CLIPROXY_FORM.read(data).config).toHaveProperty('allow_management_actions', true)
  expect(renderPage(CLIPROXY_FORM.fields(connector))).toMatch(/Allow management actions/)
  expect(renderPage(CLIPROXY_FORM.fields(connector))).not.toContain('checked')
  expect(renderPage(CLIPROXY_FORM.fields(connector))).toMatch(
    /name="management_key"(?![^>]*required)/,
  )
})

it('has a widget with the lowest quotas', () => {
  const html = renderPage(
    <CLIProxyOverview
      connectors={[connector]}
      summaries={{ c1: snapshotOf({ summary: payload.summary }) }}
    />,
  )

  expect(html).toContain('href="/cliproxy?connector=c1"')
  expect(html).toContain('4.5% left')
  expect(html).toContain('lein-bar')
  expect(html).toContain('1 / 2')
  expect(html).toContain('12%')
})

const widget = (config?: Record<string, unknown>, more: Partial<CLIProxyPayload> = {}) =>
  renderPage(
    <CLIProxyOverview
      connectors={[connector]}
      summaries={{ c1: snapshotOf({ ...payload, ...more }) }}
      config={config}
    />,
  )

describe('the widget', () => {
  it('has nothing new on it without a config, and little when it is compact', () => {
    expect(widget({})).toBe(widget())
    expect(widget()).not.toMatch(/ada@example|€|big-1|<h3|Models/)

    const compact = widget({ density: 'compact' })

    expect(compact).toContain('4.5% left')
    expect(compact).not.toContain('In flight')
  })

  it('has every quota, balance, account and model when it is detailed', () => {
    const more = { ...quota, account_id: 'a2', account: 'Bob', group: 'Large', remaining_pct: 70 }
    const html = widget({ density: 'detailed' }, { quotas: [more, ...payload.quotas] })

    expect(html).toMatch(/4\.5% left[^]*Large · 5h[^]*70% left/)
    expect(html).toContain('acme · Bob')
    expect(html).toContain('resets in 2 h 0 min')
    expect(html).toContain('Rolling window')
    // The window of an account that is off.
    expect(html).not.toContain('Small models')
    expect(html).toContain('€1,234.50')
    expect(html).toContain('aria-label="In flight by provider"')
    expect(html).toMatch(/Models<\/dt><dd[^>]*>2</)
    expect(html).toContain('1 of 2 available')
    expect(html).toContain('big-1 · 1 of 2 accounts · again in 10 min')
    expect(html).toContain('Cooling down')
    expect(html).toContain('Tried again in 30 min · 1 model cooling down')
    expect(html).toContain('acme · pro · Tier 3')
    expect(html).toContain('32 requests in the last hour, 2 failed')
  })

  it('lists the accounts with a problem first, up to a number', () => {
    const accounts = Array.from({ length: 12 }, (_, index) => ({
      ...account,
      id: `a${index}`,
      label: `user-${index}`,
      requests: index,
      status: index === 0 ? ('error' as const) : ('active' as const),
    }))
    const summary = { ...payload.summary, accounts_total: 40 }
    const html = widget({ show_accounts: true }, { accounts, summary })

    expect(html).toMatch(/user-0[^]*user-11[^]*user-8/)
    expect(html).not.toContain('user-7')
    expect(html).toContain('>35 more</a>')
    expect(html).toContain('href="/cliproxy?connector=c1&amp;tab=accounts"')
    expect(widget({ show_accounts: true, max_items: 20 }, { accounts, summary })).toContain(
      '>28 more</a>',
    )
  })

  it('goes by the lowest quotas until the others are there', () => {
    const html = widget({ density: 'detailed' }, { quotas: undefined, accounts: undefined })

    expect(html).toContain('4.5% left')
    expect(html).not.toContain('Rolling window')
  })

  it('does not make up how many models there are', () => {
    const summary = { ...payload.summary, models_total: null }

    expect(widget({ show_models: true }, { summary })).toContain('big-1')
    expect(widget({ show_models: true }, { summary })).not.toContain('available')
    expect(widget({ show_models: true }, { summary, models: [] })).toContain('is not known')
  })

  it('says when there is nothing', () => {
    const none = { quotas: [], accounts: [], models: [] }
    const html = widget({ density: 'detailed' }, none)

    expect(html).toContain('No quota is known.')
    expect(html).toContain('No provider says')
    expect(html).toContain('None is cooling down.')
    expect(html).toContain('no accounts that someone signed in to')
  })
})

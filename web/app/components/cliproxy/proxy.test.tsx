import { describe, expect, it } from 'vitest'

import { CLIProxyOverview } from '~/components/widgets/cliproxy-overview'
import type { CLIProxyPayload } from '~/lib/cliproxy'
import { connectorOf, renderPage, snapshotOf } from '~/lib/render.fixture'

import { CLIPROXY_FORM } from './cliproxy-form'
import { Proxy } from './proxy'

const connector = connectorOf({ kind: 'cliproxy', name: 'Lab' })

const account = {
  id: 'a1',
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
}

const quota = {
  account_id: 'a1',
  provider: 'acme',
  account: 'ada@example.com',
  group: '',
  window: '5h',
  remaining_pct: 4.5,
  resets_at: '2026-01-02T05:04:05Z',
  observed_at: null,
  renewed: false,
  disabled: false,
}

const payload: CLIProxyPayload = {
  summary: {
    version: '6.9.49',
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
  notes: [],
}

const page = (more: Partial<CLIProxyPayload> = {}, address?: string) =>
  renderPage(
    <Proxy connector={connector} snapshot={snapshotOf({ ...payload, ...more })} />,
    address,
  )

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
    expect(html).toContain('Almost used up')
    expect(html).toContain('1 window of disabled accounts left out')
    expect(html).not.toContain('Small models')
    expect(html).toContain('Cooling down')
    expect(html).toContain('&lt;i&gt;limit&lt;/i&gt; reached')
    expect(html).toContain('Tried again in 30 min')
    expect(html).toContain('big-1: quota, again in 10 min')
    expect(html).toContain('The proxy, at globex, api.globex.example')
    expect(html).toContain('<option value="quota.acme.remaining_pct">')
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
    expect(page({ quotas: [] })).toContain('No quota is known')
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
    config: { base_url: 'http://proxy:8317', tls_skip_verify: true },
    secret: { management_key: 'k' },
  })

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

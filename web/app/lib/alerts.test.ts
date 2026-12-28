import { describe, expect, it } from 'vitest'

import type { ApiClient, BookmarkBody } from '~/api/client'

import { alertsData, incidentOf, NOW, ruleOf } from './alert-rules.fixture'
import {
  addOlder,
  ALERTS_PARTS,
  alertSources,
  fetchAlertsPage,
  HISTORY_PAGE,
  olderQuery,
  refreshHistory,
  ruleState,
  settingsOfRule,
  staleAlertsParts,
} from './alerts'
import { connectorOf } from './render.fixture'

/** Incidents of which the first is the newest, a minute apart. */
const past = (from: number, to: number) =>
  Array.from({ length: to - from }, (_, index) =>
    incidentOf({
      id: `i${from + index}`,
      status: 'resolved',
      started_at: new Date(NOW - (from + index) * 60_000).toISOString(),
    }),
  )
const ids = (incidents: { id: string }[]) => incidents.map(({ id }) => id)

describe('the history', () => {
  it('has more when a page is full', () => {
    expect(refreshHistory(null, past(0, 3), 3)).toMatchObject({ more: true, failed: false })
    expect(refreshHistory(null, past(0, 2), 3)).toMatchObject({ more: false })
    expect(refreshHistory(null, [], 3)).toEqual({ incidents: [], more: false, failed: false })
  })

  it('keeps what is older than the page when the newest are loaded again', () => {
    const known = { incidents: past(1, 6), more: false, failed: true }
    const next = refreshHistory(known, past(0, 3), 3)

    expect(ids(next.incidents)).toEqual(['i0', 'i1', 'i2', 'i3', 'i4', 'i5'])
    expect(next).toMatchObject({ more: false, failed: false })
  })

  it('drops what is not there any more', () => {
    const known = { incidents: past(0, 3), more: true, failed: false }

    expect(ids(refreshHistory(known, past(1, 2), 3).incidents)).toEqual(['i1'])
  })

  it('goes on without a gap after several that began at once', () => {
    const at = '2026-01-02T03:04:05.123456Z'
    const known = {
      incidents: [
        incidentOf({ id: 'a', started_at: '2026-01-02T03:05:00Z' }),
        incidentOf({ id: 'b', started_at: at }),
        incidentOf({ id: 'c', started_at: at }),
      ],
      more: true,
      failed: false,
    }
    const query = olderQuery(known)

    expect(query).toEqual({ before: '2026-01-02T03:04:05.124Z', limit: HISTORY_PAGE + 2 })

    const page = [
      incidentOf({ id: 'b', started_at: at }),
      incidentOf({ id: 'c', started_at: at }),
      incidentOf({ id: 'd', started_at: at }),
    ]
    const next = addOlder(known, page, query.limit)

    expect(ids(next.incidents)).toEqual(['a', 'b', 'c', 'd'])
    expect(next.more).toBe(false)
  })
})

describe('fetchAlertsPage', () => {
  it('has null for what could not be loaded, and the rest', async () => {
    const client = {
      GET: async (path: string) =>
        path.endsWith('/rules')
          ? { data: { rules: [ruleOf()] }, response: new Response() }
          : { error: {}, response: new Response(null, { status: 503 }) },
    } as unknown as ApiClient
    const { rules, ...others } = await fetchAlertsPage(client)

    expect(rules).toHaveLength(1)
    expect(Object.keys(others)).toHaveLength(ALERTS_PARTS.length - 1)
    expect(Object.values(others).every((part) => part === null)).toBe(true)
  })
})

describe('staleAlertsParts', () => {
  it('loads what an event is about', () => {
    expect(staleAlertsParts({ name: 'resync', data: {} })).toEqual(ALERTS_PARTS)
    expect(staleAlertsParts({ name: 'alert.changed', data: {} })).toEqual(
      expect.arrayContaining(['firing', 'history', 'rules', 'channels', 'mutes', 'settings']),
    )
    expect(staleAlertsParts({ name: 'alert.changed', data: {} })).not.toContain('signals')
    expect(
      staleAlertsParts({ name: 'connector.changed', data: { action: 'deleted', id: 'c1' } }),
    ).toEqual(['connectors', 'signals', 'rules'])
  })
})

describe('alertSources', () => {
  it('has what is paused too, once each', () => {
    const found = alertSources(
      alertsData({
        connectors: [connectorOf(), connectorOf({ id: 'c9', name: 'Attic', enabled: false })],
        bookmarks: [{ id: 'b9', title: 'Wiki' } as BookmarkBody],
      }),
    )

    expect(found.map(({ source_name, watched }) => [source_name, watched])).toEqual([
      ['Blog', true],
      ['Wiki', false],
      ['Attic', false],
      ['Home', true],
      ['Proxy', true],
    ])
  })
})

const mutedRule = (at: string) => ruleOf({ firing: 1, muted_until: at })

describe('ruleState', () => {
  it('says the one thing that matters most', () => {
    expect(ruleState(ruleOf({ enabled: false, firing: 1 }), NOW)).toBe('off')
    expect(ruleState(mutedRule('2026-01-02T13:00:00Z'), NOW)).toBe('muted')
    // It is over.
    expect(ruleState(mutedRule('2026-01-02T11:00:00Z'), NOW)).toBe('firing')
    expect(ruleState(ruleOf({ mute_until_recovered: true }), NOW)).toBe('muted')
    expect(ruleState(ruleOf({ firing: 1, pending: 2 }), NOW)).toBe('firing')
    expect(ruleState(ruleOf({ pending: 2 }), NOW)).toBe('pending')
    expect(ruleState(ruleOf(), NOW)).toBe('ok')
  })
})

describe('settingsOfRule', () => {
  it('leaves out what the API leaves empty, and nothing else', () => {
    expect(settingsOfRule(ruleOf({ channel_ids: ['ch1'], entity_pattern: 'pve-*' }))).toEqual({
      name: 'Memory is short',
      enabled: true,
      severity: 'warning',
      rule_type: 'threshold',
      target_scope: 'all_kind',
      source_kind: 'connector',
      connector_kind: 'proxmox',
      signal_key: 'node.mem_pct',
      entity_pattern: 'pve-*',
      config: { op: 'gt', fire_value: 90, clear_value: 85 },
      channel_ids: ['ch1'],
    })
  })
})

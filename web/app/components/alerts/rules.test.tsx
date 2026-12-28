import { describe, expect, it } from 'vitest'

import type { AlertPreview, AlertReading, AlertRuleBody } from '~/api/client'
import {
  alertsData,
  ARK_EVENTS,
  channelOf,
  names,
  NOW,
  ruleOf,
  starterOf,
} from '~/lib/alert-rules.fixture'
import type { AlertPrefill } from '~/lib/alert-link'
import type { AlertsData } from '~/lib/alerts'
import { renderPage } from '~/lib/render.fixture'

import { RuleEditor } from './rule-dialog'
import { PreviewResult } from './rule-preview'
import { TestResult } from './rule-test'
import { channelNames, RulesTab } from './rules'

const render = (more: Partial<AlertsData> = {}) =>
  renderPage(
    <RulesTab
      data={alertsData(more)}
      names={names()}
      now={NOW}
      onReload={() => {}}
      onNew={() => {}}
      onEdit={() => {}}
    />,
  )

describe('the starter pack', () => {
  const quota = starterOf({
    key: 'cliproxy_quota_low',
    name: 'Proxy quota is low',
    source_kind: 'connector',
    connector_kind: 'cliproxy',
    enabled: true,
  })

  it('has a switch for each, as it is', () => {
    const html = render({ rules: [], pack: [starterOf(), quota] })

    expect(html.match(/role="switch"/g)).toHaveLength(2)
    expect(html.match(/checked=""/g)).toHaveLength(1)
    expect(html).toContain('A bookmarked service does not answer.')
  })

  it('marks what waits for a connector, and still has it', () => {
    const html = render({ rules: [], pack: [quota], connectors: [] })

    expect(html).toContain('Waiting for cliproxy')
    expect(html).toContain('aria-label="Proxy quota is low"')
    expect(render({ pack: [quota], connectors: null })).not.toContain('Waiting for')
  })
})

describe('the rules', () => {
  it('are said in words, with what can be done', () => {
    const html = render({ rules: [ruleOf({ firing: 2 })] })

    expect(html).toContain('Every Proxmox connector: Memory of the node above 90%, over below 85%')
    expect(html).toContain('Every channel')
    expect(html).toMatch(/Firing 2/)

    for (const label of ['Edit', 'Test', 'Delete']) {
      expect(html).toContain(`aria-label="${label} Memory is short"`)
    }

    expect(html).toContain('aria-label="Mute Memory is short for 1 hour"')
  })

  it('can be unmuted', () => {
    const html = render({ rules: [ruleOf({ firing: 1, muted_until: '2026-01-02T13:00:00Z' })] })

    expect(html).toContain('aria-label="Unmute Memory is short"')
    expect(html).toContain('until 2026-01-02 13:00 UTC')
    expect(html).toContain('1 firing')
  })

  it('say that there are none, or that nobody knows', () => {
    expect(render({ rules: [] })).toContain('There are no rules yet')
    expect(render({ rules: null })).toContain('The rules could not be loaded')
  })

  it('name their channels', () => {
    expect(channelNames([], [channelOf()])).toBe('Every channel')
    expect(channelNames(['ch1', 'x'], [channelOf()])).toBe('My phone, Gone')
    expect(channelNames(['ch1'], null)).toBe('1 chosen')
  })
})

const form = (
  rule: Partial<AlertRuleBody> | null,
  prefill: AlertPrefill | null = null,
  channels = [channelOf(), channelOf({ id: 'ch2', name: 'Mail', enabled: false })],
) =>
  renderPage(
    <RuleEditor
      rule={rule && ruleOf(rule)}
      prefill={prefill}
      names={names()}
      arkEvents={ARK_EVENTS}
      known
      channels={channels}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  )

const chosen = (html: string) =>
  [...html.matchAll(/<option[^>]*selected=""[^>]*>([^<]*)</g)].map(([, label]) => label)

describe('the form of a rule', () => {
  it('begins with a name that says what it is about', () => {
    const html = form(null)

    expect(chosen(html)).toEqual([
      'Every bookmark',
      'The service',
      'It is down',
      'Down',
      'Critical',
      '2 min',
      '4 h, while it lasts',
    ])
    expect(html).toContain('value="Any bookmark is down"')
    expect(html).toContain('it goes to every channel that is on')
    expect(html).toContain('Mail<span class="text-muted-foreground"> (off)</span>')
  })

  it('is filled in with what someone came for', () => {
    const html = form(null, {
      source_kind: 'connector',
      source_id: 'c1',
      signal: 'node.mem_pct',
      entity: 'pve-2',
    })

    expect(chosen(html)).toEqual([
      'One bookmark or connector',
      'Proxmox: Home',
      'Memory of the node (%)',
      'pve-2',
      'above',
      'Warning',
      '2 min',
      'Never',
    ])
    expect(html).toContain('Now 71.5%')
    expect(html).toContain('value="90"')
    expect(html).toContain('value="85"')
    expect(html).toContain('value="pve-2: Memory of the node above 90%"')
  })

  it('shows a stored rule as it is, also what is none of the usual choices', () => {
    const html = form({
      entity_pattern: 'pve-*',
      config: { op: 'gt', fire_value: 70, hold_seconds: 90, renotify_hours: 3, min_samples: 5 },
      channel_ids: ['ch1'],
    })

    expect(chosen(html)).toEqual([
      'Every Proxmox connector',
      'Memory of the node (%)',
      'Those with a name like…',
      'above',
      'Warning',
      '90 s',
      '3 h, while it lasts',
    ])
    expect(html).toContain('value="pve-*"')
    expect(html).toContain('value="Memory is short"')
    expect(html).toContain('value="5"')
    expect(html).toContain('It goes to the chosen ones alone.')
  })

  it('keeps a source and a signal that are not there', () => {
    const html = form({
      target_scope: 'single',
      connector_kind: '',
      source_id: 'gone',
      signal_key: 'gone.pct',
    })

    expect(chosen(html)).toEqual(
      expect.arrayContaining(['As before', 'gone.pct (not measured now)']),
    )
  })

  it('has neither a hold time nor a preview for what happens to The Ark', () => {
    const html = form({
      rule_type: 'ark_event',
      source_kind: 'ark',
      target_scope: 'single',
      connector_kind: '',
      signal_key: 'auth.new_signin',
      config: {},
    })

    expect(chosen(html)).toEqual(['The Ark itself', 'New sign-in', 'Warning'])
    expect(html).toContain('There is no preview')
    expect(html).not.toContain('Preview last 7 days')
  })

  it('says that there is nowhere to send it yet', () => {
    expect(form(null, null, [])).toContain('There are no channels yet')
  })
})

describe('the preview', () => {
  const preview: AlertPreview = {
    fire_count: 1,
    evaluated_snapshots: 1234,
    sources: 2,
    since: '2025-12-26T12:00:00Z',
    truncated: false,
    sample_events: [
      { at: '2026-01-01T10:05:00Z', event: 'resolve', source: 'Home', title: 'pve-2 is back' },
      { at: '2026-01-01T10:00:00Z', event: 'fire', source: 'Home', title: 'Home is down' },
    ],
  }
  const show = (more: Partial<AlertPreview> = {}) =>
    renderPage(<PreviewResult preview={{ ...preview, ...more }} />)

  it('says how often it would have fired, and when', () => {
    const html = show()

    expect(html).toContain('It would have fired once')
    expect(html).toContain('1234 measurements of 2 sources since 2025-12-26 12:00 UTC')
    expect(html).toContain('pve-2 is back (Home)')
    // Not twice.
    expect(html).not.toContain('Home is down (Home)')
    expect(html).not.toContain('no time')
  })

  it('says what it could not see', () => {
    expect(show({ truncated: true, fire_count: 3 })).toContain('There was no time for all of them')
    expect(show({ fire_count: 0, sample_events: [] })).toContain('It would not have fired')
    expect(show({ evaluated_snapshots: 0 })).toContain('nothing to go through yet')
  })
})

const showTest = (readings: AlertReading[], event = false) =>
  renderPage(
    <TestResult test={{ would_fire: readings.some(({ bad }) => bad), readings }} event={event} />,
  )

describe('the test of a rule', () => {
  const reading: AlertReading = {
    source_kind: 'connector',
    source_id: 'c1',
    source_name: 'Home',
    entity: 'pve-1',
    entity_label: 'pve-1',
    signal_label: 'Memory of the node',
    unit: '%',
    value: 42,
    status: 'ok',
    bad: false,
    text: 'pve-1: Memory of the node back to 42 %',
    at: '2026-01-02T11:59:00Z',
  }
  it('has what is bad first', () => {
    const html = showTest([
      reading,
      { ...reading, entity: 'pve-2', entity_label: 'pve-2', value: 93, bad: true },
    ])

    expect(html).toContain('It would fire')
    expect(html).toContain('1 of 2 are bad now')
    expect(html.indexOf('pve-2 on Home')).toBeLessThan(html.indexOf('pve-1 on Home'))
    expect(html).toContain('93% · Bad')
    expect(html).toContain('42% · Fine')
    expect(html).toContain('Nothing was sent.')
  })

  it('says that all is well, or that there is nothing to see', () => {
    // What is fine was never bad, so it is not back to anything.
    expect(showTest([reading])).not.toContain('back to')
    expect(showTest([reading])).toContain('It would not fire')
    expect(showTest([])).toContain('The rule sees nothing')
    expect(showTest([], true)).toContain('waits for something to happen')
  })
})

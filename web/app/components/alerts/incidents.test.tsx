import { describe, expect, it } from 'vitest'

import {
  alertsData,
  channelOf,
  incidentOf,
  names,
  NOW,
  ruleOf,
  settingsOf,
} from '~/lib/alert-rules.fixture'
import type { AlertsData } from '~/lib/alerts'
import { renderPage } from '~/lib/render.fixture'

import { IncidentsTab } from './incidents'

const render = (more: Partial<AlertsData> = {}) =>
  renderPage(
    <IncidentsTab
      data={alertsData(more)}
      names={names()}
      now={NOW}
      onReload={() => {}}
      onOlder={async () => {}}
      onOpen={() => {}}
    />,
  )
const firing = (more: Parameters<typeof incidentOf>[0] = {}) => ({
  firing: { incidents: [incidentOf(more)], firing_count: 1 },
})

describe('what is going on', () => {
  it('says what, where, since when and by which rule', () => {
    const html = render(firing())

    expect(html).toContain('Going on now (1)')
    expect(html).toContain('Critical')
    expect(html).toContain('pve-2: Memory of the node at 93 %')
    expect(html).toContain('It swaps')
    expect(html).toContain('pve-2 on Home (Proxmox)')
    expect(html).toContain('since 2026-01-02 11:15 UTC')
    expect(html).toContain('for 45 min')
    expect(html).toContain('Rule: Memory is short')
    expect(html).toContain('Mute for 1 hour: pve-2')
    expect(html).toContain('Until recovered')
    expect(html).not.toContain('Unmute')
  })

  it('offers to unmute what is muted, by itself or by its rule', () => {
    const own = render(firing({ mute_until_recovered: true }))
    const rule = render({
      ...firing(),
      rules: [ruleOf({ muted_until: '2026-01-02T13:00:00Z' })],
    })

    expect(own).toContain('Muted until recovered')
    expect(own).toContain('aria-label="Unmute Memory is short"')
    expect(own).not.toContain('Mute for 1 hour')
    expect(own).not.toContain('lein-notice-danger')
    expect(rule).toContain('The rule is muted')
    expect(rule).toContain('aria-label="Unmute Memory is short"')
  })

  it('has nothing to mute once the rule is gone', () => {
    expect(render(firing({ rule_id: null }))).not.toContain('Mute for 1 hour: ')
  })

  it('says when there are more than are listed', () => {
    const html = render({ firing: { incidents: [incidentOf()], firing_count: 300 } })

    expect(html).toContain('Going on now (300)')
    expect(html).toContain('the latest 1 of 300')
  })
})

describe('what is muted', () => {
  const mute = {
    id: 'm1',
    scope: 'global',
    until: '2026-01-02T20:00:00Z',
    created_at: '2026-01-02T12:00:00Z',
  } as const

  it('can be everything', () => {
    const html = render()

    expect(html).toContain('Mute everything for 1 hour')
    expect(html).toContain('Mute everything for 8 hours')

    const muted = render({ mutes: [mute] })

    expect(muted).toContain('Muted until 2026-01-02 20:00 UTC')
    expect(muted).toContain('aria-label="Unmute everything"')
    expect(muted).not.toContain('Mute everything for')
  })

  it('can be one source, which is named', () => {
    const html = render({
      mutes: [{ ...mute, scope: 'source', source_kind: 'bookmark', source_id: 'b1' }],
    })

    expect(html).toContain('aria-label="Unmute Blog"')
    expect(html).toContain('Mute everything for 1 hour')
  })

  it('is over when its time has come, whether or not anyone has said so', () => {
    expect(render({ mutes: [{ ...mute, until: '2026-01-02T11:00:00Z' }] })).toContain(
      'Mute everything for 1 hour',
    )
  })

  it('says that warnings wait', () => {
    expect(render({ settings: settingsOf({ quiet_now: true }) })).toContain('Warnings wait')
  })
})

describe('what is missing', () => {
  it('leads to the starter pack without rules', () => {
    const html = render({ rules: [] })

    expect(html).toContain('Open the starter pack')
    expect(html).not.toContain('Add a channel')
  })

  it('leads to the channels when nobody would be told', () => {
    expect(render({ channels: { channels: [], kinds: [] } })).toContain('Add a channel')
    expect(
      render({ channels: { channels: [channelOf({ enabled: false })], kinds: [] } }),
    ).toContain('No channel is ready to send')
    expect(render()).toContain('Nothing is wrong.')
    expect(render()).not.toContain('channels yet')
  })

  it('says what could not be loaded, and shows the rest', () => {
    const html = render({ firing: null, mutes: null })

    expect(html).toContain('What is going on could not be loaded')
    expect(html).toContain('What is muted could not be loaded')
    expect(html).toContain('Nothing has been wrong so far.')
  })
})

describe('the history', () => {
  const over = incidentOf({
    id: 'i2',
    status: 'resolved',
    started_at: '2026-01-01T10:00:00Z',
    resolved_at: '2026-01-01T12:05:00Z',
  })

  it('says when it was, and for how long', () => {
    const html = render({ history: { incidents: [over], more: true, failed: false } })

    expect(html).toContain('2026-01-01 10:00 UTC · for 2 h 5 min')
    expect(html).toContain('Load more')
  })

  it('has no length for what only happened', () => {
    const html = render({
      history: {
        incidents: [{ ...over, resolved_at: over.started_at }],
        more: false,
        failed: false,
      },
    })

    expect(html).not.toContain(' · for ')
    expect(html).not.toContain('Load more')
  })

  it('says that older ones could not be loaded', () => {
    expect(render({ history: { incidents: [over], more: true, failed: true } })).toContain(
      'The older ones could not be loaded',
    )
  })
})

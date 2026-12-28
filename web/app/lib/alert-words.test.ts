import { describe, expect, it } from 'vitest'

import { names, NOW, plugins, ruleOf } from './alert-rules.fixture'
import {
  describeCondition,
  describeScope,
  formatHold,
  mutedWords,
  suggestName,
  waitingFor,
} from './alert-words'
import { connectorOf } from './render.fixture'

const all = names()
const condition = (more: Parameters<typeof ruleOf>[0]) => describeCondition(ruleOf(more), all)
const scope = (more: Parameters<typeof ruleOf>[0]) => describeScope(ruleOf(more), all)
const name = (more: Parameters<typeof ruleOf>[0]) => suggestName(ruleOf(more), all)

const down = { rule_type: 'status', signal_key: '', config: {} } as const
const blog = {
  source_kind: 'bookmark',
  connector_kind: '',
  target_scope: 'single',
  source_id: 'b1',
} as const

describe('describeCondition', () => {
  it('says when a number is too high or too low, and when that is over', () => {
    expect(condition({})).toBe('Memory of the node above 90%, over below 85%')
    expect(condition({ config: { op: 'lte', fire_value: 10, clear_value: 20 } })).toBe(
      'Memory of the node at most 10%, over above 20%',
    )
    expect(condition({ config: { op: 'gte', fire_value: 90, clear_value: 90 } })).toBe(
      'Memory of the node at least 90%',
    )
    expect(condition({ config: { fire_value: 90 } })).toBe('Memory of the node above 90%')
  })

  it('says what is not as it should be', () => {
    expect(condition(down)).toBe('Down')
    expect(condition({ ...down, config: { statuses: ['degraded', 'error'] } })).toBe(
      'Down or degraded',
    )
    expect(condition({ ...down, config: { statuses: ['degraded'] } })).toBe('Degraded')
    expect(condition({ ...down, signal_key: 'node.online' })).toBe('Node is not online')
  })

  it('has words for every other type', () => {
    expect(
      condition({ ...blog, rule_type: 'expiry', signal_key: 'tls_expires_at', config: {} }),
    ).toBe('Certificate expires within 14 days')
    expect(
      condition({
        ...blog,
        rule_type: 'expiry',
        signal_key: 'tls_expires_at',
        config: { days: 1 },
      }),
    ).toBe('Certificate expires within 1 day')
    expect(condition({ rule_type: 'no_data', signal_key: '', config: {} })).toBe('No data')
    expect(condition({ rule_type: 'no_data', config: {} })).toBe('No data for Memory of the node')
    expect(condition({ ...blog, rule_type: 'assertion', config: {} })).toBe(
      'Answer is not as expected',
    )
    expect(
      condition({ source_kind: 'ark', rule_type: 'ark_event', signal_key: 'auth.new_signin' }),
    ).toBe('New sign-in')
  })

  it('uses the key of what nobody measures', () => {
    expect(condition({ signal_key: 'gone.pct' })).toBe('gone.pct above 90, over below 85')
    // Not the label that some other source has for it.
    expect(condition({ connector_kind: 'cliproxy' })).toContain('node.mem_pct')
  })
})

describe('describeScope', () => {
  it('names what the rule is about', () => {
    expect(scope({ source_kind: 'bookmark', connector_kind: '' })).toBe('Every bookmark')
    expect(scope({ connector_kind: '' })).toBe('Every connector')
    expect(scope({})).toBe('Every Proxmox connector')
    expect(scope({ connector_kind: 'acme' })).toBe('Every acme connector')
    expect(scope(blog)).toBe('Blog')
    expect(scope({ ...blog, source_id: 'gone' })).toBe('One bookmark')
    expect(scope({ source_kind: 'ark', target_scope: 'single' })).toBe('The Ark itself')
  })

  it('says what it is narrowed down to', () => {
    expect(scope({ entity_pattern: 'pve-*' })).toBe('Every Proxmox connector, only pve-*')
    expect(
      scope({
        connector_kind: 'cliproxy',
        signal_key: 'quota.remaining_pct',
        entity_pattern: 'provider/acme',
      }),
    ).toBe('Every CLIProxy connector, only acme')
  })
})

describe('suggestName', () => {
  it('is what someone would call it', () => {
    expect(name({ ...blog, ...down })).toBe('Blog is down')
    expect(name({ ...down, source_kind: 'bookmark', connector_kind: '' })).toBe(
      'Any bookmark is down',
    )
    expect(name(down)).toBe('Any Proxmox connector is down')
    expect(name({ ...blog, ...down, rule_type: 'no_data' })).toBe('No data from Blog')
    expect(name({ ...down, rule_type: 'no_data' })).toBe('No data from any Proxmox connector')
    expect(name({})).toBe('Memory of the node above 90%')
    expect(name({ target_scope: 'single', source_id: 'c1' })).toBe(
      'Home: Memory of the node above 90%',
    )
    expect(name({ entity_pattern: 'pve-2' })).toBe('pve-2: Memory of the node above 90%')
    expect(
      name({ source_kind: 'ark', rule_type: 'ark_event', signal_key: 'update.available' }),
    ).toBe('Update available')
  })

  it('is never longer than the API takes', () => {
    expect(name({ entity_pattern: 'x'.repeat(200) })).toHaveLength(100)
  })
})

describe('formatHold', () => {
  it.each([
    [0, 'At once'],
    [60, '1 min'],
    [90, '90 s'],
    [600, '10 min'],
    [3600, '1 h'],
    [5400, '1 h 30 min'],
    [86400, '1 d'],
  ])('%d is %s', (seconds, text) => {
    expect(formatHold(seconds)).toBe(text)
  })
})

describe('mutedWords', () => {
  it('goes by the longer mute, and by the clock', () => {
    const muted_until = '2026-01-02T13:00:00Z'

    expect(mutedWords({ muted_until, mute_until_recovered: true }, NOW)).toBe(
      'Muted until recovered',
    )
    expect(mutedWords({ muted_until, mute_until_recovered: false }, NOW)).toBe(
      'Muted until 2026-01-02 13:00 UTC',
    )
    expect(mutedWords({ muted_until, mute_until_recovered: false }, NOW + 7_200_000)).toBe('')
  })
})

describe('waitingFor', () => {
  const quota = { source_kind: 'connector', connector_kind: 'cliproxy' } as const

  it('says which connector is missing', () => {
    expect(waitingFor(quota, [connectorOf()], plugins())).toBe('Waiting for CLIProxy')
    expect(waitingFor(quota, [connectorOf({ kind: 'cliproxy' })], plugins())).toBeNull()
    expect(waitingFor({ ...quota, connector_kind: '' }, [], plugins())).toBe(
      'Waiting for a connector',
    )
  })

  it('says nothing while nobody knows, or for what needs none', () => {
    expect(waitingFor(quota, null, plugins())).toBeNull()
    expect(waitingFor({ source_kind: 'bookmark', connector_kind: '' }, [], plugins())).toBeNull()
  })
})

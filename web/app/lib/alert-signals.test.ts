import { describe, expect, it } from 'vitest'

import { signalOf, sourceOf, sources } from './alert-rules.fixture'
import {
  clearFor,
  currentOf,
  describeCurrent,
  formatExact,
  groupSignals,
  matchesPattern,
  suggestThreshold,
} from './alert-signals'

const choiceOf = (more: Parameters<typeof signalOf>[0]) =>
  groupSignals([sourceOf({ signals: [signalOf(more)] })])[0]!
const memory = () => groupSignals(sources()).find(({ key }) => key === 'node.mem_pct')!

describe('groupSignals', () => {
  it('has each signal once, with everything that it is measured of', () => {
    const choices = groupSignals([
      sourceOf({
        signals: [signalOf({ entity: 'z', entity_label: 'Zeta' }), signalOf({ entity: 'a' })],
      }),
      sourceOf({ signals: [signalOf({ entity: 'a', value: 7 }), signalOf({ key: 'cpu_pct' })] }),
    ])

    expect(choices.map(({ key }) => key)).toEqual(['node.mem_pct', 'cpu_pct'])
    expect(choices[0]!.entities).toEqual([
      { entity: 'a', label: 'a' },
      { entity: 'z', label: 'Zeta' },
    ])
    expect(choices[0]!.readings).toHaveLength(3)
    // The source as a whole is not one of several.
    expect(choices[1]!.entities).toEqual([])
  })
})

describe('matchesPattern', () => {
  it.each([
    ['pve-1', 'PVE-1', true],
    ['pve-1', 'pve-10', false],
    ['pve-*', 'pve-10', true],
    ['*', '', true],
    ['*-1', 'pve-1', true],
    ['a*b*c', 'a-b-c', true],
    ['a*b*c', 'a-c', false],
    // The same letters cannot be the beginning and the end.
    ['ab*b', 'ab', false],
    ['provider/*', 'account/x', false],
  ])('%s for %s is %s', (pattern, text, matches) => {
    expect(matchesPattern(pattern, text)).toBe(matches)
  })
})

describe('the value now', () => {
  it('is of what the pattern is about', () => {
    expect(currentOf(memory())).toEqual({ low: 40, high: 71.5 })
    expect(currentOf(memory(), 'pve-1')).toEqual({ low: 40, high: 40 })
    expect(currentOf(memory(), 'nas-*')).toBeNull()
  })

  it('is said in words', () => {
    expect(describeCurrent(memory(), '')).toBe('Now from 40% to 71.5%')
    expect(describeCurrent(memory(), 'pve-1')).toBe('Now 40%')
    expect(describeCurrent(memory(), 'nas-*')).toBeNull()
  })

  it('keeps every digit of what someone chose', () => {
    expect(formatExact(99.95, '%')).toBe('99.95%')
    expect(formatExact(1234, 'ms')).toBe('1234 ms')
    expect(formatExact(3, '')).toBe('3')
  })
})

describe('suggestThreshold', () => {
  it('is what is usual for a percentage', () => {
    expect(suggestThreshold(memory())).toEqual({ op: 'gt', fire: 90, clear: 85 })
  })

  it.each([
    ['quota.remaining_pct', 'Quota'],
    ['disk', 'Space left'],
    ['disk', 'Free space'],
  ])('turns around for what is left: %s, %s', (key, label) => {
    expect(suggestThreshold(choiceOf({ key, label }))).toEqual({ op: 'lt', fire: 10, clear: 20 })
  })

  it.each([
    [120, 150, 140],
    [0.53, 0.64, 0.58],
    [10, 12, 11],
    [5, 6, 6],
    // One more than none.
    [0, 0, 0],
    [1, 1, 1],
    [1500, 1800, 1700],
  ])('is a little beyond %d otherwise', (value, fire, clear) => {
    const unit = Number.isInteger(value) && value <= 10 ? '' : 'ms'

    expect(suggestThreshold(choiceOf({ key: 'x', label: 'X', unit, value }))).toEqual({
      op: 'gt',
      fire,
      clear,
    })
  })

  it.each([
    [20, 16, 17],
    [3, 3, 3],
    [0, 1, 1],
  ])('is a little below %d for what should be there', (value, fire, clear) => {
    const nodes = choiceOf({ key: 'nodes_online', label: 'Nodes online', unit: '', value })

    // An underscore is no letter either.
    expect(suggestThreshold(nodes)).toEqual({ op: 'lt', fire, clear })
  })

  it('goes by the worst of several, and leaves the value alone', () => {
    const several = groupSignals([
      sourceOf({
        signals: [
          signalOf({ unit: 'ms', entity: 'a', value: 100 }),
          signalOf({ unit: 'ms', entity: 'b', value: 200 }),
        ],
      }),
    ])[0]!
    const high = suggestThreshold(several)
    const low = suggestThreshold(several, '', 'lt')

    expect(high.fire).toBe(240)
    expect(high.clear).toBeGreaterThan(200)
    expect(low.fire).toBe(80)
    expect(low.clear).toBeLessThan(100)
  })

  it('suggests nothing without a value', () => {
    expect(suggestThreshold(choiceOf({ unit: 'ms' }), 'nothing-like-it')).toEqual({
      op: 'gt',
      fire: null,
      clear: null,
    })
  })
})

describe('clearFor', () => {
  it('is never on the wrong side, nor out of reach', () => {
    for (const unit of ['%', '', 'ms']) {
      for (const fire of [-20, -0.5, 0, 0.3, 1, 2, 7, 12.5, 50, 98, 100, 150, 12345]) {
        expect(clearFor(fire, unit, 'gt'), `${fire} ${unit}`).toBeLessThanOrEqual(fire)
        expect(clearFor(fire, unit, 'lt'), `${fire} ${unit}`).toBeGreaterThanOrEqual(fire)
      }
    }

    expect(clearFor(2, '%', 'gt')).toBe(1)
    expect(clearFor(98, '%', 'lt')).toBe(99)
  })
})

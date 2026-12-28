import { describe, expect, it } from 'vitest'

import type { AlertRuleBody } from '~/api/client'

import {
  aboutOf,
  chooseAbout,
  chooseEntity,
  chooseOp,
  chooseSignal,
  chooseSource,
  chosenSignal,
  enterFire,
  formOfRule,
  isCustom,
  newRuleForm,
  problemOf,
  requestOf,
  ruleTypes,
  severityOf,
  signalChoices,
  withSaved,
  type RuleForm,
} from './alert-form'
import { ARK_EVENTS, ruleOf, sources } from './alert-rules.fixture'
import { settingsOfRule } from './alerts'

const context = { sources: sources(), arkEvents: ARK_EVENTS }
const empty = () => newRuleForm(context, null)
const keys = (form: RuleForm) => signalChoices(form, context).map(({ key }) => key)
const signalOfForm = (form: RuleForm) => chosenSignal(form, context)

describe('a stored rule in the form', () => {
  const rules: Partial<AlertRuleBody>[] = [
    {},
    {
      config: {
        op: 'lte',
        fire_value: 0.125,
        clear_value: 0.5,
        hold_seconds: 420,
        min_samples: 7,
        renotify_hours: 3,
      },
      entity_pattern: 'pve-*',
      channel_ids: ['ch1', 'gone'],
      severity: 'critical',
      enabled: false,
    },
    // Without a value at which it is over, that is the one at which it fires.
    { config: { op: 'gt', fire_value: 90 } },
    { rule_type: 'status', signal_key: '', config: {} },
    { rule_type: 'status', signal_key: '', config: { statuses: ['degraded'], hold_seconds: 0 } },
    { rule_type: 'status', signal_key: 'node.online', config: {} },
    { rule_type: 'no_data', config: {} },
    {
      rule_type: 'expiry',
      source_kind: 'bookmark',
      connector_kind: '',
      target_scope: 'single',
      source_id: 'b1',
      signal_key: 'tls_expires_at',
      config: { days: 21 },
    },
    {
      rule_type: 'assertion',
      source_kind: 'bookmark',
      connector_kind: '',
      signal_key: 'assertion.passed',
      config: {},
    },
    {
      rule_type: 'ark_event',
      source_kind: 'ark',
      connector_kind: '',
      target_scope: 'single',
      signal_key: 'auth.new_signin',
      config: {},
    },
    // Its source is gone, and nobody measures this any more.
    { target_scope: 'single', connector_kind: '', source_id: 'gone', signal_key: 'gone.pct' },
  ]

  it.each(rules)('comes out as it went in: %j', (more) => {
    const rule = ruleOf(more)

    expect(requestOf(formOfRule(rule), 'Another name')).toEqual(settingsOfRule(rule))
  })

  it('has numbers only once someone chooses them', () => {
    const form = formOfRule(ruleOf({ rule_type: 'status', signal_key: '', config: {} }))

    expect(form).toMatchObject({ hold: null, samples: null, renotify: null, statuses: null })
    expect(requestOf({ ...form, hold: 0, samples: '3' }, '').config).toEqual({
      hold_seconds: 0,
      min_samples: 3,
    })
  })

  it('leaves out what is of no use to it any more', () => {
    const form = chooseSignal(formOfRule(ruleOf()), '', context)

    expect(requestOf({ ...form, entity: 'pve-1' }, '')).toMatchObject({
      rule_type: 'status',
      config: {},
    })
    expect(requestOf({ ...form, entity: 'pve-1' }, '')).not.toHaveProperty('entity_pattern')
    expect(requestOf(form, '')).not.toHaveProperty('signal_key')
  })
})

describe('what a rule can look at', () => {
  it('depends on what it is about', () => {
    const form = empty()

    expect(keys(form)).toEqual(['tls_expires_at', 'assertion.passed'])
    expect(keys(chooseAbout(form, 'kind:cliproxy', context))).toEqual(['quota.remaining_pct'])
    expect(keys(chooseAbout(form, 'connector', context))).toEqual([
      'latency_ms',
      'node.mem_pct',
      'node.online',
      'quota.remaining_pct',
    ])
    expect(keys(chooseAbout(form, 'ark', context))).toEqual(ARK_EVENTS)
    expect(keys(chooseSource(form, 'c2', context))).toEqual(['quota.remaining_pct'])
  })

  it.each([
    ['', ['status', 'no_data']],
    ['node.mem_pct', ['threshold']],
    ['node.online', ['status']],
  ])('%s has the types %j', (key, types) => {
    const form = chooseSignal(chooseAbout(empty(), 'connector', context), key, context)

    expect(ruleTypes(form, signalOfForm(form))).toEqual(types)
    expect(form.type).toBe(types[0])
  })

  it('has one type for a bookmark and for The Ark', () => {
    expect(chooseSignal(empty(), 'tls_expires_at', context).type).toBe('expiry')
    expect(chooseSignal(empty(), 'assertion.passed', context).type).toBe('assertion')
    expect(chooseAbout(empty(), 'ark', context)).toMatchObject({
      type: 'ark_event',
      signal: 'auth.new_signin',
      scope: 'single',
    })
  })

  it('leaves the type alone while nobody measures it', () => {
    const form = formOfRule(ruleOf({ signal_key: 'gone', rule_type: 'expiry' }))

    expect(ruleTypes(form, signalOfForm(form))).toEqual(['expiry'])
  })
})

describe('choosing something else', () => {
  it('keeps the signal where there is one like it, and what was typed for it', () => {
    const form = enterFire(
      chooseSignal(chooseAbout(empty(), 'kind:proxmox', context), 'node.mem_pct', context),
      '70',
      '%',
    )

    expect(chooseSource(form, 'c1', context)).toMatchObject({ signal: 'node.mem_pct', fire: '70' })
    expect(chooseSource(form, 'c2', context)).toMatchObject({ signal: '', type: 'status' })
    expect(chooseAbout(form, 'bookmark', context)).toMatchObject({ signal: '', kind: 'bookmark' })
  })

  it('begins with a source like the ones before', () => {
    const proxies = chooseAbout(empty(), 'kind:cliproxy', context)

    expect(chooseAbout(proxies, 'single', context)).toMatchObject({
      source: 'c2',
      kind: 'connector',
      connectorKind: '',
    })
    expect(chooseAbout(empty(), 'single', context).source).toBe('b1')
  })

  it.each(['bookmark', 'connector', 'kind:proxmox', 'single', 'ark'])(
    'has the choice %s',
    (about) => {
      expect(aboutOf(chooseAbout(empty(), about, context))).toBe(about)
    },
  )
})

const latency = () =>
  chooseSignal(chooseAbout(empty(), 'kind:proxmox', context), 'latency_ms', context)

describe('the threshold', () => {
  it('is filled in for the signal, and follows it', () => {
    expect(latency()).toMatchObject({ op: 'gt', fire: '150', clear: '140' })
    expect(chooseSignal(latency(), 'node.mem_pct', context)).toMatchObject({
      fire: '90',
      clear: '85',
    })
  })

  it('has the end follow the beginning, until someone says otherwise', () => {
    const form = enterFire(latency(), '200', 'ms')

    expect(form.clear).toBe('180')
    // Half of a number is none yet.
    expect(enterFire(form, '', 'ms')).toMatchObject({ fire: '', clear: '180' })
    expect(enterFire({ ...form, clear: '100', clearAuto: false }, '300', 'ms').clear).toBe('100')
  })

  it('never leaves the end on the wrong side', () => {
    const typed = enterFire(latency(), '200', 'ms')

    expect(chooseOp(typed, 'gte', signalOfForm(typed))).toMatchObject({ fire: '200', clear: '180' })
    expect(chooseOp(typed, 'lt', signalOfForm(typed))).toMatchObject({ fire: '200', clear: '220' })
    expect(chooseOp(latency(), 'lt', signalOfForm(latency()))).toMatchObject({
      fire: '96',
      clear: '105',
    })
  })
})

describe('the entity', () => {
  it('is one that there is, or a pattern', () => {
    const form = formOfRule(ruleOf({ entity_pattern: 'pve-1' }))

    expect(isCustom(form, signalOfForm(form))).toBe(false)
    expect(isCustom({ ...form, entity: 'pve-*' }, signalOfForm(form))).toBe(true)
    expect(isCustom({ ...form, entity: '' }, signalOfForm(form))).toBe(false)
    expect(isCustom(chooseEntity(form, '', true, context), signalOfForm(form))).toBe(true)
  })
})

describe('a new rule', () => {
  it('is about every bookmark that is down, unless someone came for something', () => {
    expect(requestOf(empty(), 'Any bookmark is down')).toEqual({
      name: 'Any bookmark is down',
      enabled: true,
      severity: 'critical',
      rule_type: 'status',
      target_scope: 'all_kind',
      source_kind: 'bookmark',
      config: {},
      channel_ids: [],
    })
  })

  it('is filled in with what was asked for', () => {
    const form = newRuleForm(context, {
      source_kind: 'connector',
      source_id: 'c1',
      connector_kind: 'proxmox',
      signal: 'node.mem_pct',
      entity: 'pve-2',
    })

    expect(requestOf(form, 'x')).toEqual({
      name: 'x',
      enabled: true,
      severity: 'warning',
      rule_type: 'threshold',
      target_scope: 'single',
      source_kind: 'connector',
      source_id: 'c1',
      signal_key: 'node.mem_pct',
      entity_pattern: 'pve-2',
      config: { op: 'gt', fire_value: 90, clear_value: 85 },
      channel_ids: [],
    })
  })

  it('is about all of a kind without a source', () => {
    expect(
      newRuleForm(context, {
        source_kind: 'connector',
        connector_kind: 'cliproxy',
        signal: 'quota.remaining_pct',
      }),
    ).toMatchObject({ scope: 'all_kind', connectorKind: 'cliproxy', op: 'lt', fire: '10' })
  })

  it('makes do with what there is', () => {
    expect(newRuleForm(context, { source_kind: 'bookmark', signal: 'up' })).toMatchObject({
      signal: '',
      type: 'status',
    })
    expect(
      newRuleForm(context, { source_kind: 'connector', signal: 'nonsense', entity: 'x' }),
    ).toMatchObject({ signal: '', entity: '' })
    expect(newRuleForm(context, { source_kind: 'bookmark', source_id: 'gone' }).scope).toBe(
      'all_kind',
    )
    // Nobody knows what there is, so it may well be there.
    expect(
      newRuleForm({ sources: [], arkEvents: [] }, { source_kind: 'bookmark', source_id: 'b1' }),
    ).toMatchObject({ scope: 'single', source: 'b1' })
  })

  it('is critical when something is down, unless someone says otherwise', () => {
    expect(severityOf(empty())).toBe('critical')
    expect(severityOf(chooseSignal(empty(), 'tls_expires_at', context))).toBe('warning')
    expect(severityOf({ ...empty(), severity: 'warning' })).toBe('warning')
  })
})

describe('problemOf', () => {
  it('says what is missing', () => {
    expect(problemOf(empty())).toBeNull()
    expect(problemOf({ ...empty(), scope: 'single' })).toContain('Choose')
    expect(problemOf({ ...empty(), type: 'threshold', fire: ' ' })).toContain('value')
    expect(problemOf({ ...empty(), type: 'threshold', fire: '0' })).toBeNull()
    expect(problemOf(chooseAbout(empty(), 'ark', context))).toBeNull()
  })
})

describe('withSaved', () => {
  it('adds a value that is none of the usual ones', () => {
    expect(withSaved([0, 60, 300], 90)).toEqual([0, 60, 90, 300])
    expect(withSaved([0, 60], 60)).toEqual([0, 60])
  })
})

import type { AlertRuleBody, AlertRuleConfig, AlertRuleSettings } from '~/api/client'

import type { AlertPrefill } from './alert-link'
import {
  arkEventLabel,
  ASSERTIONS,
  clearFor,
  groupSignals,
  isRising,
  suggestThreshold,
  UP,
  usualLabel,
  type SignalChoice,
} from './alert-signals'
import type { AlertSource } from './alerts'

export type RuleType = AlertRuleSettings['rule_type']
type Severity = AlertRuleSettings['severity']
type Op = NonNullable<AlertRuleConfig['op']>

/** What the form is filled in with. */
export interface RuleContext {
  sources: AlertSource[]
  arkEvents: string[]
}

/**
 * A rule as it is entered. What is null was not chosen by anyone: it is as usual, and stays so
 * when the rule is saved.
 */
export interface RuleForm {
  name: string | null
  enabled: boolean
  severity: Severity | null
  type: RuleType
  kind: AlertRuleSettings['source_kind']
  scope: AlertRuleSettings['target_scope']
  connectorKind: string
  source: string
  /** Empty for the source as a whole. */
  signal: string
  /** The ID of an entity, or a pattern. Empty is all of them. */
  entity: string
  /** Whether the pattern is written by hand. */
  custom: boolean
  op: Op
  fire: string
  clear: string
  /** Whether these two still follow from the signal, and from each other. */
  fireAuto: boolean
  clearAuto: boolean
  days: string | null
  statuses: AlertRuleConfig['statuses'] | null
  hold: number | null
  samples: string | null
  renotify: number | null
  channels: string[]
}

/** What applies while nobody chooses, which depends on the type as in the API. */
const isAtOnce = (type: RuleType): boolean => ['expiry', 'no_data', 'ark_event'].includes(type)

export const usualHold = (type: RuleType): number => (isAtOnce(type) ? 0 : 120)
export const usualSamples = (type: RuleType): number => (isAtOnce(type) ? 1 : 2)
export const usualRenotify = (type: RuleType, severity: Severity): number =>
  severity === 'critical' && type !== 'expiry' ? 4 : 0

export const severityOf = ({ severity, type, signal }: RuleForm): Severity =>
  severity ?? (type === 'status' && signal === '' ? 'critical' : 'warning')

const textOf = (value: number | undefined): string => (value === undefined ? '' : String(value))

/** Puts a stored rule into the form. */
export function formOfRule(rule: AlertRuleBody): RuleForm {
  const { config } = rule

  return {
    name: rule.name,
    enabled: rule.enabled,
    severity: rule.severity,
    type: rule.rule_type,
    kind: rule.source_kind,
    scope: rule.target_scope,
    connectorKind: rule.connector_kind,
    source: rule.source_id ?? '',
    signal: rule.signal_key,
    entity: rule.entity_pattern,
    custom: false,
    op: config.op ?? 'gt',
    fire: textOf(config.fire_value),
    clear: textOf(config.clear_value),
    fireAuto: false,
    clearAuto: false,
    days: config.days === undefined ? null : String(config.days),
    statuses: config.statuses ?? null,
    hold: config.hold_seconds ?? null,
    samples: config.min_samples === undefined ? null : String(config.min_samples),
    renotify: config.renotify_hours ?? null,
    channels: rule.channel_ids,
  }
}

const EMPTY: RuleForm = {
  name: null,
  enabled: true,
  severity: null,
  type: 'status',
  kind: 'bookmark',
  scope: 'all_kind',
  connectorKind: '',
  source: '',
  signal: '',
  entity: '',
  custom: false,
  op: 'gt',
  fire: '',
  clear: '',
  fireAuto: true,
  clearAuto: true,
  days: null,
  statuses: null,
  hold: null,
  samples: null,
  renotify: null,
  channels: [],
}

/** The sources that a rule is about. */
export const sourcesOfForm = (
  { kind, scope, connectorKind, source }: RuleForm,
  { sources }: RuleContext,
): AlertSource[] =>
  sources.filter((candidate) =>
    scope === 'single'
      ? candidate.source_id === source && candidate.source_kind === kind
      : candidate.source_kind === kind &&
        (connectorKind === '' || candidate.connector_kind === connectorKind),
  )

const NOTHING = { unit: '', entities: [], readings: [] }

/**
 * The signals that the rule can look at. Whether a source is up is left out, as that is what a rule
 * without a signal looks at.
 */
export function signalChoices(form: RuleForm, context: RuleContext): SignalChoice[] {
  if (form.kind === 'ark') {
    return context.arkEvents.map((key) => ({
      ...NOTHING,
      key,
      label: arkEventLabel(key),
      kind: 'state',
    }))
  }

  const choices = groupSignals(sourcesOfForm(form, context)).filter(
    ({ key }) => key !== UP || form.signal === UP,
  )

  // One can be made before any bookmark expects something of its answers.
  return form.kind === 'bookmark' && !choices.some(({ key }) => key === ASSERTIONS)
    ? [...choices, { ...NOTHING, key: ASSERTIONS, label: usualLabel(ASSERTIONS), kind: 'state' }]
    : choices
}

export const chosenSignal = (form: RuleForm, context: RuleContext): SignalChoice | undefined =>
  signalChoices(form, context).find(({ key }) => key === form.signal)

/** The types of rules that make sense for what is chosen. The first is what most people want. */
export function ruleTypes(form: RuleForm, signal: SignalChoice | undefined): RuleType[] {
  if (form.kind === 'ark') {
    return ['ark_event']
  }

  if (form.signal === '') {
    return ['status', 'no_data']
  }

  if (form.signal === ASSERTIONS) {
    return ['assertion']
  }

  // It may not be measured now. Then the rule stays what it is.
  return signal
    ? [({ numeric: 'threshold', state: 'status', expiry: 'expiry' } as const)[signal.kind]]
    : [form.type]
}

/** Fills in the numbers that nobody has typed. */
function withThreshold(form: RuleForm, signal: SignalChoice | undefined, op?: Op): RuleForm {
  if (form.type !== 'threshold' || !signal || !form.fireAuto) {
    return form
  }

  const usual = suggestThreshold(signal, form.entity, op)

  return {
    ...form,
    op: usual.op,
    fire: usual.fire === null ? '' : String(usual.fire),
    clear: usual.clear === null ? '' : String(usual.clear),
    clearAuto: true,
  }
}

/** Looks at another signal. Nothing of what was entered for the one before fits it. */
export function chooseSignal(form: RuleForm, key: string, context: RuleContext): RuleForm {
  const next: RuleForm = {
    ...form,
    signal: key,
    entity: '',
    custom: false,
    fire: '',
    clear: '',
    fireAuto: true,
    clearAuto: true,
  }
  const signal = chosenSignal(next, context)
  const types = ruleTypes(next, signal)

  next.type = types.includes(form.type) ? form.type : types[0]!

  return withThreshold(next, signal)
}

/** Keeps the signal if there is one like it in what the rule is about now. */
function settle(form: RuleForm, before: RuleForm, context: RuleContext): RuleForm {
  const choices = signalChoices(form, context)
  const kept = choices.some(({ key }) => key === form.signal)

  if (kept && form.signal !== '' && form.kind === before.kind) {
    // The names that it was narrowed down to may be those of another source.
    return withThreshold({ ...form, entity: '', custom: false }, chosenSignal(form, context))
  }

  return chooseSignal(form, form.kind === 'ark' ? (choices[0]?.key ?? '') : '', context)
}

const KIND = 'kind:'

/** What the rule is about, as the value of one choice. */
export function aboutOf({ kind, scope, connectorKind }: RuleForm): string {
  if (kind === 'ark') {
    return 'ark'
  }

  if (scope === 'single') {
    return 'single'
  }

  return connectorKind ? KIND + connectorKind : kind
}

export function chooseAbout(form: RuleForm, about: string, context: RuleContext): RuleForm {
  if (about === 'single') {
    const own = context.sources.filter(
      ({ source_kind, connector_kind }) =>
        source_kind === form.kind &&
        (form.connectorKind === '' || connector_kind === form.connectorKind),
    )

    return chooseSource(form, (own[0] ?? context.sources[0])?.source_id ?? '', context)
  }

  const kind = about === 'ark' ? 'ark' : about === 'bookmark' ? 'bookmark' : 'connector'

  return settle(
    {
      ...form,
      kind,
      scope: kind === 'ark' ? 'single' : 'all_kind',
      source: '',
      connectorKind: about.startsWith(KIND) ? about.slice(KIND.length) : '',
    },
    form,
    context,
  )
}

export function chooseSource(form: RuleForm, id: string, context: RuleContext): RuleForm {
  const kind =
    context.sources.find(({ source_id }) => source_id === id)?.source_kind ??
    (form.kind === 'ark' ? 'bookmark' : form.kind)

  return settle({ ...form, kind, scope: 'single', source: id, connectorKind: '' }, form, context)
}

/** Narrows the signal down, which may change what its value is now. */
export function chooseEntity(
  form: RuleForm,
  entity: string,
  custom: boolean,
  context: RuleContext,
): RuleForm {
  return withThreshold({ ...form, entity, custom }, chosenSignal(form, context), form.op)
}

const numberOf = (text: string): number | null => {
  const value = text.trim() === '' ? Number.NaN : Number(text)

  return Number.isFinite(value) ? value : null
}

/** Where it is over follows from where it fires, until someone says otherwise. */
export function enterFire(form: RuleForm, fire: string, unit: string): RuleForm {
  const value = numberOf(fire)

  return {
    ...form,
    fire,
    fireAuto: false,
    clear: form.clearAuto && value !== null ? String(clearFor(value, unit, form.op)) : form.clear,
  }
}

export function chooseOp(form: RuleForm, op: Op, signal: SignalChoice | undefined): RuleForm {
  if (isRising(op) === isRising(form.op)) {
    return { ...form, op }
  }

  if (form.fireAuto) {
    return withThreshold({ ...form, op }, signal, op)
  }

  // The value at which it is over is on the wrong side now.
  return enterFire({ ...form, op, clearAuto: true }, form.fire, signal?.unit ?? '')
}

/** What a new rule begins with. */
export function newRuleForm(context: RuleContext, prefill: AlertPrefill | null): RuleForm {
  if (!prefill) {
    return EMPTY
  }

  const known = context.sources.find(({ source_id }) => source_id === prefill.source_id)
  const about = {
    ...EMPTY,
    kind: prefill.source_kind,
    ...(prefill.source_id && (known || context.sources.length === 0)
      ? { scope: 'single' as const, source: prefill.source_id }
      : { connectorKind: prefill.connector_kind ?? '' }),
  }
  const wanted = prefill.signal === UP ? '' : (prefill.signal ?? '')
  const there = signalChoices(about, context).some(({ key }) => key === wanted)
  const form = chooseSignal(about, there ? wanted : '', context)

  return there && wanted && prefill.entity
    ? chooseEntity(form, prefill.entity, false, context)
    : form
}

/** Whether the pattern is shown as a text, rather than as one of the entities. */
export const isCustom = ({ custom, entity }: RuleForm, signal: SignalChoice | undefined): boolean =>
  custom || (entity !== '' && !signal?.entities.some((known) => known.entity === entity))

/** Why the rule cannot be sent yet, or null. The API looks at the rest. */
export function problemOf(form: RuleForm): string | null {
  if (form.kind !== 'ark' && form.scope === 'single' && form.source === '') {
    return 'Choose what the rule is about.'
  }

  if (form.type === 'threshold' && numberOf(form.fire) === null) {
    return 'Enter the value at which it fires.'
  }

  return null
}

function configOf(form: RuleForm): AlertRuleConfig {
  const { type, signal, statuses, hold, renotify } = form
  const [fire, clear, days, samples] = [
    form.fire,
    form.clear,
    form.days ?? '',
    form.samples ?? '',
  ].map(numberOf)

  return {
    ...(hold !== null && { hold_seconds: hold }),
    ...(samples != null && { min_samples: samples }),
    ...(renotify !== null && { renotify_hours: renotify }),
    ...(type === 'status' && signal === '' && statuses && { statuses }),
    ...(type === 'expiry' && days != null && { days }),
    ...(type === 'threshold' && {
      op: form.op,
      ...(fire != null && { fire_value: fire }),
      ...(clear != null && { clear_value: clear }),
    }),
  }
}

/** What the API gets. Nothing is left out that was stored, unless it is of no use to the rule now. */
export function requestOf(form: RuleForm, suggestion: string): AlertRuleSettings {
  const { kind, scope, connectorKind, source, signal, entity } = form
  const single = scope === 'single' && kind !== 'ark'

  return {
    name: form.name ?? suggestion,
    enabled: form.enabled,
    severity: severityOf(form),
    rule_type: form.type,
    target_scope: scope,
    source_kind: kind,
    ...(!single && kind === 'connector' && connectorKind && { connector_kind: connectorKind }),
    ...(single && { source_id: source }),
    ...(signal && { signal_key: signal }),
    ...(signal && kind !== 'ark' && entity.trim() && { entity_pattern: entity.trim() }),
    config: configOf(form),
    channel_ids: form.channels,
  }
}

/** The choices for a time, with the one that is saved if it is none of the usual ones. */
export const withSaved = (usual: number[], saved: number): number[] =>
  usual.includes(saved) ? usual : [...usual, saved].toSorted((a, b) => a - b)

import type {
  AlertRuleBody,
  AlertRuleSettings,
  ConnectorBody,
  PluginManifest,
  StarterRuleBody,
} from '~/api/client'

import { arkEventLabel, formatExact, isRising, usualLabel } from './alert-signals'
import type { AlertSource } from './alerts'
import { formatDateTime } from './health'
import { formatDuration, plural } from './units'

/** What there has to be known to speak of a rule: the names of what it is about. */
export interface AlertNames {
  sources: AlertSource[]
  plugins: PluginManifest[]
}

/** The part of a rule that says what it looks at, whether or not it is stored. */
export type RuleTarget = Pick<
  AlertRuleSettings,
  'rule_type' | 'target_scope' | 'source_kind' | 'config'
> & { [Key in 'connector_kind' | 'source_id' | 'signal_key' | 'entity_pattern']?: string | null }

export const DEFAULT_DAYS = 14

export const SEVERITY_LABELS: Record<AlertRuleBody['severity'], string> = {
  warning: 'Warning',
  critical: 'Critical',
}

export const OP_LABELS: Record<NonNullable<AlertRuleSettings['config']>['op'] & string, string> = {
  gt: 'above',
  gte: 'at least',
  lt: 'below',
  lte: 'at most',
}

export const kindName = (plugins: PluginManifest[], kind: string): string =>
  plugins.find(({ id }) => id === kind)?.name ?? kind

const findSource = (names: AlertNames, id: string | null | undefined) =>
  names.sources.find(({ source_id }) => source_id === id)

/** What a rule can see of its signal, in the sources that it is about. */
function findSignal(rule: RuleTarget, { sources }: AlertNames) {
  const signals = sources
    .filter(
      (source) =>
        source.source_kind === rule.source_kind &&
        (!rule.source_id || source.source_id === rule.source_id) &&
        (!rule.connector_kind || source.connector_kind === rule.connector_kind),
    )
    .flatMap((source) => source.signals)
    .filter(({ key }) => key === rule.signal_key)

  return {
    label: signals[0]?.label ?? usualLabel(rule.signal_key ?? ''),
    unit: signals[0]?.unit ?? '',
    entity: signals.find(({ entity }) => entity === rule.entity_pattern)?.entity_label,
  }
}

/** Turns "Node is online" into "Node is not online". */
const negate = (label: string): string =>
  / is /.test(label) ? label.replace(' is ', ' is not ') : `Not so: ${label}`

function statusWords({ statuses }: NonNullable<RuleTarget['config']>): string {
  if (!statuses?.includes('degraded')) {
    return 'down'
  }

  return statuses.includes('error') ? 'down or degraded' : 'degraded'
}

/** What is bad about a signal, and when that is over. */
function condition(rule: RuleTarget, names: AlertNames): { bad: string; over?: string } {
  const { label, unit } = findSignal(rule, names)
  const { op = 'gt', fire_value, clear_value, days = DEFAULT_DAYS } = rule.config ?? {}

  switch (rule.rule_type) {
    case 'ark_event':
      return { bad: arkEventLabel(rule.signal_key ?? '') }
    case 'assertion':
      return { bad: 'Answer is not as expected' }
    case 'no_data':
      return { bad: rule.signal_key ? `No data for ${label}` : 'No data' }
    case 'expiry':
      return { bad: `${label} within ${plural(days, 'day')}` }
    case 'threshold': {
      const over =
        clear_value !== undefined && clear_value !== fire_value
          ? `over ${isRising(op) ? 'below' : 'above'} ${formatExact(clear_value, unit)}`
          : undefined

      return {
        bad:
          fire_value === undefined
            ? label
            : `${label} ${OP_LABELS[op]} ${formatExact(fire_value, unit)}`,
        ...(over && { over }),
      }
    }
    case 'status': {
      const words = statusWords(rule.config ?? {})

      return {
        bad: rule.signal_key ? negate(label) : words.replace(/^./, (first) => first.toUpperCase()),
      }
    }
  }
}

/** When a rule fires, such as Memory of the node above 90%, over below 85%. */
export function describeCondition(rule: RuleTarget, names: AlertNames): string {
  const { bad, over } = condition(rule, names)

  return over ? `${bad}, ${over}` : bad
}

/** What a rule is about, such as Every Proxmox connector, only pve-*. */
export function describeScope(rule: RuleTarget, names: AlertNames): string {
  if (rule.source_kind === 'ark') {
    return 'The Ark itself'
  }

  const what =
    rule.target_scope === 'single'
      ? (findSource(names, rule.source_id)?.source_name ??
        (rule.source_kind === 'bookmark' ? 'One bookmark' : 'One connector'))
      : rule.source_kind === 'bookmark'
        ? 'Every bookmark'
        : rule.connector_kind
          ? `Every ${kindName(names.plugins, rule.connector_kind)} connector`
          : 'Every connector'

  return rule.entity_pattern
    ? `${what}, only ${findSignal(rule, names).entity || rule.entity_pattern}`
    : what
}

const MAX_NAME = 100

/** What a rule is called until someone knows better. */
export function suggestName(rule: RuleTarget, names: AlertNames): string {
  const { bad } = condition(rule, names)
  const { entity } = findSignal(rule, names)
  const source =
    rule.target_scope === 'single' ? findSource(names, rule.source_id)?.source_name : undefined
  const any =
    rule.source_kind === 'bookmark'
      ? 'bookmark'
      : `${rule.connector_kind ? `${kindName(names.plugins, rule.connector_kind)} ` : ''}connector`
  const name = (() => {
    if (rule.source_kind === 'ark') {
      return bad
    }

    if (!rule.signal_key) {
      const subject = source ?? `Any ${any}`

      return rule.rule_type === 'no_data'
        ? `No data from ${source ?? `any ${any}`}`
        : `${subject} is ${statusWords(rule.config ?? {})}`
    }

    const subject = (rule.entity_pattern && (entity || rule.entity_pattern)) || source

    return subject ? `${subject}: ${bad}` : bad
  })()

  return name.length > MAX_NAME ? `${name.slice(0, MAX_NAME - 1)}…` : name
}

/** A time that someone chose, such as 5 min. */
export function formatHold(seconds: number): string {
  if (seconds === 0) {
    return 'At once'
  }

  // Such as 90 s, which would look like a minute otherwise.
  if (seconds % 60 !== 0) {
    return `${seconds} s`
  }

  return formatDuration(seconds).replace(/ 0 (h|min)$/, '')
}

export const PREVIEW_EVENTS = { fire: 'Fires', resolve: 'Over', renotify: 'Said again' } as const

/** For how long something is muted, or nothing if it is not. The longer of two mutes counts. */
export function mutedWords(
  {
    muted_until,
    mute_until_recovered,
  }: Pick<AlertRuleBody, 'muted_until' | 'mute_until_recovered'>,
  now: number,
): string {
  if (mute_until_recovered) {
    return 'Muted until recovered'
  }

  return muted_until && Date.parse(muted_until) > now
    ? `Muted until ${formatDateTime(muted_until)}`
    : ''
}

/** What a rule of the starter pack still needs before it can fire, or null. */
export function waitingFor(
  { source_kind, connector_kind }: Pick<StarterRuleBody, 'source_kind' | 'connector_kind'>,
  connectors: ConnectorBody[] | null,
  plugins: PluginManifest[],
): string | null {
  // As long as nobody knows, nothing is said to be missing.
  if (source_kind !== 'connector' || !connectors) {
    return null
  }

  if (connector_kind) {
    return connectors.some(({ kind }) => kind === connector_kind)
      ? null
      : `Waiting for ${kindName(plugins, connector_kind)}`
  }

  return connectors.length > 0 ? null : 'Waiting for a connector'
}

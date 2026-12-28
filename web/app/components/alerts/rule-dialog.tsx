import { useState, type FormEvent, type ReactNode } from 'react'

import { createBrowserClient, type AlertChannelBody, type AlertRuleBody } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, type Message } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { SwitchField } from '~/components/form-switch'
import { isReachable } from '~/lib/alert-channel'
import {
  aboutOf,
  chooseAbout,
  chooseEntity,
  chooseOp,
  chooseSignal,
  chooseSource,
  enterFire,
  formOfRule,
  isCustom,
  newRuleForm,
  problemOf,
  requestOf,
  ruleTypes,
  severityOf,
  signalChoices,
  usualHold,
  usualRenotify,
  usualSamples,
  withSaved,
  type RuleContext,
  type RuleForm,
  type RuleType,
} from '~/lib/alert-form'
import type { AlertPrefill } from '~/lib/alert-link'
import { describeCurrent, isRising, type SignalChoice } from '~/lib/alert-signals'
import {
  DEFAULT_DAYS,
  formatHold,
  kindName,
  OP_LABELS,
  SEVERITY_LABELS,
  suggestName,
  type AlertNames,
} from '~/lib/alert-words'
import type { AlertSource } from '~/lib/alerts'
import { useApi } from '~/lib/use-api'

import { RulePreview } from './rule-preview'

interface RuleDialogProps extends RuleEditorProps {
  /** What a new one is filled in with. */
  prefill: AlertPrefill | null
}

export function RuleDialog(props: RuleDialogProps) {
  return (
    <Dialog title={props.rule ? 'Edit rule' : 'Create rule'} wide onClose={props.onClose}>
      <RuleEditor {...props} />
    </Dialog>
  )
}

interface RuleEditorProps {
  /** The rule to change, or null for a new one. */
  rule: AlertRuleBody | null
  prefill?: AlertPrefill | null
  names: AlertNames
  /** The events of The Ark that there are. */
  arkEvents: string[]
  /** Whether it is known what there is to look at. */
  known: boolean
  channels: AlertChannelBody[] | null
  onClose: () => void
  onSaved: () => void
}

const TYPE_LABELS: Record<RuleType, string> = {
  status: 'It is not as it should be',
  threshold: 'Its value is beyond a limit',
  expiry: 'It ends soon',
  no_data: 'Nothing is heard of it',
  assertion: 'The answer is not as expected',
  ark_event: 'It happens',
}

const HOLDS = [0, 60, 120, 300, 600, 1800, 3600]
const REPEATS = [0, 1, 2, 4, 8, 12, 24]

const PATTERN = '*'

const isSeverity = (value: string): value is AlertRuleBody['severity'] =>
  Object.hasOwn(SEVERITY_LABELS, value)
const isOp = (value: string): value is keyof typeof OP_LABELS => Object.hasOwn(OP_LABELS, value)
const isType = (value: string): value is RuleType => Object.hasOwn(TYPE_LABELS, value)

export function RuleEditor({
  rule,
  prefill = null,
  names,
  arkEvents,
  known,
  channels,
  onClose,
  onSaved,
}: RuleEditorProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const context: RuleContext = { sources: names.sources, arkEvents }
  const [form, setForm] = useState(() => (rule ? formOfRule(rule) : newRuleForm(context, prefill)))
  const choices = signalChoices(form, context)
  const signal = choices.find(({ key }) => key === form.signal)
  // It is called after what it is about for as long as nobody types a name.
  const draft = requestOf(form, '')
  const suggestion = suggestName(draft, names)
  const body = { ...draft, name: form.name ?? suggestion }
  const change = (changes: Partial<RuleForm>) => setForm((before) => ({ ...before, ...changes }))

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const problem = problemOf(form)

    if (problem) {
      setMessage({ kind: 'failed', text: problem })

      return
    }

    setMessage(null)

    const client = createBrowserClient()
    const outcome = await run(() =>
      rule
        ? client.PUT('/api/v1/alerts/rules/{id}', { params: { path: { id: rule.id } }, body })
        : client.POST('/api/v1/alerts/rules', { body }),
    )

    if (outcome?.ok) {
      onSaved()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <form
      method="post"
      className="grid grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(event) => void save(event)}
    >
      {!known && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>What there is to look at could not be loaded</b>
          Close this and try again, or a part of the choices is missing.
        </div>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <SelectField
          label="What it is about"
          value={aboutOf(form)}
          onChange={({ currentTarget }) => setForm(chooseAbout(form, currentTarget.value, context))}
          options={aboutOptions(form, names)}
        />
        {form.kind !== 'ark' && form.scope === 'single' && (
          <SelectField
            label="Which one"
            value={form.source}
            onChange={({ currentTarget }) =>
              setForm(chooseSource(form, currentTarget.value, context))
            }
            options={sourceOptions(form.source, names)}
          />
        )}
        <SelectField
          label={form.kind === 'ark' ? 'What happens' : 'What to look at'}
          value={form.signal}
          onChange={({ currentTarget }) =>
            setForm(chooseSignal(form, currentTarget.value, context))
          }
          options={signalOptions(form, choices)}
        />
        <EntityField
          form={form}
          signal={signal}
          onChoose={(entity, custom) => setForm(chooseEntity(form, entity, custom, context))}
        />
      </div>

      <Condition form={form} signal={signal} onForm={setForm} onChange={change} />

      <div className="grid gap-4 sm:grid-cols-2 md:grid-cols-3">
        <SelectField
          label="Severity"
          value={severityOf(form)}
          onChange={({ currentTarget: { value } }) =>
            isSeverity(value) && change({ severity: value })
          }
          options={Object.entries(SEVERITY_LABELS).map(([value, label]) => ({ value, label }))}
        />
        {form.kind !== 'ark' && (
          <>
            <SelectField
              label="Fires after"
              value={form.hold ?? usualHold(form.type)}
              onChange={({ currentTarget }) => change({ hold: Number(currentTarget.value) })}
              options={withSaved(HOLDS, form.hold ?? usualHold(form.type)).map((seconds) => ({
                value: String(seconds),
                label: formatHold(seconds),
              }))}
            />
            <SelectField
              label="Send again every"
              value={form.renotify ?? usualRenotify(form.type, severityOf(form))}
              onChange={({ currentTarget }) => change({ renotify: Number(currentTarget.value) })}
              options={withSaved(
                REPEATS,
                form.renotify ?? usualRenotify(form.type, severityOf(form)),
              ).map((hours) => ({
                value: String(hours),
                label: hours === 0 ? 'Never' : `${hours} h, while it lasts`,
              }))}
            />
          </>
        )}
      </div>

      <Field
        label="Name"
        value={form.name ?? suggestion}
        onChange={({ currentTarget }) => change({ name: currentTarget.value })}
        maxLength={100}
        autoComplete="off"
        required
      />

      <Channels
        channels={channels}
        chosen={form.channels}
        onChange={(chosen) => change({ channels: chosen })}
      />

      <details
        className="lein-fold text-sm"
        // The browser cannot point at a field that is folded away.
        onInvalidCapture={({ currentTarget }) => {
          currentTarget.open = true
        }}
      >
        <summary>More</summary>
        <div className="grid gap-4 pt-4 sm:grid-cols-2">
          {form.kind !== 'ark' && (
            <Field
              label="Bad measurements in a row"
              type="number"
              min={1}
              max={100}
              value={form.samples ?? ''}
              placeholder={String(usualSamples(form.type))}
              onChange={({ currentTarget }) => change({ samples: currentTarget.value || null })}
              hint="It takes at least so many before it fires, however long that is."
            />
          )}
          <SwitchField
            label="Turned on"
            checked={form.enabled}
            onChange={({ currentTarget }) => change({ enabled: currentTarget.checked })}
          />
        </div>
      </details>

      <RulePreview rule={problemOf(form) ? null : body} />

      <MessageNotice message={message} />
      <div className="flex flex-wrap items-center gap-2">
        <SubmitButton busy={busy}>{rule ? 'Save' : 'Create'}</SubmitButton>
        <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
          Cancel
        </button>
      </div>
    </form>
  )
}

/** What a rule can be about. Kinds that nothing is connected of are left out. */
function aboutOptions(form: RuleForm, { sources, plugins }: AlertNames) {
  const kinds = new Set(sources.map(({ connector_kind }) => connector_kind))

  if (form.connectorKind) {
    kinds.add(form.connectorKind)
  }

  return [
    { value: 'bookmark', label: 'Every bookmark' },
    { value: 'connector', label: 'Every connector' },
    ...[...kinds]
      .filter(Boolean)
      .map((kind) => ({
        value: `kind:${kind}`,
        label: `Every ${kindName(plugins, kind)} connector`,
      }))
      .toSorted((a, b) => a.label.localeCompare(b.label, 'en')),
    ...(sources.length > 0 || (form.scope === 'single' && form.kind !== 'ark')
      ? [{ value: 'single', label: 'One bookmark or connector' }]
      : []),
    { value: 'ark', label: 'The Ark itself' },
  ]
}

function sourceOptions(chosen: string, { sources, plugins }: AlertNames) {
  const label = ({ source_kind, source_name, connector_kind, watched }: AlertSource) => {
    const kind = source_kind === 'bookmark' ? 'Bookmark' : kindName(plugins, connector_kind)
    const idle = source_kind === 'bookmark' ? ' (not checked)' : ' (paused)'

    return `${kind}: ${source_name}${watched ? '' : idle}`
  }

  return [
    // It may be gone, or not loaded. Then nothing else is chosen without anyone saying so.
    ...(sources.some(({ source_id }) => source_id === chosen)
      ? []
      : [{ value: chosen, label: chosen ? 'As before' : 'Choose one' }]),
    ...sources.map((source) => ({ value: source.source_id, label: label(source) })),
  ]
}

function signalOptions(form: RuleForm, choices: SignalChoice[]) {
  return [
    ...(form.kind === 'ark'
      ? []
      : [{ value: '', label: form.kind === 'bookmark' ? 'The service' : 'The connector' }]),
    ...choices.map(({ key, label, unit }) => ({
      value: key,
      label: unit && unit !== 'days' ? `${label} (${unit})` : label,
    })),
    ...(form.signal === '' || choices.some(({ key }) => key === form.signal)
      ? []
      : [{ value: form.signal, label: `${form.signal} (not measured now)` }]),
  ]
}

interface EntityFieldProps {
  form: RuleForm
  signal: SignalChoice | undefined
  onChoose: (entity: string, custom: boolean) => void
}

/** Narrows a signal down to one of the things that it is measured of, or to some by their name. */
function EntityField({ form, signal, onChoose }: EntityFieldProps) {
  const entities = signal?.entities ?? []

  if (form.kind === 'ark' || form.signal === '' || (entities.length === 0 && !form.entity)) {
    return null
  }

  const custom = isCustom(form, signal)

  return (
    <>
      <SelectField
        label="Of which"
        value={custom ? PATTERN : form.entity}
        onChange={({ currentTarget: { value } }) =>
          value === PATTERN ? onChoose(form.entity, true) : onChoose(value, false)
        }
        options={[
          { value: '', label: 'All of them' },
          ...entities.map(({ entity, label }) => ({ value: entity, label })),
          { value: PATTERN, label: 'Those with a name like…' },
        ]}
      />
      {custom && (
        <Field
          label="Name"
          value={form.entity}
          onChange={({ currentTarget }) => onChoose(currentTarget.value, true)}
          placeholder="pve-*"
          hint="* is anything. Empty is all of them."
          maxLength={200}
          autoComplete="off"
          spellCheck={false}
        />
      )}
    </>
  )
}

interface ConditionProps {
  form: RuleForm
  signal: SignalChoice | undefined
  onForm: (form: RuleForm) => void
  onChange: (changes: Partial<RuleForm>) => void
}

/** When the rule fires. */
function Condition({ form, signal, onForm, onChange }: ConditionProps) {
  const types = [...new Set([...ruleTypes(form, signal), form.type])]
  const whole = form.signal === ''

  return (
    <fieldset className="grid grid-cols-[minmax(0,1fr)] gap-3 rounded-(--radius) border border-border p-4">
      <legend className="px-1 text-sm">When it fires</legend>
      {types.length > 1 && (
        <SelectField
          label="Fires when"
          value={form.type}
          onChange={({ currentTarget: { value } }) => isType(value) && onChange({ type: value })}
          options={types.map((type) => ({
            value: type,
            label: type === 'status' && whole ? 'It is down' : TYPE_LABELS[type],
          }))}
        />
      )}
      <ConditionFields form={form} signal={signal} onForm={onForm} onChange={onChange} />
    </fieldset>
  )
}

const Hint = ({ children }: { children: ReactNode }) => (
  <p className="text-xs text-muted-foreground">{children}</p>
)

function ConditionFields({ form, signal, onForm, onChange }: ConditionProps) {
  switch (form.type) {
    case 'threshold':
      return <Threshold form={form} signal={signal} onForm={onForm} onChange={onChange} />
    case 'expiry':
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label="Days before the end"
            type="number"
            min={1}
            max={365}
            value={form.days ?? DEFAULT_DAYS}
            onChange={({ currentTarget }) => onChange({ days: currentTarget.value })}
            hint={[
              signal && describeCurrent(signal, form.entity)?.replace('Now', 'Left now:'),
              'It is said again 7, 3 and 1 days before.',
            ]
              .filter(Boolean)
              .join('. ')}
            required
          />
        </div>
      )
    case 'no_data':
      return <Hint>Nothing was heard for three times as long as usual.</Hint>
    case 'assertion':
      return (
        <Hint>
          An answer is not as a bookmark expects it. What that is, such as a text or a status, is
          set in the bookmark.
        </Hint>
      )
    case 'ark_event':
      return <Hint>At once, each time that it happens. There is no end to tell of.</Hint>
    case 'status':
      return form.signal === '' ? (
        <Statuses form={form} onChange={onChange} />
      ) : (
        <Hint>This is not so any more: {signal?.label ?? form.signal}.</Hint>
      )
  }
}

const STATUSES: { value: string; label: string; statuses: RuleForm['statuses'] }[] = [
  { value: 'error', label: 'Down', statuses: ['error'] },
  { value: 'degraded,error', label: 'Down or degraded', statuses: ['degraded', 'error'] },
  { value: 'degraded', label: 'Degraded, but not down', statuses: ['degraded'] },
]

function Statuses({ form, onChange }: Pick<ConditionProps, 'form' | 'onChange'>) {
  return (
    <SelectField
      label="What is bad"
      value={form.statuses?.length ? form.statuses.toSorted().join() : 'error'}
      onChange={({ currentTarget }) =>
        onChange({
          statuses: STATUSES.find(({ value }) => value === currentTarget.value)?.statuses ?? null,
        })
      }
      options={STATUSES}
    />
  )
}

function Threshold({ form, signal, onForm, onChange }: ConditionProps) {
  const unit = signal?.unit ?? ''
  const suffix = unit ? ` (${unit})` : ''
  const current = signal && describeCurrent(signal, form.entity)
  const rising = isRising(form.op)

  return (
    <>
      <div className="grid gap-4 sm:grid-cols-3">
        <SelectField
          label="The value is"
          value={form.op}
          onChange={({ currentTarget: { value } }) =>
            isOp(value) && onForm(chooseOp(form, value, signal))
          }
          options={Object.entries(OP_LABELS).map(([value, label]) => ({ value, label }))}
        />
        <Field
          label={`Fires at${suffix}`}
          type="number"
          step="any"
          value={form.fire}
          onChange={({ currentTarget }) => onForm(enterFire(form, currentTarget.value, unit))}
          required
        />
        <Field
          label={`Over at${suffix}`}
          type="number"
          step="any"
          value={form.clear}
          placeholder={form.fire}
          onChange={({ currentTarget }) =>
            onChange({ clear: currentTarget.value, clearAuto: false, fireAuto: false })
          }
        />
      </div>
      <Hint>
        {current && <b className="font-medium text-foreground">{current}. </b>}
        Once it fires, it is over when the value is {rising ? 'below' : 'above'} the second one, so
        that a value that goes up and down around the first does not fire again and again.
      </Hint>
    </>
  )
}

interface ChannelsProps {
  channels: AlertChannelBody[] | null
  chosen: string[]
  onChange: (chosen: string[]) => void
}

function Channels({ channels, chosen, onChange }: ChannelsProps) {
  return (
    <fieldset className="grid gap-2">
      <legend className="mb-1.5 text-sm">Where it goes</legend>
      {channels && channels.length > 0 && (
        <div className="flex flex-wrap gap-x-5 gap-y-2">
          {channels.map((channel) => (
            <label key={channel.id} className="flex min-w-0 items-center gap-2 text-sm">
              <input
                type="checkbox"
                className="lein-check"
                checked={chosen.includes(channel.id)}
                onChange={({ currentTarget }) =>
                  onChange(
                    currentTarget.checked
                      ? [...chosen, channel.id]
                      : chosen.filter((id) => id !== channel.id),
                  )
                }
              />
              <span className="min-w-0 break-words">
                {channel.name}
                {!isReachable(channel) && (
                  <span className="text-muted-foreground">
                    {channel.enabled ? ' (not linked)' : ' (off)'}
                  </span>
                )}
              </span>
            </label>
          ))}
        </div>
      )}
      <Hint>{channelsHint(channels, chosen)}</Hint>
    </fieldset>
  )
}

function channelsHint(channels: AlertChannelBody[] | null, chosen: string[]): string {
  if (!channels) {
    return 'The channels could not be loaded. Where it goes stays as it is.'
  }

  if (channels.length === 0) {
    return 'There are no channels yet. Until there is one, what fires is only shown on this page.'
  }

  return chosen.length === 0
    ? 'None is chosen, so it goes to every channel that is on, also to those that you add later.'
    : 'It goes to the chosen ones alone.'
}

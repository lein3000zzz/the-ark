import { Bell, BellOff, FlaskConical, Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'

import type { AlertChannelBody, AlertRuleBody } from '~/api/client'
import { describeCondition, describeScope, mutedWords, type AlertNames } from '~/lib/alert-words'
import {
  isMuted,
  ruleState,
  settingsOfRule,
  type AlertsData,
  type AlertsPart,
  type RuleState,
} from '~/lib/alerts'

import { DeleteDialog, Failure, IconAction, LoadFailure, SeverityChip, Toggle } from './parts'
import { RuleTestDialog } from './rule-test'
import { StarterPack } from './starter-pack'
import { useAct } from './use-act'

const MUTE_MINUTES = 60

interface RulesTabProps {
  data: AlertsData
  names: AlertNames
  /** The time in milliseconds. */
  now: number
  onReload: (parts: AlertsPart[]) => void
  onNew: () => void
  onEdit: (id: string) => void
}

type Asked = { what: 'test' | 'delete'; rule: AlertRuleBody } | null

/** What there are alerts about. */
export function RulesTab({ data, names, now, onReload, onNew, onEdit }: RulesTabProps) {
  const { rules, pack, connectors, channels } = data
  const [asked, setAsked] = useState<Asked>(null)
  const changed = () => onReload(['rules', 'pack', 'firing'])

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      {pack ? (
        <StarterPack pack={pack} connectors={connectors} onChanged={changed} />
      ) : (
        <LoadFailure what="The starter pack" onRetry={() => onReload(['pack'])} />
      )}

      <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="rules-title">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="rules-title" className="font-medium">
            Rules
          </h2>
          <button type="button" className="lein-button lein-button-small" onClick={onNew}>
            <Plus size={13} aria-hidden />
            Create rule
          </button>
        </div>
        {!rules && <LoadFailure what="The rules" onRetry={() => onReload(['rules'])} />}
        {rules?.length === 0 && (
          <div className="lein-notice">
            <b>There are no rules yet</b>
            Turn on what you want of the starter pack, or create a rule of your own.
          </div>
        )}
        {rules && rules.length > 0 && (
          // A table where there is room for one, and a card for each rule where there is not.
          <table className="lein-table max-lg:block">
            <thead className="max-lg:hidden">
              <tr>
                <th scope="col">On</th>
                <th scope="col">Rule</th>
                <th scope="col">Severity</th>
                <th scope="col">Channels</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody className="max-lg:grid max-lg:grid-cols-[minmax(0,1fr)] max-lg:gap-3">
              {rules.map((rule) => (
                <Rule
                  key={rule.id}
                  rule={rule}
                  names={names}
                  channels={channels?.channels ?? null}
                  now={now}
                  onEdit={() => onEdit(rule.id)}
                  onAsk={(what) => setAsked({ what, rule })}
                  onChanged={changed}
                />
              ))}
            </tbody>
          </table>
        )}
      </section>

      {asked?.what === 'test' && (
        <RuleTestDialog rule={asked.rule} onClose={() => setAsked(null)} />
      )}
      {asked?.what === 'delete' && (
        <DeleteDialog
          what="rule"
          id={asked.rule.id}
          name={asked.rule.name}
          onClose={() => setAsked(null)}
          onDone={changed}
        />
      )}
    </div>
  )
}

const STATES: Record<RuleState, { label: string; className: string }> = {
  off: { label: 'Off', className: '' },
  muted: { label: 'Muted', className: 'border-dashed' },
  firing: { label: 'Firing', className: 'border-destructive text-destructive' },
  pending: { label: 'Pending', className: 'border-dashed border-destructive text-destructive' },
  ok: { label: 'OK', className: 'lein-chip-strong lein-chip-live' },
}

/** Where a rule goes, by name. */
export function channelNames(ids: string[], channels: AlertChannelBody[] | null): string {
  if (ids.length === 0) {
    return 'Every channel'
  }

  return channels
    ? ids.map((id) => channels.find((channel) => channel.id === id)?.name ?? 'Gone').join(', ')
    : `${ids.length} chosen`
}

const CELL = 'max-lg:border-0! max-lg:p-0!'

interface RuleProps {
  rule: AlertRuleBody
  names: AlertNames
  channels: AlertChannelBody[] | null
  now: number
  onEdit: () => void
  onAsk: (what: 'test' | 'delete') => void
  onChanged: () => void
}

function Rule({ rule, names, channels, now, onEdit, onAsk, onChanged }: RuleProps) {
  const { busy, failure, act } = useAct(onChanged)
  const { id, name, enabled, severity, firing, pending } = rule
  const state = ruleState(rule, now)
  const muted = isMuted(rule, now)
  const params = { path: { id } }

  return (
    <tr className="max-lg:flex max-lg:flex-wrap max-lg:items-center max-lg:gap-x-3 max-lg:gap-y-2 max-lg:rounded-(--radius) max-lg:border max-lg:border-border max-lg:p-4">
      <td className={CELL}>
        <Toggle
          label={`${name} is turned on`}
          checked={enabled}
          busy={busy}
          onToggle={() =>
            void act((client) =>
              client.PUT('/api/v1/alerts/rules/{id}', {
                params,
                body: { ...settingsOfRule(rule), enabled: !enabled },
              }),
            )
          }
        />
      </td>
      <td className={`${CELL} max-lg:min-w-0 max-lg:flex-1 max-lg:basis-3/4`}>
        <span className="font-medium break-words">{name}</span>
        <span className="block text-xs break-words text-muted-foreground">
          {describeScope(rule, names)}: {describeCondition(rule, names)}
        </span>
        <Failure text={failure} />
      </td>
      <td className={CELL}>
        <SeverityChip severity={severity} quiet />
      </td>
      <td className={`${CELL} text-xs break-words text-muted-foreground max-lg:min-w-0`}>
        <span className="lg:hidden">To: </span>
        {channelNames(rule.channel_ids, channels)}
      </td>
      <td className={CELL}>
        <span
          className={`lein-chip shrink-0 ${STATES[state].className}`}
          title={mutedWords(rule, now) || undefined}
        >
          {STATES[state].label}
          {state === 'firing' && firing > 1 && ` ${firing}`}
          {state === 'pending' && pending > 1 && ` ${pending}`}
        </span>
        {state === 'muted' && (
          <span className="mt-1 block text-xs text-muted-foreground">
            {mutedWords(rule, now).replace('Muted ', '')}
            {firing > 0 && `, ${firing} firing`}
          </span>
        )}
      </td>
      <td className={`${CELL} max-lg:ml-auto`}>
        <span className="flex justify-end gap-1">
          <IconAction label={`Edit ${name}`} onClick={onEdit}>
            <Pencil size={13} aria-hidden />
          </IconAction>
          <IconAction label={`Test ${name}`} onClick={() => onAsk('test')}>
            <FlaskConical size={13} aria-hidden />
          </IconAction>
          {muted ? (
            <IconAction
              label={`Unmute ${name}`}
              busy={busy}
              onClick={() =>
                void act((client) => client.DELETE('/api/v1/alerts/rules/{id}/mute', { params }))
              }
            >
              <Bell size={13} aria-hidden />
            </IconAction>
          ) : (
            <IconAction
              label={`Mute ${name} for 1 hour`}
              busy={busy}
              onClick={() =>
                void act((client) =>
                  client.POST('/api/v1/alerts/rules/{id}/mute', {
                    params,
                    body: { minutes: MUTE_MINUTES },
                  }),
                )
              }
            >
              <BellOff size={13} aria-hidden />
            </IconAction>
          )}
          <IconAction label={`Delete ${name}`} onClick={() => onAsk('delete')}>
            <Trash2 size={13} aria-hidden />
          </IconAction>
        </span>
      </td>
    </tr>
  )
}

import { useState } from 'react'

import type { AlertIncidentBody, AlertMuteBody } from '~/api/client'
import { isReachable } from '~/lib/alert-channel'
import { kindName, mutedWords, type AlertNames } from '~/lib/alert-words'
import { isMuted, type AlertHistory, type AlertsData, type AlertsPart } from '~/lib/alerts'
import { formatDateTime } from '~/lib/health'
import { formatDuration, formatSince, plural } from '~/lib/units'

import { Failure, LoadFailure, SeverityChip } from './parts'
import { useAct } from './use-act'

const HOUR = 60

export interface IncidentsTabProps {
  data: AlertsData
  names: AlertNames
  /** The time in milliseconds. */
  now: number
  onReload: (parts: AlertsPart[]) => void
  onOlder: () => Promise<void>
  /** Shows another tab. */
  onOpen: (tab: 'rules' | 'channels') => void
}

/** What is wrong now, what was, and what is kept quiet. */
export function IncidentsTab({ data, names, now, onReload, onOlder, onOpen }: IncidentsTabProps) {
  const { firing, history, rules, mutes, settings } = data
  const muted = rules?.filter((rule) => isMuted(rule, now)).map(({ id }) => id) ?? []

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      {mutes ? (
        <Mutes
          mutes={mutes.filter(({ until }) => Date.parse(until) > now)}
          names={names}
          onChanged={() => onReload(['mutes'])}
        />
      ) : (
        <LoadFailure what="What is muted" onRetry={() => onReload(['mutes'])} />
      )}
      {settings?.quiet_now && (
        <p className="text-sm text-muted-foreground">
          These are quiet hours, until {settings.quiet_hours.end} in {settings.quiet_hours.timezone}
          . Warnings wait for the summary after them.
        </p>
      )}

      <Advice data={data} onOpen={onOpen} />

      <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="firing-title">
        <h2 id="firing-title" className="font-medium">
          Going on now{firing && firing.firing_count > 0 && ` (${firing.firing_count})`}
        </h2>
        {!firing && <LoadFailure what="What is going on" onRetry={() => onReload(['firing'])} />}
        {firing?.incidents.length === 0 && (
          <div className="lein-notice">
            {!rules || rules.some(({ enabled }) => enabled)
              ? 'Nothing is wrong.'
              : 'Nobody looks: no rule is turned on.'}
          </div>
        )}
        {firing && firing.incidents.length > 0 && (
          <ul className="grid grid-cols-[minmax(0,1fr)] gap-3">
            {firing.incidents.map((incident) => (
              <Firing
                key={incident.id}
                incident={incident}
                names={names}
                now={now}
                ruleMuted={incident.rule_id !== null && muted.includes(incident.rule_id)}
                onChanged={() => onReload(['firing', 'rules'])}
              />
            ))}
          </ul>
        )}
        {firing && firing.firing_count > firing.incidents.length && (
          <p className="text-xs text-muted-foreground">
            These are the latest {firing.incidents.length} of {firing.firing_count}.
          </p>
        )}
      </section>

      <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="history-title">
        <h2 id="history-title" className="font-medium">
          History
        </h2>
        {history ? (
          <History history={history} names={names} onOlder={onOlder} />
        ) : (
          <LoadFailure what="The history" onRetry={() => onReload(['history'])} />
        )}
      </section>
    </div>
  )
}

/** What is missing before anyone is told of anything. */
function Advice({ data: { rules, channels }, onOpen }: Pick<IncidentsTabProps, 'data' | 'onOpen'>) {
  if (rules?.length === 0) {
    return (
      <div className="grid max-w-2xl justify-items-start gap-4">
        <div className="lein-notice w-full">
          <b>There are no rules yet</b>
          The starter pack has the eight that most people want, each of them one switch away.
        </div>
        <button
          type="button"
          className="lein-button lein-button-primary"
          onClick={() => onOpen('rules')}
        >
          Open the starter pack
        </button>
      </div>
    )
  }

  if (rules && channels && !channels.channels.some(isReachable)) {
    const none = channels.channels.length === 0

    return (
      <div className="grid max-w-2xl justify-items-start gap-4">
        <div className="lein-notice w-full">
          <b>{none ? 'There are no channels yet' : 'No channel is ready to send'}</b>
          What fires is shown here, and nobody is told of it.
        </div>
        <button type="button" className="lein-button" onClick={() => onOpen('channels')}>
          {none ? 'Add a channel' : 'Look at the channels'}
        </button>
      </div>
    )
  }

  return null
}

interface MutesProps {
  mutes: AlertMuteBody[]
  names: AlertNames
  onChanged: () => void
}

/** Keeps everything quiet, and lists what is. */
function Mutes({ mutes, names, onChanged }: MutesProps) {
  const { busy, failure, act } = useAct(onChanged)
  const all = mutes.find(({ scope }) => scope === 'global')
  const sources = mutes.filter(({ scope }) => scope === 'source')

  const muteAll = (minutes: number) =>
    void act((client) =>
      client.POST('/api/v1/alerts/mutes', { body: { scope: 'global', minutes } }),
    )

  return (
    <section className="lein-box grid gap-3 p-4" aria-label="Muted">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="min-w-0 text-sm" aria-live="polite">
          {all ? (
            <>
              <b className="font-medium">Muted until {formatDateTime(all.until)}.</b>{' '}
              <span className="text-muted-foreground">
                Everything is watched all the same, and nobody is told.
              </span>
            </>
          ) : (
            <span className="text-muted-foreground">Alerts are sent as they come.</span>
          )}
        </p>
        <div className="flex flex-wrap gap-2">
          {all ? (
            <Unmute mute={all} label="Unmute everything" onChanged={onChanged} />
          ) : (
            <>
              <button
                type="button"
                className="lein-button lein-button-small"
                aria-label="Mute everything for 1 hour"
                aria-busy={busy}
                onClick={() => muteAll(HOUR)}
              >
                Mute 1h
              </button>
              <button
                type="button"
                className="lein-button lein-button-small"
                aria-label="Mute everything for 8 hours"
                aria-busy={busy}
                onClick={() => muteAll(8 * HOUR)}
              >
                Mute 8h
              </button>
            </>
          )}
        </div>
      </div>
      <Failure text={failure} />
      {sources.length > 0 && (
        <ul className="grid gap-2 border-t border-border pt-3 text-sm">
          {sources.map((mute) => {
            const name =
              names.sources.find(({ source_id }) => source_id === mute.source_id)?.source_name ??
              'Something that is gone'

            return (
              <li key={mute.id} className="flex flex-wrap items-center justify-between gap-2">
                <span className="min-w-0 break-words">
                  {name}{' '}
                  <span className="text-muted-foreground">
                    is muted until {formatDateTime(mute.until)}
                  </span>
                </span>
                <Unmute mute={mute} label={`Unmute ${name}`} onChanged={onChanged} />
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}

interface UnmuteProps {
  mute: AlertMuteBody
  label: string
  onChanged: () => void
}

function Unmute({ mute: { id }, label, onChanged }: UnmuteProps) {
  const { busy, failure, act } = useAct(onChanged)

  return (
    <>
      <button
        type="button"
        className="lein-button lein-button-small"
        aria-label={label}
        aria-busy={busy}
        onClick={() =>
          void act((client) =>
            client.DELETE('/api/v1/alerts/mutes/{id}', { params: { path: { id } } }),
          )
        }
      >
        Unmute
      </button>
      <Failure text={failure} />
    </>
  )
}

/** Where it is, such as Home, or pve-2 on Home. */
function placeOf(
  { source_name, source_id, entity, entity_label }: AlertIncidentBody,
  names: AlertNames,
) {
  const kind = names.sources.find((source) => source.source_id === source_id)?.connector_kind
  const name = kind ? `${source_name} (${kindName(names.plugins, kind)})` : source_name
  const thing = entity_label || entity

  return thing && thing !== source_name ? `${thing} on ${name}` : name
}

interface FiringProps {
  incident: AlertIncidentBody
  names: AlertNames
  now: number
  /** Whether the whole rule is muted. */
  ruleMuted: boolean
  onChanged: () => void
}

function Firing({ incident, names, now, ruleMuted, onChanged }: FiringProps) {
  const { busy, failure, act } = useAct(onChanged)
  const { id, rule_id, rule_name, severity, summary, detail, started_at } = incident
  const own = isMuted(incident, now)
  const muted = own || ruleMuted

  const mute = (length: { minutes: number } | { until_recovered: true }) =>
    void act((client) =>
      client.POST('/api/v1/alerts/rules/{id}/mute', {
        params: { path: { id: rule_id! } },
        body: { ...length, incident_id: id },
      }),
    )

  return (
    <li className={`lein-notice ${muted ? '' : 'lein-notice-danger'}`}>
      <div className="flex flex-wrap items-center gap-2">
        <SeverityChip severity={severity} quiet={muted} />
        <b className="min-w-0 font-medium break-words text-foreground">{summary}</b>
        <span className="text-xs tabular-nums" title={formatDateTime(started_at)}>
          {formatSince(started_at, now)}
        </span>
      </div>
      {detail && <p className="break-words text-foreground">{detail}</p>}
      <div className="mt-1 flex flex-wrap items-center justify-between gap-2">
        <p className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-xs break-words">
          <span>{placeOf(incident, names)}</span>
          <span>since {formatDateTime(started_at)}</span>
          <span>Rule: {rule_name}</span>
          {muted && (
            <span className="text-foreground">
              {own ? mutedWords(incident, now) : 'The rule is muted'}
            </span>
          )}
        </p>
        {rule_id && (
          <div className="flex flex-wrap gap-2">
            {muted ? (
              <button
                type="button"
                className="lein-button lein-button-small"
                aria-label={`Unmute ${rule_name}`}
                title="Ends every mute of this rule"
                aria-busy={busy}
                onClick={() =>
                  void act((client) =>
                    client.DELETE('/api/v1/alerts/rules/{id}/mute', {
                      params: { path: { id: rule_id } },
                    }),
                  )
                }
              >
                Unmute
              </button>
            ) : (
              <>
                <button
                  type="button"
                  className="lein-button lein-button-small"
                  aria-label={`Mute for 1 hour: ${summary}`}
                  aria-busy={busy}
                  onClick={() => mute({ minutes: HOUR })}
                >
                  Mute 1h
                </button>
                <button
                  type="button"
                  className="lein-button lein-button-small"
                  aria-label={`Mute until recovered: ${summary}`}
                  aria-busy={busy}
                  onClick={() => mute({ until_recovered: true })}
                >
                  Until recovered
                </button>
              </>
            )}
          </div>
        )}
      </div>
      <Failure text={failure} />
    </li>
  )
}

interface HistoryProps {
  history: AlertHistory
  names: AlertNames
  onOlder: () => Promise<void>
}

function History({ history: { incidents, more, failed }, names, onOlder }: HistoryProps) {
  const [busy, setBusy] = useState(false)

  async function load() {
    setBusy(true)
    await onOlder()
    setBusy(false)
  }

  if (incidents.length === 0) {
    return <div className="lein-notice">Nothing has been wrong so far.</div>
  }

  return (
    <>
      <ul className="lein-box divide-y divide-border px-4 text-sm">
        {incidents.map((incident) => (
          <Past key={incident.id} incident={incident} place={placeOf(incident, names)} />
        ))}
      </ul>
      {failed && (
        <div className="lein-notice lein-notice-danger" role="alert">
          The older ones could not be loaded. Try again.
        </div>
      )}
      {more && (
        <button
          type="button"
          className="lein-button justify-self-center"
          aria-busy={busy}
          onClick={() => !busy && void load()}
        >
          Load more
        </button>
      )}
      <p className="sr-only" aria-live="polite">
        {plural(incidents.length, 'incident')} shown
      </p>
    </>
  )
}

function Past({ incident, place }: { incident: AlertIncidentBody; place: string }) {
  const { severity, summary, detail, rule_name, started_at, resolved_at } = incident
  const seconds = resolved_at ? (Date.parse(resolved_at) - Date.parse(started_at)) / 1000 : 0

  return (
    <li className="grid gap-1 py-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:gap-x-4">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <SeverityChip severity={severity} quiet />
        <span className="min-w-0 break-words">{summary}</span>
      </div>
      <p className="text-xs text-muted-foreground tabular-nums sm:text-right">
        {formatDateTime(started_at)}
        {/* What only happened is over as soon as it began. */}
        {seconds > 0 && ` · for ${formatDuration(seconds)}`}
      </p>
      <p className="min-w-0 text-xs break-words text-muted-foreground sm:col-span-2">
        {[place, rule_name, detail].filter(Boolean).join(' · ')}
      </p>
    </li>
  )
}

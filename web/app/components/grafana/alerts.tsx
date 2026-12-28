import { useEffect, useRef } from 'react'

import { ExternalLink } from '~/components/external-link'
import type { GrafanaAlert, GrafanaRuleProblem, GrafanaSummary } from '~/lib/grafana'
import { formatDateTime } from '~/lib/health'
import { formatSince, plural } from '~/lib/units'

interface AlertsProps {
  alerts: GrafanaAlert[]
  problems: GrafanaRuleProblem[]
  summary: GrafanaSummary
  /** The time in milliseconds. */
  now: number
  /** The name of the alert that a link led to. */
  focused: string | null
}

/** What fires, and what is about to. */
export function Alerts({ alerts, problems, summary, now, focused }: AlertsProps) {
  const target = useRef<HTMLLIElement>(null)
  const first = alerts.find(({ name }) => name === focused)

  // Once for each link, and not with every new measurement.
  useEffect(() => {
    if (focused) {
      target.current?.scrollIntoView({ block: 'center' })
    }
  }, [focused])

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="alerts-title">
      <div className="flex flex-wrap items-baseline justify-between gap-3">
        <h2 id="alerts-title" className="font-medium">
          Alerts
        </h2>
        <p className="text-xs text-muted-foreground">{countsOf(summary)}</p>
      </div>
      {alerts.length === 0 ? (
        <div className="lein-notice">
          {summary.alerts_firing === null
            ? 'Nobody knows whether something fires.'
            : summary.alerts_pending === null
              ? 'Nothing fires. Whether something is about to is not known.'
              : 'Nothing fires, and nothing is about to.'}
        </div>
      ) : (
        <ul className="grid gap-3">
          {alerts.map((alert, index) => (
            <li
              // Two alerts of one rule may have the same labels, such as none.
              // oxlint-disable-next-line react/no-array-index-key
              key={`${alert.rule_uid} ${alert.name} ${index}`}
              ref={alert === first ? target : undefined}
              aria-current={alert.name === focused || undefined}
              className={`lein-notice ${alert.state === 'firing' ? 'lein-notice-danger' : ''} ${
                alert.name === focused ? 'outline-2 outline-neon' : ''
              }`}
            >
              <Alert alert={alert} now={now} />
            </li>
          ))}
        </ul>
      )}
      {problems.length > 0 && (
        <details className="lein-fold text-sm">
          <summary>{plural(problems.length, 'rule')} without a result</summary>
          <ul className="grid gap-2 pt-3">
            {problems.map(({ name, health, message, rule_url }) => (
              <li key={`${rule_url} ${name}`} className="grid gap-0.5">
                <span className="flex flex-wrap items-center gap-2">
                  <ExternalLink to={rule_url}>{name}</ExternalLink>
                  <span className="lein-chip">{health === 'nodata' ? 'No data' : 'Error'}</span>
                </span>
                {message && (
                  <span className="text-xs break-words text-muted-foreground">{message}</span>
                )}
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  )
}

function countsOf(summary: GrafanaSummary): string {
  const { alerts_total, alerts_normal, alerts_nodata, alerts_error } = summary

  return [
    alerts_total !== null && plural(alerts_total, 'rule'),
    alerts_normal !== null && `${alerts_normal} normal`,
    alerts_nodata && `${alerts_nodata} without data`,
    alerts_error && `${alerts_error} with an error`,
  ]
    .filter(Boolean)
    .join(' · ')
}

const REASONS: Record<string, string> = {
  nodata: 'No data',
  error: 'Error',
  recovering: 'Recovering',
}

function Alert({ alert, now }: { alert: GrafanaAlert; now: number }) {
  const { name, state, reason, labels, summary, folder, active_since, silenced } = alert
  const firing = state === 'firing'
  const since = formatSince(active_since, now)

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <b className={`font-medium ${firing ? 'text-destructive' : 'text-foreground'}`}>{name}</b>
        <span className={`lein-chip ${firing ? 'border-destructive text-destructive' : ''}`}>
          {firing ? 'Firing' : 'Pending'}
        </span>
        {reason && <span className="lein-chip">{REASONS[reason] ?? reason}</span>}
        {silenced && <span className="lein-chip">Silenced</span>}
        {since && active_since && (
          <span className="text-xs tabular-nums" title={formatDateTime(active_since)}>
            {since}
          </span>
        )}
      </div>
      {summary && <p className="break-words text-foreground">{summary}</p>}
      <ul className="mt-1 flex flex-wrap gap-1" aria-label={`Labels of ${name}`}>
        {Object.entries(labels).map(([label, value]) => (
          <li key={label} className="lein-chip max-w-full break-all">
            {label}={value}
          </li>
        ))}
      </ul>
      <p className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs">
        {folder && <span>{folder}</span>}
        {alert.rule_url && <ExternalLink to={alert.rule_url}>Rule</ExternalLink>}
        {alert.silence_url && !silenced && (
          <ExternalLink to={alert.silence_url}>Silence</ExternalLink>
        )}
      </p>
    </>
  )
}

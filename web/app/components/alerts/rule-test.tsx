import { useCallback } from 'react'

import { attempt, type Outcome } from '~/api/attempt'
import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type AlertReading,
  type AlertRuleBody,
  type AlertRuleTest,
} from '~/api/client'
import { Dialog } from '~/components/dialog'
import { StateChip } from '~/components/state-chip'
import { formatReading } from '~/lib/alert-signals'
import { formatDateTime } from '~/lib/health'
import { useLoaded } from '~/lib/use-loaded'

/** Says what a stored rule sees now, without telling anyone else. */
export function RuleTestDialog({ rule, onClose }: { rule: AlertRuleBody; onClose: () => void }) {
  const { id, name } = rule
  const load = useCallback(
    (): Promise<Outcome<AlertRuleTest>> =>
      attempt(
        createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/alerts/rules/{id}/test', {
          params: { path: { id } },
        }),
      ),
    [id],
  )
  const { data, failure, busy, again } = useLoaded(load, null)

  return (
    <Dialog title={`Test ${name}`} wide onClose={onClose}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-live="polite" aria-busy={busy}>
          {failure && (
            <div className="lein-notice lein-notice-danger">
              <b>The rule could not be tested</b>
              {failure}
            </div>
          )}
          {data && <TestResult test={data} event={rule.rule_type === 'ark_event'} />}
          {!data && !failure && (
            <p className="text-sm text-muted-foreground">Looking at the latest measurements…</p>
          )}
        </div>
        <div className="flex flex-wrap justify-end gap-2">
          <button
            type="button"
            className="lein-button"
            aria-busy={busy}
            onClick={() => !busy && again(null)}
          >
            Test again
          </button>
          <button type="button" className="lein-button lein-button-primary" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  )
}

interface TestResultProps {
  test: AlertRuleTest
  /** Whether the rule is about something that happens, of which there is nothing to see. */
  event: boolean
}

export function TestResult({ test: { would_fire, readings }, event }: TestResultProps) {
  if (event) {
    return (
      <div className="lein-notice">
        <b>There is nothing to look at</b>
        This rule waits for something to happen. It fires at once when it does.
      </div>
    )
  }

  if (readings.length === 0) {
    return (
      <div className="lein-notice">
        <b>The rule sees nothing</b>
        Nothing that it is about was measured yet, or its name does not match.
      </div>
    )
  }

  const bad = readings.filter((reading) => reading.bad)

  return (
    <>
      <div className={`lein-notice ${would_fire ? 'lein-notice-danger' : ''}`}>
        <b>{would_fire ? 'It would fire' : 'It would not fire'}</b>
        {would_fire
          ? `${bad.length} of ${readings.length} are bad now. It fires once that lasts for its hold time.`
          : 'Nothing that it looks at is bad now.'}{' '}
        Nothing was sent.
      </div>
      <ul className="divide-y divide-border text-sm">
        {[...bad, ...readings.filter((reading) => !reading.bad)].map((reading) => (
          <Reading key={`${reading.source_id} ${reading.entity}`} reading={reading} />
        ))}
      </ul>
    </>
  )
}

function Reading({ reading }: { reading: AlertReading }) {
  const { source_name, entity, entity_label, signal_label, unit, value, status, bad, text, at } =
    reading
  const thing = entity_label || entity
  // A state is 1 or 0, which the words say already.
  const state = unit === '' && (value === 0 || value === 1) && signal_label.includes(' is ')

  return (
    <li className="grid gap-1 py-2.5 sm:grid-cols-[minmax(0,1fr)_auto] sm:gap-x-4">
      <span className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="min-w-0 break-words">
          {thing ? `${thing} on ${source_name}` : source_name}
        </span>
        {!signal_label && <StateChip status={status} />}
      </span>
      <span className={`tabular-nums ${bad ? 'text-destructive' : ''}`}>
        {signal_label && value !== null && !state && `${formatReading(value, unit)} · `}
        {bad ? 'Bad' : 'Fine'}
      </span>
      <span className="text-xs break-words text-muted-foreground sm:col-span-2">
        {[bad ? text : signal_label, `measured ${formatDateTime(at)}`].filter(Boolean).join(' · ')}
      </span>
    </li>
  )
}

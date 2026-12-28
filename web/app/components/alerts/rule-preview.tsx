import type { AlertPreview, AlertRuleSettings } from '~/api/client'
import { useRulePreview } from '~/lib/alert-preview'
import { PREVIEW_EVENTS } from '~/lib/alert-words'
import { formatDateTime } from '~/lib/health'
import { plural } from '~/lib/units'

/** How many of the latest events are listed. */
const SHOWN = 6

interface RulePreviewProps {
  /** The rule as it is entered, or null while something is missing. */
  rule: AlertRuleSettings | null
}

/** What the rule would have said lately, had it been there. */
export function RulePreview({ rule }: RulePreviewProps) {
  const { asked, outcome, busy, ask } = useRulePreview(rule)

  if (rule?.rule_type === 'ark_event') {
    return (
      <p className="lein-notice">
        There is no preview of what happens to The Ark itself, as there are no measurements of it.
      </p>
    )
  }

  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-label="Preview">
      <div className="flex flex-wrap items-center gap-3">
        <button
          type="button"
          className="lein-button lein-button-small"
          aria-busy={busy}
          disabled={!rule}
          onClick={ask}
        >
          Preview last 7 days
        </button>
        <span className="text-xs text-muted-foreground">
          {asked
            ? 'It follows what you change above.'
            : 'Goes through what was measured. Nothing is sent.'}
        </span>
      </div>
      <div
        className={busy && outcome ? 'opacity-60' : undefined}
        aria-live="polite"
        aria-busy={busy}
      >
        {asked && !outcome && busy && <p className="lein-notice">Going through the last 7 days…</p>}
        {outcome?.ok && <PreviewResult preview={outcome.data} />}
        {outcome && !outcome.ok && (
          <div className="lein-notice lein-notice-danger">
            <b>There is no preview</b>
            {outcome.message}
          </div>
        )}
      </div>
    </section>
  )
}

export function PreviewResult({ preview }: { preview: AlertPreview }) {
  const { fire_count, sample_events, evaluated_snapshots, sources, since, truncated } = preview
  const latest = sample_events.slice(0, SHOWN)

  if (evaluated_snapshots === 0) {
    return (
      <div className="lein-notice">
        <b>There is nothing to go through yet</b>
        {truncated
          ? 'There was no time for it.'
          : 'Nothing that the rule is about was measured in the last 7 days.'}
      </div>
    )
  }

  return (
    <div className="lein-notice">
      <b>
        {fire_count === 0
          ? 'It would not have fired'
          : `It would have fired ${fire_count === 1 ? 'once' : `${fire_count} times`}`}
      </b>
      <span>
        {plural(evaluated_snapshots, 'measurement')} of {plural(sources, 'source')} since{' '}
        {formatDateTime(since)}.
        {truncated && ' There was no time for all of them, so there may be more.'}
      </span>
      {latest.length > 0 && (
        <ul className="mt-2 grid gap-1.5 text-xs" aria-label="The latest events">
          {latest.map(({ at, event, source, title }) => (
            <li
              key={`${at} ${event} ${source} ${title}`}
              className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5"
            >
              <span className="whitespace-nowrap tabular-nums">{formatDateTime(at)}</span>
              <span className={event === 'fire' ? 'text-destructive' : 'text-foreground'}>
                {PREVIEW_EVENTS[event]}
              </span>
              <span className="min-w-0 break-words text-foreground">
                {title.includes(source) ? title : `${title} (${source})`}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

import type { HealthReport } from '~/api/client'
import { describeHealth, formatLatency, formatTime } from '~/lib/health'

import { StatusChip } from './status-chip'

/** The health of the installation in one small box, for other pages to show. */
export function HealthWidget({ health }: { health: HealthReport | null }) {
  const view = describeHealth(health)

  return (
    <section className="lein-box grid gap-3 p-4" aria-label="The Ark health">
      <header className="flex items-center justify-between gap-3">
        <h1 className="text-sm font-medium">The Ark</h1>
        {/* Only the state is announced, not every new time. */}
        <output>
          <StatusChip health={view} />
        </output>
      </header>
      {health ? (
        <dl className="lein-facts">
          <div>
            <dt>Database</dt>
            <dd>
              {health.database.status === 'up' ? formatLatency(health.database.latencyMs) : 'Down'}
            </dd>
          </div>
          <div>
            <dt>Checked</dt>
            <dd>
              <time dateTime={health.timestamp}>{formatTime(health.timestamp)}</time>
            </dd>
          </div>
        </dl>
      ) : (
        <p className="text-sm text-muted-foreground">{view.detail}</p>
      )}
    </section>
  )
}

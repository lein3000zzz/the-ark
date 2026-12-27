import { useEffect } from 'react'

import { createBrowserClient, fetchHealth, type MetaReport, type HealthReport } from '~/api/client'
import { StatusChip } from '~/components/status-chip'
import { describeHealth, formatLatency, formatTime } from '~/lib/health'
import type { LiveState } from '~/lib/live'
import { useLiveState } from '~/lib/use-events'
import { useRefreshable } from '~/lib/use-refreshable'

const REFRESH_MS = 15_000

const LIVE_LABELS: Record<LiveState, string> = {
  connecting: 'Connecting',
  live: 'Connected',
  offline: 'Reconnecting',
}

const refetch = () => fetchHealth(createBrowserClient())

interface SystemHealthProps {
  health: HealthReport | null
  installation: MetaReport | null
}

export function SystemHealth({ health: loaded, installation }: SystemHealthProps) {
  const { value: health, refresh } = useRefreshable(loaded, refetch)
  const live = useLiveState()
  const view = describeHealth(health)

  useEffect(() => {
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') {
        void refresh()
      }
    }, REFRESH_MS)

    return () => clearInterval(timer)
  }, [refresh])

  return (
    <div className="grid gap-3">
      {/* Only the state is announced, not every new time. */}
      <output>
        <StatusChip health={view} />
      </output>
      {view.state !== 'ok' && (
        <div className="lein-notice lein-notice-danger" role="alert">
          {view.detail}
        </div>
      )}
      <dl className="lein-facts">
        <div>
          <dt>Database</dt>
          <dd>
            {health
              ? health.database.status === 'up'
                ? formatLatency(health.database.latencyMs)
                : 'Down'
              : 'Unknown'}
          </dd>
        </div>
        <div>
          <dt>Live updates</dt>
          <dd>{LIVE_LABELS[live]}</dd>
        </div>
        <div>
          <dt>Version</dt>
          <dd>
            {installation?.version ?? '–'}
            {installation?.commit && (
              <>
                {' '}
                <code className="lein-code text-muted-foreground">
                  {installation.commit.slice(0, 7)}
                </code>
              </>
            )}
          </dd>
        </div>
        <div>
          <dt>Checked</dt>
          <dd>
            {health ? <time dateTime={health.timestamp}>{formatTime(health.timestamp)}</time> : '–'}
          </dd>
        </div>
      </dl>
    </div>
  )
}

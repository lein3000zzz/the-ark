import { ArrowUpCircle } from 'lucide-react'
import { useEffect } from 'react'
import { Link } from 'react-router'

import {
  createBrowserClient,
  fetchHealth,
  type HealthReport,
  type MetaReport,
  type UpdateReport,
  type WidgetBody,
} from '~/api/client'
import { StatusChip } from '~/components/status-chip'
import { describeHealth, formatLatency, formatTime } from '~/lib/health'
import type { LiveState } from '~/lib/live'
import { standingOf, UPDATES_PATH } from '~/lib/updates'
import { useLiveState } from '~/lib/use-events'
import { useRefreshable } from '~/lib/use-refreshable'
import { useUpdateReport } from '~/lib/use-update-report'
import { displayOf } from '~/lib/widget-config'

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
  /** What was chosen for the widget. Without it, it looks as a new one does. */
  config?: WidgetBody['config']
}

export function SystemHealth({ health: loaded, installation, config }: SystemHealthProps) {
  const { density, settings } = displayOf('system_health', config)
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
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      {/* Only the state is announced, not every new time. */}
      <div className="flex flex-wrap items-center gap-2">
        <output>
          <StatusChip health={view} />
        </output>
        {settings.show_updates && <NewRelease />}
      </div>
      {view.state !== 'ok' && (
        <div className="lein-notice lein-notice-danger" role="alert">
          {view.detail}
        </div>
      )}
      <dl className="lein-facts empty:hidden">
        {settings.show_db_latency && (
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
        )}
        {density !== 'compact' && (
          <div>
            <dt>Live updates</dt>
            <dd>{LIVE_LABELS[live]}</dd>
          </div>
        )}
        {settings.show_version && (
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
        )}
        {density !== 'compact' && (
          <div>
            <dt>Checked</dt>
            <dd>
              {health ? (
                <time dateTime={health.timestamp}>{formatTime(health.timestamp)}</time>
              ) : (
                '–'
              )}
            </dd>
          </div>
        )}
      </dl>
    </div>
  )
}

const NewRelease = () => <UpdatePill report={useUpdateReport()} />

/** Leads to the newer version, if there is one. */
export function UpdatePill({ report }: { report: UpdateReport | null }) {
  return (
    report?.latest &&
    standingOf(report) === 'available' && (
      <Link
        to={UPDATES_PATH}
        className="lein-chip lein-chip-strong hover:text-neon focus-visible:outline-2 focus-visible:outline-neon"
      >
        <ArrowUpCircle size={12} className="shrink-0 text-neon" aria-hidden />
        Update to v{report.latest.version}
      </Link>
    )
  )
}

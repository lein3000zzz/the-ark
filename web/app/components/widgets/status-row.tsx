import type { ReactNode } from 'react'

import { StateChip } from '~/components/state-chip'
import { formatLatency } from '~/lib/health'
import { webAddress } from '~/lib/links'

import {
  Buttons,
  CertificateChip,
  Checks,
  Icon,
  isProbed,
  Uptime,
  useProbe,
  type BookmarkProps,
} from './bookmark-parts'

/**
 * A service on the status board. With enough room, each number has a place of its own, so that the
 * rows line up. Otherwise they follow one another below the name, and those not known are left out.
 */
export function StatusRow({
  bookmark,
  settings,
  now,
  onEdit,
  onHistory,
  onProbed,
  children,
}: BookmarkProps) {
  const { busy, failure, probe } = useProbe(bookmark.id, onProbed)
  const { title, description, last, recent, uptime_24h_pct: uptime } = bookmark
  const probed = isProbed(bookmark)

  return (
    <li className="grid grid-cols-[minmax(0,1fr)] gap-1 py-2.5 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 @2xl:flex-nowrap">
        <div className="flex min-w-0 grow basis-full items-center gap-3 @2xl:basis-0">
          <Icon icon={bookmark.icon} title={title} />
          <div className="min-w-0 flex-1">
            <a
              href={webAddress(bookmark.url)}
              target="_blank"
              rel="noreferrer"
              className="block truncate text-sm font-medium underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-neon"
            >
              {title}
            </a>
            {settings.show_descriptions && description && (
              <p className="truncate text-xs text-muted-foreground" title={description}>
                {description}
              </p>
            )}
          </div>
          {probed && <StateChip status={last?.status ?? 'unknown'} />}
        </div>
        <Place width="@2xl:w-9" title="HTTP status">
          {last?.http_status}
        </Place>
        {settings.show_uptime && (
          <Place width="@2xl:w-14">
            {probed && uptime !== undefined && <Uptime percent={uptime} />}
          </Place>
        )}
        {settings.show_tls && (
          <Place width="@2xl:w-24">
            {probed && last?.tls_expires_at && (
              <CertificateChip expires={last.tls_expires_at} now={now} />
            )}
          </Place>
        )}
        {settings.show_latency && (
          <Place width="@2xl:w-14" title="Latency">
            {probed && last?.latency_ms != null && formatLatency(last.latency_ms)}
          </Place>
        )}
        {settings.show_sparklines && (
          <div className="w-28 shrink-0 empty:hidden @2xl:empty:block">
            {probed && <Checks recent={recent} />}
          </div>
        )}
        <div className="ml-auto flex shrink-0 gap-0.5">
          <Buttons
            bookmark={bookmark}
            busy={busy}
            onProbe={() => void probe()}
            onEdit={onEdit}
            onHistory={onHistory}
          >
            {children}
          </Buttons>
        </div>
      </div>
      {probed && last?.reason && (
        <p className="text-xs break-words text-destructive">{last.reason}</p>
      )}
      {failure && (
        <p className="text-xs text-destructive" role="alert">
          {failure}
        </p>
      )}
    </li>
  )
}

interface PlaceProps {
  width: string
  title?: string
  children: ReactNode
}

/** Where a number goes. It keeps its room on a wide board, also when there is none. */
function Place({ width, title, children }: PlaceProps) {
  return (
    <div
      className={`shrink-0 text-xs text-muted-foreground tabular-nums empty:hidden @2xl:text-end @2xl:empty:block ${width}`}
      title={title}
    >
      {children}
    </div>
  )
}

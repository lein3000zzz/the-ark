import type { ReactNode } from 'react'

import type { EmbedView } from '~/api/client'
import { ExternalLink } from '~/components/external-link'
import { StateChip } from '~/components/state-chip'
import { formatLatency, formatTime } from '~/lib/health'

import { pluginContent } from './plugin-content'
import { Trend } from './trend'

type Part<Name extends keyof EmbedView> = NonNullable<EmbedView[Name]>

/**
 * An embed in one small box: what the API lets strangers know, and nothing around it. While the
 * API does not answer, it says so, as what is shown may be long over.
 */
export function EmbedCard({ view, lost = false }: { view: EmbedView; lost?: boolean }) {
  const { title, status, updated_at } = view

  return (
    <section
      className="lein-box grid grid-cols-[minmax(0,1fr)] gap-4 p-4"
      aria-labelledby="embed-title"
    >
      <header className="flex items-center justify-between gap-3">
        <h1 id="embed-title" className="min-w-0 truncate text-sm font-medium" title={title}>
          {title}
        </h1>
        {/* Only the state is announced, not every new number. */}
        <output>
          <StateChip status={lost ? 'unknown' : status} />
        </output>
      </header>
      {lost && (
        <p className="text-xs text-destructive">The Ark does not answer. This was the last.</p>
      )}
      {contentOf(view) ?? <p className="text-sm text-muted-foreground">{explain(status)}</p>}
      {updated_at && (
        <p className="text-xs text-muted-foreground">
          Updated at <time dateTime={updated_at}>{formatTime(updated_at)}</time>
        </p>
      )}
    </section>
  )
}

/** In place of an embed that is not there. It does not say whether there ever was one. */
export function EmbedMissing({ gone }: { gone: boolean }) {
  return (
    <section className="lein-box grid gap-1 p-4" aria-label="The Ark">
      <h1 className="text-sm font-medium">{gone ? 'Not available' : 'No answer'}</h1>
      <p className="text-sm text-muted-foreground">
        {gone ? 'There is no widget at this address.' : 'This widget comes back by itself.'}
      </p>
    </section>
  )
}

const explain = (status: EmbedView['status']): string =>
  status === 'error' ? 'There was no answer the last time.' : 'Nothing is known yet.'

function contentOf(view: EmbedView): ReactNode {
  if (view.system_health) {
    return <Health health={view.system_health} />
  }

  if (view.bookmarks) {
    return <Bookmarks bookmarks={view.bookmarks} alone={view.kind === 'bookmark_status'} />
  }

  return pluginContent(view)
}

function Health({ health }: { health: Part<'system_health'> }) {
  return (
    <dl className="lein-facts">
      <div>
        <dt>Database</dt>
        <dd>{health.database === 'up' ? 'Up' : 'Down'}</dd>
      </div>
    </dl>
  )
}

function Bookmarks({ bookmarks, alone }: { bookmarks: Part<'bookmarks'>; alone: boolean }) {
  const { items, total, up, checked } = bookmarks

  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">There are no bookmarks.</p>
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      {!alone && checked > 0 && (
        <p className="text-sm tabular-nums">
          {up} of {checked} up
        </p>
      )}
      <ul className="divide-y divide-border">
        {items.map((item, index) => (
          // Two bookmarks can have the same title, and they come in their order.
          // oxlint-disable-next-line react/no-array-index-key
          <li key={`${item.title} ${index}`} className="grid gap-2 py-3 first:pt-0 last:pb-0">
            <Bookmark bookmark={item} alone={alone} />
          </li>
        ))}
      </ul>
      {total > items.length && (
        <p className="text-xs text-muted-foreground">And {total - items.length} more.</p>
      )}
    </div>
  )
}

function Bookmark({
  bookmark: { title, status, latency_ms, availability_pct, times, latencies, url },
  alone,
}: {
  bookmark: Part<'bookmarks'>['items'][number]
  alone: boolean
}) {
  const facts = [
    latency_ms !== null && formatLatency(latency_ms),
    // As it comes: rounded up to 100 it would hide an outage.
    availability_pct !== null && `${availability_pct}% of the last checks answered`,
  ].filter(Boolean)

  return (
    <>
      <div className="flex items-center justify-between gap-3">
        <span className="min-w-0 truncate text-sm">
          {url ? <ExternalLink to={url}>{title}</ExternalLink> : title}
        </span>
        {/* A single one has its state at the top. */}
        {!alone && status !== 'unknown' && <StateChip status={status} />}
      </div>
      {facts.length > 0 && (
        <p className="text-xs text-muted-foreground tabular-nums">{facts.join(' · ')}</p>
      )}
      <Trend label="Latency" times={times} values={latencies} />
    </>
  )
}

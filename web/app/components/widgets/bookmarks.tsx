import { ArrowLeft, ArrowRight, Plus } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'

import { createBrowserClient, type BookmarkBody, type WidgetBody } from '~/api/client'
import { AlertBell } from '~/components/alert-bell'
import { StateChip } from '~/components/state-chip'
import { formatLatency, formatTime } from '~/lib/health'
import { webAddress } from '~/lib/links'
import { groupBookmarks } from '~/lib/overview'
import { useApi } from '~/lib/use-api'
import { useArrangement } from '~/lib/use-arrangement'
import { useNow } from '~/lib/use-now'
import { displayOf } from '~/lib/widget-config'

import { BookmarkDialog } from './bookmark-dialog'
import {
  Buttons,
  CertificateChip,
  Checks,
  Icon,
  IconButton,
  isProbed,
  Reason,
  Uptime,
  useProbe,
  type BookmarkProps,
} from './bookmark-parts'
import { HistoryDialog } from './history-dialog'
import { StatusRow } from './status-row'

interface BookmarksProps {
  bookmarks: BookmarkBody[] | null
  /** The only group to show, or nothing for all of them. */
  group?: string
  /** What was chosen for the widget. Without it, it looks as a new one does. */
  config?: WidgetBody['config']
  /** Whether the overview is being rearranged, and the bookmarks with it. */
  editing: boolean
  /** Loads the bookmarks again, and waits until they are there. */
  onChanged: () => Promise<void>
}

type Open = { what: 'new' } | { what: 'edit' | 'history'; id: string } | null

export function Bookmarks({ bookmarks: saved, group, config, editing, onChanged }: BookmarksProps) {
  const [open, setOpen] = useState<Open>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const { run } = useApi()
  const box = useRef<HTMLDivElement>(null)
  const focused = useRef<string | null>(null)
  const { shown: order, save } = useArrangement(
    useMemo(() => saved?.map(({ id }) => id) ?? [], [saved]),
    async (ids) => {
      const outcome = await run(() =>
        createBrowserClient().POST('/api/v1/bookmarks/reorder', {
          body: { items: ids.map((id) => ({ id })) },
        }),
      )

      setFailure(outcome && !outcome.ok ? outcome.message : null)
    },
    onChanged,
  )

  const now = useNow(lastCheck(saved ?? []))
  const { settings } = displayOf('bookmarks', config)
  const board = settings.layout === 'status'
  const Item = board ? StatusRow : Card

  // A card that is moved loses the focus.
  useEffect(() => {
    if (focused.current) {
      box.current?.querySelector<HTMLElement>(focused.current)?.focus()
      focused.current = null
    }
  })

  if (!saved) {
    return <p className="text-sm text-muted-foreground">The bookmarks could not be loaded.</p>
  }

  // Those that came since the order was changed follow at the end.
  const bookmarks = saved.toSorted((a, b) => placeOf(order, a.id) - placeOf(order, b.id))
  const all = groupBookmarks(bookmarks)
  const shown = group ? all.filter(([name]) => name === group) : all
  const selected = open && 'id' in open && bookmarks.find(({ id }) => id === open.id)

  /** Changes places with the bookmark before or after it in its group. */
  function swap(bookmark: BookmarkBody, neighbour: BookmarkBody | undefined, control: string) {
    if (!neighbour) {
      return
    }

    focused.current = `[data-control="${control}-${bookmark.id}"]`
    void save(
      bookmarks.map(({ id }) =>
        id === bookmark.id ? neighbour.id : id === neighbour.id ? bookmark.id : id,
      ),
    )
  }

  return (
    <div ref={box} className="grid grid-cols-[minmax(0,1fr)] gap-5">
      {failure && (
        <div className="lein-notice lein-notice-danger" role="alert">
          {failure}
        </div>
      )}
      {shown.map(([name, entries]) => (
        <section key={name} className="grid grid-cols-[minmax(0,1fr)] gap-2" aria-label={name}>
          {!group && <h3 className="text-xs text-muted-foreground">{name}</h3>}
          {/* As many columns as the widget has room for, however wide it is. */}
          <ul
            className={
              board
                ? '@container divide-y divide-border'
                : 'grid grid-cols-[repeat(auto-fill,minmax(min(100%,14rem),1fr))] gap-3'
            }
          >
            {entries.map((bookmark, index) => (
              <Item
                key={bookmark.id}
                bookmark={bookmark}
                settings={settings}
                now={now}
                onEdit={() => setOpen({ what: 'edit', id: bookmark.id })}
                onHistory={() => setOpen({ what: 'history', id: bookmark.id })}
                onProbed={() => void onChanged()}
              >
                {editing ? (
                  <>
                    <IconButton
                      label={`Move ${bookmark.title} back`}
                      control={`back-${bookmark.id}`}
                      disabled={index === 0}
                      onClick={() => swap(bookmark, entries[index - 1], 'back')}
                    >
                      <ArrowLeft size={13} aria-hidden />
                    </IconButton>
                    <IconButton
                      label={`Move ${bookmark.title} on`}
                      control={`on-${bookmark.id}`}
                      disabled={index === entries.length - 1}
                      onClick={() => swap(bookmark, entries[index + 1], 'on')}
                    >
                      <ArrowRight size={13} aria-hidden />
                    </IconButton>
                  </>
                ) : (
                  // Nothing is ever heard of one that is not checked.
                  isProbed(bookmark) && (
                    <AlertBell
                      name={bookmark.title}
                      prefill={{ source_kind: 'bookmark', source_id: bookmark.id }}
                    />
                  )
                )}
              </Item>
            ))}
          </ul>
        </section>
      ))}
      {shown.length === 0 && (
        <p className="text-sm text-muted-foreground">
          {group
            ? `There are no bookmarks in ${group}.`
            : 'Links to your services go here, with a look at whether each is up.'}
        </p>
      )}
      <button
        type="button"
        className="lein-button lein-button-small justify-self-start"
        onClick={() => setOpen({ what: 'new' })}
      >
        <Plus size={13} aria-hidden />
        Add bookmark
      </button>
      {open?.what === 'new' && (
        <BookmarkDialog
          bookmark={null}
          group={group}
          groups={all.map(([name]) => name)}
          onClose={() => setOpen(null)}
          onSaved={() => void onChanged()}
        />
      )}
      {open?.what === 'edit' && selected && (
        <BookmarkDialog
          bookmark={selected}
          groups={all.map(([name]) => name)}
          onClose={() => setOpen(null)}
          onSaved={() => void onChanged()}
        />
      )}
      {open?.what === 'history' && selected && (
        <HistoryDialog bookmark={selected} onClose={() => setOpen(null)} />
      )}
    </div>
  )
}

function placeOf(order: string[], id: string): number {
  const place = order.indexOf(id)

  return place < 0 ? order.length : place
}

/** When anything was last checked. What is shown of a certificate goes by it at first. */
const lastCheck = (bookmarks: BookmarkBody[]): string =>
  bookmarks
    .flatMap(({ last }) => (last ? [last.checked_at] : []))
    .reduce(
      (latest, at) => (Date.parse(at) > Date.parse(latest) ? at : latest),
      '1970-01-01T00:00:00Z',
    )

function Card({ bookmark, settings, now, onEdit, onHistory, onProbed, children }: BookmarkProps) {
  const { busy, failure, probe } = useProbe(bookmark.id, onProbed)
  const { title, description, last, recent, uptime_24h_pct: uptime } = bookmark
  const probed = isProbed(bookmark)

  return (
    <li className="relative grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-2 rounded-(--radius) border border-border p-3 hover:border-muted-foreground">
      <div className="flex items-start gap-3">
        <Icon icon={bookmark.icon} title={title} />
        <div className="min-w-0 flex-1">
          {/* The whole card is the link, apart from the buttons, which lie above it. */}
          <a
            href={webAddress(bookmark.url)}
            target="_blank"
            rel="noreferrer"
            className="block truncate text-sm font-medium outline-none after:absolute after:inset-0 focus-visible:after:outline-2 focus-visible:after:outline-neon"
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
      {probed && (
        <>
          {settings.show_latency && (
            <p className="text-xs text-muted-foreground">
              {last?.latency_ms != null && (
                <span className="text-foreground">{formatLatency(last.latency_ms)}</span>
              )}
              {last?.latency_ms != null && ' · '}
              {last ? `checked at ${formatTime(last.checked_at)}` : 'Not checked yet'}
            </p>
          )}
          {(settings.show_uptime || settings.show_tls) && (
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground empty:hidden">
              {settings.show_uptime && uptime !== undefined && (
                <span>
                  <Uptime percent={uptime} />
                  <span aria-hidden> in 24 h</span>
                </span>
              )}
              {settings.show_tls && <CertificateChip expires={last?.tls_expires_at} now={now} />}
            </p>
          )}
          <Reason last={last} />
          {settings.show_sparklines && <Checks recent={recent} />}
        </>
      )}
      {failure && (
        <p className="text-xs text-destructive" role="alert">
          {failure}
        </p>
      )}
      <div className="relative z-1 flex flex-wrap gap-1 justify-self-start">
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
    </li>
  )
}

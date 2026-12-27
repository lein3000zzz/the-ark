import { ArrowLeft, ArrowRight, ChartLine, Pencil, Plus, RefreshCw } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { createBrowserClient, PROBE_TIMEOUT_MS, type BookmarkBody } from '~/api/client'
import { Sparkline } from '~/components/charts/sparkline'
import { StateChip } from '~/components/state-chip'
import { formatLatency, formatTime } from '~/lib/health'
import { webAddress } from '~/lib/links'
import { groupBookmarks } from '~/lib/overview'
import { useApi } from '~/lib/use-api'
import { useArrangement } from '~/lib/use-arrangement'
import { useLiveState } from '~/lib/use-events'

import { BookmarkDialog } from './bookmark-dialog'
import { HistoryDialog } from './history-dialog'

interface BookmarksProps {
  bookmarks: BookmarkBody[] | null
  /** The only group to show, or nothing for all of them. */
  group?: string
  /** Whether the overview is being rearranged, and the bookmarks with it. */
  editing: boolean
  /** Loads the bookmarks again, and waits until they are there. */
  onChanged: () => Promise<void>
}

type Open = { what: 'new' } | { what: 'edit' | 'history'; id: string } | null

export function Bookmarks({ bookmarks: saved, group, editing, onChanged }: BookmarksProps) {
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
    <div ref={box} className="grid gap-5">
      {failure && (
        <div className="lein-notice lein-notice-danger" role="alert">
          {failure}
        </div>
      )}
      {shown.map(([name, entries]) => (
        <section key={name} className="grid gap-2" aria-label={name}>
          {!group && <h3 className="text-xs text-muted-foreground">{name}</h3>}
          {/* As many columns as the widget has room for, however wide it is. */}
          <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,14rem),1fr))] gap-3">
            {entries.map((bookmark, index) => (
              <Card
                key={bookmark.id}
                bookmark={bookmark}
                onEdit={() => setOpen({ what: 'edit', id: bookmark.id })}
                onHistory={() => setOpen({ what: 'history', id: bookmark.id })}
                onProbed={() => void onChanged()}
              >
                {editing && (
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
                )}
              </Card>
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

interface CardProps {
  bookmark: BookmarkBody
  onEdit: () => void
  onHistory: () => void
  onProbed: () => void
  children: ReactNode
}

function Card({ bookmark, onEdit, onHistory, onProbed, children }: CardProps) {
  const live = useLiveState()
  const { busy, run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)
  const { title, description, last, recent } = bookmark
  const probed = bookmark.probe.type !== 'none'
  const line = useMemo(
    () => ({
      times: recent.map(({ at }) => Date.parse(at) / 1000),
      values: recent.map(({ latency_ms }) => latency_ms),
    }),
    [recent],
  )

  async function probe() {
    const outcome = await run(() =>
      createBrowserClient(PROBE_TIMEOUT_MS).POST('/api/v1/bookmarks/{id}/probe', {
        params: { path: { id: bookmark.id } },
      }),
    )

    setFailure(outcome && !outcome.ok ? outcome.message : null)

    // The result comes with the live events, as that of every other probe does.
    if (outcome?.ok && live !== 'live') {
      onProbed()
    }
  }

  return (
    <li className="relative grid content-start gap-2 rounded-(--radius) border border-border p-3 hover:border-muted-foreground">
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
          {description && (
            <p className="truncate text-xs text-muted-foreground" title={description}>
              {description}
            </p>
          )}
        </div>
        {probed && <StateChip status={last?.status ?? 'unknown'} />}
      </div>
      {probed && (
        <>
          <p className="text-xs text-muted-foreground">
            {last?.latency_ms != null && (
              <span className="text-foreground">{formatLatency(last.latency_ms)}</span>
            )}
            {last?.latency_ms != null && ' · '}
            {last ? `checked at ${formatTime(last.checked_at)}` : 'Not checked yet'}
          </p>
          {last?.reason && <p className="text-xs break-words text-destructive">{last.reason}</p>}
          {line.times.length > 1 && (
            <Sparkline data={line} label={`Latency of the last ${line.times.length} checks`} />
          )}
        </>
      )}
      {failure && (
        <p className="text-xs text-destructive" role="alert">
          {failure}
        </p>
      )}
      <div className="relative z-1 flex flex-wrap gap-1 justify-self-start">
        {children}
        {probed && (
          <>
            <IconButton label={`Check ${title} now`} busy={busy} onClick={() => void probe()}>
              <RefreshCw size={13} aria-hidden />
            </IconButton>
            <IconButton label={`Latency of ${title} over time`} onClick={onHistory}>
              <ChartLine size={13} aria-hidden />
            </IconButton>
          </>
        )}
        <IconButton label={`Edit ${title}`} onClick={onEdit}>
          <Pencil size={13} aria-hidden />
        </IconButton>
      </div>
    </li>
  )
}

function Icon({ icon, title }: { icon: string; title: string }) {
  const picture = webAddress(icon)

  return (
    <span className="grid size-8 shrink-0 place-items-center overflow-hidden text-lg" aria-hidden>
      {picture ? (
        <img src={picture} alt="" className="size-7 object-contain" referrerPolicy="no-referrer" />
      ) : (
        <span className="max-w-full truncate">{icon || title.slice(0, 1).toUpperCase()}</span>
      )}
    </span>
  )
}

interface IconButtonProps {
  label: string
  busy?: boolean
  /** Shown as not possible now. It keeps the focus, which a disabled button would lose. */
  disabled?: boolean
  /** A name to find the button by, for giving the focus back to it. */
  control?: string
  onClick: () => void
  children: ReactNode
}

function IconButton({ label, busy, disabled, control, onClick, children }: IconButtonProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-quiet lein-button-icon lein-button-small"
      aria-label={label}
      title={label}
      aria-busy={busy}
      aria-disabled={disabled}
      data-control={control}
      onClick={onClick}
    >
      {!busy && children}
    </button>
  )
}

import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  GripVertical,
  Minus,
  Move,
  Pencil,
  Plus,
  Share2,
} from 'lucide-react'
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { Link } from 'react-router'

import { createBrowserClient, type WidgetBody } from '~/api/client'
import { AlertBell } from '~/components/alert-bell'
import {
  compactUp,
  GRID_GAP_PX,
  itemOf,
  mobileOrder,
  nudge,
  placesOf,
  ROW_UNIT_PX,
  rowsOf,
  sameLayout,
  type GridItem,
  type GridRect,
  type Nudge,
} from '~/lib/grid'
import { usePlugins } from '~/lib/plugins-context'
import { useApi } from '~/lib/use-api'
import { useArrangement } from '~/lib/use-arrangement'
import { useGlide } from '~/lib/use-glide'
import { useGridGesture } from '~/lib/use-grid-gesture'
import { alertOfWidget } from '~/lib/widget-alert'

/** The empty rows below the widgets while they are arranged. */
const SPARE_ROWS = 2

interface WidgetGridProps {
  widgets: WidgetBody[]
  editing: boolean
  render: (widget: WidgetBody) => ReactNode
  onEdit: (widget: WidgetBody) => void
  /** Where a widget can be put on another page, or null if it cannot. */
  shareAt: (widget: WidgetBody) => string | null
  /** Loads the widgets again, after they were stored in another order or could not be. */
  reload: () => Promise<void>
}

/** For the stylesheet, which has a grid only where there is room for one. */
const cellStyle = ({ x, y, w, h }: GridRect) =>
  ({ '--column': `${x + 1} / span ${w}`, '--row': `${y + 1} / span ${h}` }) as CSSProperties

/**
 * The widgets in twelve columns, or one below the other on a narrow screen. While editing, they can
 * be moved by their headers and resized by their corners, or both from the keyboard.
 */
export function WidgetGrid({ widgets, editing, render, onEdit, shareAt, reload }: WidgetGridProps) {
  const { run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)
  const saved = useMemo(() => widgets.map(itemOf), [widgets])
  const { shown, save } = useArrangement(
    saved,
    async (layout) => {
      const outcome = await run(() =>
        createBrowserClient().POST('/api/v1/widgets/reorder', {
          body: { items: placesOf(layout) },
        }),
      )

      setFailure(outcome && !outcome.ok ? outcome.message : null)
    },
    reload,
  )
  const [arranged, setArranged] = useState<string | null>(null)
  const [said, setSaid] = useState('')
  const grid = useRef<HTMLDivElement>(null)
  const focused = useRef<string | null>(null)
  const panel = useId()

  // A widget that was added or removed since is not in what is being saved.
  const items = saved.map((item) => shown.find(({ id }) => id === item.id) ?? item)
  const { gesture, handle } = useGridGesture({
    grid,
    items,
    active: editing,
    onDrop: arrange,
    onRelease: (id, offset) => shift(id, offset),
  })
  const shift = useGlide(grid, editing, gesture?.id)

  // An element that is moved loses the focus, which would end a series of steps by keyboard.
  useEffect(() => {
    if (focused.current) {
      grid.current?.querySelector<HTMLElement>(focused.current)?.focus()
      focused.current = null
    }
  })

  function arrange(layout: readonly GridItem[]) {
    // What was removed during a drag is no longer known to the API, which would take none of it.
    const known = layout.filter(({ id }) => items.some((item) => item.id === id))
    const next = known.length < layout.length ? compactUp(known) : known

    if (!sameLayout(next, items)) {
      void save(next)
    }
  }

  function step(widget: WidgetBody, by: Nudge) {
    const layout = nudge(items, widget.id, by)
    const place = layout.find(({ id }) => id === widget.id)

    if (place) {
      setSaid(`${widget.title}: ${describe(place)}`)
    }

    arrange(layout)
  }

  /** The arrow keys on a handle. The handle keeps the focus, wherever its widget goes. */
  function onArrow(event: KeyboardEvent, widget: WidgetBody, steps: Record<string, Nudge>) {
    const by = steps[event.key]

    if (by) {
      event.preventDefault()
      // Without a step nothing is moved, and nothing has to be given back.
      if (nudge(items, widget.id, by) !== items) {
        focused.current = `[data-control="${event.currentTarget.getAttribute('data-control')}"]`
      }

      step(widget, by)
    }
  }

  const layout = gesture?.layout ?? items
  const ghost = gesture && layout.find(({ id }) => id === gesture.id)
  // Nothing changes places on the page during a gesture, as that would end it.
  const order = mobileOrder(gesture?.origin ?? items)
  const rows = Math.max(rowsOf(layout), rowsOf(items)) + SPARE_ROWS
  const chosen = widgets.find(({ id }) => id === arranged)

  return (
    <>
      <output className="sr-only">{said}</output>
      {failure && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>The layout was not saved</b>
          {failure}
        </div>
      )}
      <div
        ref={grid}
        className="widget-grid"
        data-editing={editing || undefined}
        style={
          {
            '--row-unit': `${ROW_UNIT_PX}px`,
            '--grid-gap': `${GRID_GAP_PX}px`,
            '--rows': rows,
          } as CSSProperties
        }
      >
        {order.map(({ id }) => {
          const widget = widgets.find((one) => one.id === id)
          const held = gesture?.id === id
          // The card that is held is drawn from where it was, and the ghost is where it goes.
          const place = (held ? gesture.origin : layout).find((one) => one.id === id)

          return (
            widget &&
            place && (
              <section
                key={id}
                id={`widget-${id}`}
                data-card={id}
                data-held={held || undefined}
                aria-labelledby={`widget-${id}-title`}
                className="widget-card lein-box lein-fade scroll-mt-5"
                style={cellStyle(place)}
              >
                <header
                  className={`widget-header ${
                    editing
                      ? 'select-none lg:cursor-grab lg:touch-none lg:active:cursor-grabbing'
                      : ''
                  }`}
                  {...(editing && handle('move', id))}
                >
                  <h2
                    id={`widget-${id}-title`}
                    className="flex min-w-0 items-center gap-2 font-medium"
                  >
                    {editing && (
                      <GripVertical
                        size={16}
                        className="-ml-1 shrink-0 text-muted-foreground max-lg:hidden"
                        aria-hidden
                      />
                    )}
                    <span className="truncate" title={widget.title}>
                      {widget.title}
                    </span>
                  </h2>
                  {editing ? (
                    <div className="flex gap-1.5">
                      <button
                        type="button"
                        className={`${ICON} max-lg:hidden`}
                        popoverTarget={panel}
                        data-control={`move-${id}`}
                        aria-label={`Arrange ${widget.title}`}
                        title="Arrange: the arrow keys move it"
                        onClick={() => {
                          // The button then opens it here, rather than closing it there.
                          if (arranged !== id) {
                            document.getElementById(panel)?.hidePopover()
                          }

                          setArranged(id)
                        }}
                        onKeyDown={(event) => onArrow(event, widget, MOVE_KEYS)}
                      >
                        <Move size={13} aria-hidden />
                      </button>
                      <button
                        type="button"
                        className={ICON}
                        aria-label={`Edit ${widget.title}`}
                        title="Edit"
                        onClick={() => onEdit(widget)}
                      >
                        <Pencil size={13} aria-hidden />
                      </button>
                    </div>
                  ) : (
                    <div className="flex shrink-0 gap-0.5">
                      <WidgetBell widget={widget} />
                      <ShareLink title={widget.title} to={shareAt(widget)} />
                    </div>
                  )}
                </header>
                <div className="widget-body">{render(widget)}</div>
                {editing && (
                  <button
                    type="button"
                    className="widget-resize"
                    data-control={`size-${id}`}
                    aria-label={`Resize ${widget.title}`}
                    title="Drag to resize, or use the arrow keys"
                    onKeyDown={(event) => onArrow(event, widget, SIZE_KEYS)}
                    {...handle('resize', id)}
                  />
                )}
                {held && gesture.kind === 'resize' && ghost && (
                  <span className="lein-chip lein-chip-strong absolute right-7 bottom-2 z-2 bg-card tabular-nums">
                    {ghost.w} × {ghost.h}
                  </span>
                )}
              </section>
            )
          )
        })}
        {ghost && <div className="widget-ghost" style={cellStyle(ghost)} aria-hidden />}
      </div>
      {editing && (
        <Panel
          id={panel}
          title={chosen?.title ?? ''}
          items={items}
          place={items.find(({ id }) => id === arranged)}
          onStep={(by) => chosen && step(chosen, by)}
        />
      )}
    </>
  )
}

const ICON = 'lein-button lein-button-icon lein-button-small'

const MOVE_KEYS: Record<string, Nudge> = {
  ArrowLeft: 'left',
  ArrowRight: 'right',
  ArrowUp: 'up',
  ArrowDown: 'down',
}

const SIZE_KEYS: Record<string, Nudge> = {
  ArrowLeft: 'narrower',
  ArrowRight: 'wider',
  ArrowUp: 'shorter',
  ArrowDown: 'taller',
}

const describe = ({ x, y, w, h }: GridRect) =>
  `column ${x + 1}, row ${y + 1}, ${w} wide and ${h} high`

function WidgetBell({ widget }: { widget: WidgetBody }) {
  const alert = alertOfWidget(widget, usePlugins())

  return alert && <AlertBell {...alert} />
}

function ShareLink({ title, to }: { title: string; to: string | null }) {
  return (
    to && (
      <Link
        to={to}
        className="lein-button lein-button-quiet lein-button-icon lein-button-small shrink-0"
        aria-label={`Share or embed ${title}`}
        title="Share / Embed"
      >
        <Share2 size={13} aria-hidden />
      </Link>
    )
  )
}

/**
 * Keeps the panel where it opened. Its button goes along with the widget, and the panel would go
 * along with that, away from the pointer that is on one of its steps.
 */
function pin(panel: HTMLElement) {
  const { left, top } = panel.getBoundingClientRect()

  Object.assign(panel.style, { inset: 'auto', left: `${left}px`, top: `${top}px`, margin: '0' })
  panel.style.setProperty('position-area', 'none')
  panel.style.setProperty('position-try-fallbacks', 'none')
}

interface PanelProps {
  id: string
  title: string
  items: GridItem[]
  /** Where the widget is that this is about, once there is one. */
  place: GridItem | undefined
  onStep: (by: Nudge) => void
}

/**
 * Every step as a button, for whoever does not drag. There is one for all widgets, outside of them:
 * a widget that goes elsewhere would close it.
 */
function Panel({ id, title, items, place, onStep }: PanelProps) {
  const button = (by: Nudge, label: string, icon: ReactNode) => {
    // Not disabled, as that would take the focus away.
    const stuck = !place || nudge(items, place.id, by) === items

    return (
      <button
        type="button"
        className={ICON}
        aria-label={label}
        title={label}
        aria-disabled={stuck}
        onClick={() => !stuck && onStep(by)}
      >
        {icon}
      </button>
    )
  }

  return (
    <fieldset
      id={id}
      popover="auto"
      className="popover"
      aria-label={`Arrange ${title}`}
      onBeforeToggle={({ newState, currentTarget }) =>
        newState === 'open' && currentTarget.removeAttribute('style')
      }
      onToggle={({ newState, currentTarget }) => newState === 'open' && pin(currentTarget)}
    >
      <p className="mb-3 max-w-52 truncate text-sm font-medium">{title}</p>
      <div className="grid grid-cols-[auto_auto] items-center gap-x-6 gap-y-3 text-sm">
        <span className="text-muted-foreground">Move</span>
        <span className="flex gap-1.5">
          {button('left', 'Move left', <ArrowLeft size={13} aria-hidden />)}
          {button('up', 'Move up', <ArrowUp size={13} aria-hidden />)}
          {button('down', 'Move down', <ArrowDown size={13} aria-hidden />)}
          {button('right', 'Move right', <ArrowRight size={13} aria-hidden />)}
        </span>
        <span className="text-muted-foreground">Width</span>
        <span className="flex items-center gap-1.5">
          {button('narrower', 'Narrower', <Minus size={13} aria-hidden />)}
          <span className="w-8 text-center tabular-nums">{place?.w}</span>
          {button('wider', 'Wider', <Plus size={13} aria-hidden />)}
        </span>
        <span className="text-muted-foreground">Height</span>
        <span className="flex items-center gap-1.5">
          {button('shorter', 'Shorter', <Minus size={13} aria-hidden />)}
          <span className="w-8 text-center tabular-nums">{place?.h}</span>
          {button('taller', 'Taller', <Plus size={13} aria-hidden />)}
        </span>
      </div>
    </fieldset>
  )
}

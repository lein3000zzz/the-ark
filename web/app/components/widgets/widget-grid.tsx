import { ArrowLeft, ArrowRight, GripVertical, Pencil, Share2 } from 'lucide-react'
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { Link } from 'react-router'

import { createBrowserClient, type WidgetBody } from '~/api/client'
import { move, placesOf, resize, SPAN_CLASSES, SPANS } from '~/lib/layout'
import { useApi } from '~/lib/use-api'
import { useArrangement } from '~/lib/use-arrangement'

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

/** The widgets in four columns. While editing, they can be moved and resized. */
export function WidgetGrid({ widgets, editing, render, onEdit, shareAt, reload }: WidgetGridProps) {
  const { run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)
  const { shown, preview, save } = useArrangement(
    widgets,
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
  const [dragged, setDragged] = useState<string | null>(null)
  const [said, setSaid] = useState('')
  const grid = useRef<HTMLDivElement>(null)
  const focused = useRef<string | null>(null)
  // The widget under the pointer that the dragged one has given way to or taken the place of.
  const passed = useRef<string | null>(null)

  // An element that is moved loses the focus, which would end a series of moves by keyboard.
  useEffect(() => {
    if (focused.current) {
      grid.current?.querySelector<HTMLElement>(focused.current)?.focus()
      focused.current = null
    }
  })

  function arrange(layout: WidgetBody[], widget: WidgetBody, control: string) {
    const place = layout.findIndex(({ id }) => id === widget.id)
    const width = layout[place]?.col_span ?? widget.col_span

    focused.current = `[data-control="${control}-${widget.id}"]`
    setSaid(
      `${widget.title}: place ${place + 1} of ${layout.length}, ${width} ${width === 1 ? 'column' : 'columns'} wide`,
    )
    void save(layout)
  }

  /** Each widget that is reached is passed once, or it would jump back and forth. */
  function dragOver(target: WidgetBody) {
    if (!dragged || target.id === passed.current) {
      return
    }

    passed.current = target.id

    if (target.id !== dragged) {
      const from = shown.findIndex(({ id }) => id === dragged)
      const to = shown.findIndex(({ id }) => id === target.id)

      preview(move(shown, from, to))
    }
  }

  function drop(event: DragEvent) {
    if (dragged) {
      event.preventDefault()
      setDragged(null)
      void save(shown)
    }
  }

  function endDrag() {
    // Let go outside of the grid, or given up with Escape: a drop has cleared this already.
    if (dragged) {
      setDragged(null)
      preview(null)
    }
  }

  return (
    <>
      <output className="sr-only">{said}</output>
      {failure && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>The layout was not saved</b>
          {failure}
        </div>
      )}
      {/* All of it takes a drop, also between the widgets. */}
      {/* oxlint-disable-next-line jsx-a11y/no-static-element-interactions */}
      <div
        ref={grid}
        className="grid gap-5 md:grid-cols-2 xl:grid-cols-4"
        onDragOver={(event) => {
          if (dragged) {
            event.preventDefault()
          }
        }}
        onDrop={drop}
      >
        {shown.map((widget, index) => (
          // Dragging is for the pointer. The buttons do the same from the keyboard.
          // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
          <section
            key={widget.id}
            id={`widget-${widget.id}`}
            aria-labelledby={`widget-${widget.id}-title`}
            className={`lein-box lein-fade grid min-w-0 scroll-mt-5 grid-rows-[auto_1fr] gap-4 p-5 ${
              SPAN_CLASSES[widget.col_span] ?? ''
            } ${dragged === widget.id ? 'opacity-50' : ''}`}
            onDragEnter={() => dragOver(widget)}
          >
            <header className="flex flex-wrap items-center justify-between gap-2">
              <h2
                id={`widget-${widget.id}-title`}
                className="flex min-w-0 items-center gap-2 font-medium"
              >
                {editing && (
                  <span
                    className="cursor-grab text-muted-foreground"
                    title="Drag to move"
                    draggable
                    onDragStart={(event) => {
                      event.dataTransfer.effectAllowed = 'move'
                      event.dataTransfer.setData('text/plain', widget.title)

                      const box = event.currentTarget.closest('section')
                      if (box) {
                        event.dataTransfer.setDragImage(box, 20, 20)
                      }

                      passed.current = widget.id
                      setDragged(widget.id)
                    }}
                    onDragEnd={endDrag}
                  >
                    <GripVertical size={16} aria-hidden />
                  </span>
                )}
                <span className="truncate">{widget.title}</span>
              </h2>
              {!editing && <ShareLink title={widget.title} to={shareAt(widget)} />}
              {editing && (
                <Controls
                  widget={widget}
                  first={index === 0}
                  last={index === shown.length - 1}
                  onMove={(step, control) =>
                    arrange(move(shown, index, index + step), widget, control)
                  }
                  onResize={(span) =>
                    arrange(resize(shown, widget.id, span), widget, `span${span}`)
                  }
                  onEdit={() => onEdit(widget)}
                />
              )}
            </header>
            <div className="min-w-0">{render(widget)}</div>
          </section>
        ))}
      </div>
    </>
  )
}

function ShareLink({ title, to }: { title: string; to: string | null }) {
  return (
    to && (
      <Link
        to={to}
        className="lein-button lein-button-quiet lein-button-icon lein-button-small"
        aria-label={`Share or embed ${title}`}
        title="Share / Embed"
      >
        <Share2 size={13} aria-hidden />
      </Link>
    )
  )
}

interface ControlsProps {
  widget: WidgetBody
  first: boolean
  last: boolean
  onMove: (step: -1 | 1, control: string) => void
  onResize: (span: number) => void
  onEdit: () => void
}

function Controls({ widget, first, last, onMove, onResize, onEdit }: ControlsProps) {
  const { id, title } = widget
  const icon = 'lein-button lein-button-icon lein-button-small'

  return (
    <fieldset className="flex flex-wrap items-center gap-1.5" aria-label={`Layout of ${title}`}>
      {/* Not disabled at the ends, as that would take the focus away. */}
      <button
        type="button"
        className={icon}
        data-control={`left-${id}`}
        aria-label={`Move ${title} left`}
        aria-disabled={first}
        onClick={() => !first && onMove(-1, 'left')}
      >
        <ArrowLeft size={13} aria-hidden />
      </button>
      <button
        type="button"
        className={icon}
        data-control={`right-${id}`}
        aria-label={`Move ${title} right`}
        aria-disabled={last}
        onClick={() => !last && onMove(1, 'right')}
      >
        <ArrowRight size={13} aria-hidden />
      </button>
      <fieldset className="lein-choice" aria-label={`Width of ${title} in columns`}>
        {SPANS.map((span) => (
          <button
            key={span}
            type="button"
            className="px-2! py-0!"
            data-control={`span${span}-${id}`}
            aria-label={`${span} ${span === 1 ? 'column' : 'columns'}`}
            aria-pressed={widget.col_span === span}
            onClick={() => widget.col_span !== span && onResize(span)}
          >
            {span}
          </button>
        ))}
      </fieldset>
      <button type="button" className={icon} aria-label={`Edit ${title}`} onClick={onEdit}>
        <Pencil size={13} aria-hidden />
      </button>
    </fieldset>
  )
}

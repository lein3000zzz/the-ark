import { useEffect, useRef, useState, type PointerEvent } from 'react'

import {
  GRID_COLS,
  GRID_GAP_PX,
  MAX_H,
  MIN_H,
  MIN_W,
  moveItem,
  resizeItem,
  ROW_UNIT_PX,
  sameLayout,
  type GridItem,
} from './grid'

/** Where the grid has its columns. Below that, there is one and nothing to drag. */
const WIDE = '(min-width: 64rem)'
/** How far the pointer goes before a press becomes a drag. */
const THRESHOLD_PX = 4
/** How near to the top or bottom of the window the page begins to scroll, and how fast. */
const EDGE_PX = 56
const SCROLL_PX = 14

/** What is in a header, but does something of its own. */
const CONTROLS = 'a, button, input, select, textarea, label'

export interface Gesture {
  kind: 'move' | 'resize'
  id: string
  /** How everything was when it began. */
  origin: GridItem[]
  /** How everything is once it ends here. */
  layout: GridItem[]
}

interface Tracked {
  kind: Gesture['kind']
  id: string
  pointer: number
  card: HTMLElement
  origin: GridItem[]
  layout: GridItem[]
  /** Where on the page it began, and where in the window the pointer is. */
  start: { x: number; y: number }
  at: { x: number; y: number }
  size: { width: number; height: number }
  moving: boolean
  frame: number
  listeners: AbortController
}

interface GestureOptions {
  /** The grid's element, which says how wide a column is. */
  grid: { readonly current: HTMLElement | null }
  items: GridItem[]
  /** Whether anything can be dragged at the moment. */
  active: boolean
  onDrop: (layout: GridItem[]) => void
  /** Called when a card is let go, with how far it is from its cell. */
  onRelease: (id: string, offset: { x: number; y: number }) => void
}

/** A size in pixels, within so many cells. A unit is a cell and the gap after it. */
const between = (size: number, min: number, max: number, unit: number) =>
  `${Math.min(Math.max(size, min * unit - GRID_GAP_PX), max * unit - GRID_GAP_PX)}px`

/**
 * Drags and resizes the cards of the grid with a mouse, a pen or a finger. The card follows the
 * pointer by its own style, so only a step to other cells renders anything.
 */
export function useGridGesture({ grid, items, active, onDrop, onRelease }: GestureOptions) {
  const [gesture, setGesture] = useState<Gesture | null>(null)
  const tracked = useRef<Tracked | null>(null)

  useEffect(
    () => () => {
      tracked.current?.listeners.abort()
      cancelAnimationFrame(tracked.current?.frame ?? 0)
    },
    [],
  )

  function follow() {
    const now = tracked.current
    const width = grid.current?.clientWidth

    if (!now || !width) {
      return
    }

    const dx = now.at.x + window.scrollX - now.start.x
    const dy = now.at.y + window.scrollY - now.start.y

    if (!now.moving && Math.hypot(dx, dy) < THRESHOLD_PX) {
      return
    }

    const column = (width + GRID_GAP_PX) / GRID_COLS
    const row = ROW_UNIT_PX + GRID_GAP_PX
    const item = now.origin.find(({ id }) => id === now.id)!
    const columns = Math.round(dx / column)
    const rows = Math.round(dy / row)

    if (now.kind === 'move') {
      now.card.style.transform = `translate(${dx}px, ${dy}px)`
      now.layout = moveItem(now.origin, now.id, item.x + columns, item.y + rows)
    } else {
      now.card.style.width = between(now.size.width + dx, MIN_W, GRID_COLS - item.x, column)
      now.card.style.height = between(now.size.height + dy, MIN_H, MAX_H, row)
      now.layout = resizeItem(now.origin, now.id, item.w + columns, item.h + rows)
    }

    const { kind, id, origin, layout } = now

    now.moving = true
    setGesture((before) =>
      before && sameLayout(before.layout, layout) ? before : { kind, id, origin, layout },
    )
  }

  /** Scrolls for as long as the pointer is near an edge. The card follows, as on any scroll. */
  function scroll() {
    const now = tracked.current

    if (!now) {
      return
    }

    const step =
      now.at.y < EDGE_PX ? -SCROLL_PX : now.at.y > window.innerHeight - EDGE_PX ? SCROLL_PX : 0

    now.frame = 0

    if (now.moving && step !== 0) {
      window.scrollBy(0, step)
      now.frame = requestAnimationFrame(scroll)
    }
  }

  function end(keep: boolean) {
    const now = tracked.current

    if (!now) {
      return
    }

    tracked.current = null
    now.listeners.abort()
    cancelAnimationFrame(now.frame)

    if (now.moving) {
      const offset = {
        x: now.at.x + window.scrollX - now.start.x,
        y: now.at.y + window.scrollY - now.start.y,
      }

      now.card.style.transform = ''
      now.card.style.width = ''
      now.card.style.height = ''
      onRelease(now.id, now.kind === 'move' ? offset : { x: 0, y: 0 })
      setGesture(null)

      if (keep) {
        onDrop(now.layout)
      }
    }
  }

  // The card may be taken away under the pointer, or the editor closed. Neither lets the handle
  // know, as it is not on the page any more.
  useEffect(() => {
    const id = tracked.current?.id

    if (id !== undefined && (!active || !items.some((item) => item.id === id))) {
      end(false)
    }
  })

  function begin(event: PointerEvent<HTMLElement>, kind: Gesture['kind'], id: string) {
    const { target, currentTarget, pointerId, clientX: x, clientY: y } = event
    const card = currentTarget.closest('section')
    const control = target instanceof Element && target.closest(CONTROLS)

    if (
      tracked.current ||
      !card ||
      event.button !== 0 ||
      !event.isPrimary ||
      (control && control !== currentTarget) ||
      !window.matchMedia(WIDE).matches
    ) {
      return
    }

    const listeners = new AbortController()
    const options = { signal: listeners.signal }

    currentTarget.setPointerCapture(pointerId)
    window.addEventListener('scroll', follow, { ...options, passive: true })
    window.addEventListener('keydown', ({ key }) => key === 'Escape' && end(false), options)

    tracked.current = {
      kind,
      id,
      pointer: pointerId,
      card,
      origin: items,
      layout: items,
      start: { x: x + window.scrollX, y: y + window.scrollY },
      at: { x, y },
      size: { width: card.offsetWidth, height: card.offsetHeight },
      moving: false,
      frame: 0,
      listeners,
    }
  }

  const mine = (event: PointerEvent) => event.pointerId === tracked.current?.pointer

  /** What an element needs to be the handle for a card. */
  function handle(kind: Gesture['kind'], id: string) {
    return {
      onPointerDown: (event: PointerEvent<HTMLElement>) => begin(event, kind, id),
      onPointerMove(event: PointerEvent) {
        if (tracked.current && mine(event)) {
          tracked.current.at = { x: event.clientX, y: event.clientY }
          follow()

          if (!tracked.current.frame) {
            scroll()
          }
        }
      },
      onPointerUp: (event: PointerEvent) => mine(event) && end(true),
      onPointerCancel: (event: PointerEvent) => mine(event) && end(false),
      // After the others, there is nothing left to end.
      onLostPointerCapture: (event: PointerEvent) => mine(event) && end(false),
    }
  }

  return { gesture, handle }
}

import type { WidgetBody } from '~/api/client'

export const GRID_COLS = 12
export const MIN_W = 2
export const MAX_W = 12
export const MIN_H = 2
export const MAX_H = 12
/** How high a row is, and how much room there is between two cells. */
export const ROW_UNIT_PX = 80
export const GRID_GAP_PX = 16

/** The cells that something takes. The first column and the first row are 0. */
export interface GridRect {
  x: number
  y: number
  w: number
  h: number
}

export interface GridItem extends GridRect {
  id: string
}

const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max)

/** The nearest place that is within the grid, and of a size that a widget can have. */
export function clampRect<T extends GridRect>(rect: T): T {
  const w = clamp(Math.round(rect.w), MIN_W, MAX_W)
  const h = clamp(Math.round(rect.h), MIN_H, MAX_H)

  return {
    ...rect,
    x: clamp(Math.round(rect.x), 0, GRID_COLS - w),
    y: Math.max(Math.round(rect.y), 0),
    w,
    h,
  }
}

export const rectsOverlap = (a: GridRect, b: GridRect): boolean =>
  a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

/** Row by row, as one reads. */
const byPlace = (a: GridItem, b: GridItem): number =>
  a.y - b.y || a.x - b.x || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)

/** The order in a single column, on a narrow screen. */
export const mobileOrder = <T extends GridItem>(items: readonly T[]): T[] => items.toSorted(byPlace)

/** Puts each right below what is in its columns by then. The result is in the order of `items`. */
function stack(queue: readonly GridItem[], items: readonly GridItem[]): GridItem[] {
  const taken = Array.from({ length: GRID_COLS }, () => 0)
  const rows = new Map<string, number>()

  for (const { id, x, w, h } of queue) {
    const y = Math.max(...taken.slice(x, x + w))

    taken.fill(y + h, x, x + w)
    rows.set(id, y)
  }

  const changed = new Map(queue.map((item) => [item.id, item]))

  return items.map(({ id }) => ({ ...changed.get(id)!, y: rows.get(id)! }))
}

/**
 * Moves everything up as far as it goes, the upper ones first, so that there are neither gaps nor
 * overlaps. The API does the same with what it stores, so what is shown is what is saved.
 */
export function compactUp(items: readonly GridItem[]): GridItem[] {
  return stack(mobileOrder(items.map(clampRect)), items)
}

/** Puts one item where it is wanted. What is in its way goes below it, unless it stays above. */
function settle(
  items: readonly GridItem[],
  wanted: GridItem,
  staysAbove: (item: GridItem) => boolean = () => false,
): GridItem[] {
  const others = mobileOrder(items.filter(({ id }) => id !== wanted.id))
  const above = others.filter((item) =>
    rectsOverlap(item, wanted) ? staysAbove(item) : byPlace(item, wanted) < 0,
  )
  const below = others.filter((item) => !above.includes(item))

  return stack([...above, wanted, ...below], items)
}

/**
 * Moves an item, pushes down what is in its way, and closes the gaps. Of two items, the one that
 * reaches into the other's nearer half only goes beside it, and not past it:
 *
 * - moved up into the lower half of an item, it goes below that item;
 * - moved down over the upper half of one that would come up into the room that is left, it goes
 *   above that item, and below it from there on.
 */
export function moveItem(
  items: readonly GridItem[],
  id: string,
  targetX: number,
  targetY: number,
): GridItem[] {
  const item = items.find((one) => one.id === id)

  if (!item) {
    return [...items]
  }

  const wanted = clampRect({ ...item, x: targetX, y: targetY })
  const without = new Map(
    compactUp(items.filter((one) => one.id !== id)).map((one) => [one.id, one.y]),
  )

  return settle(items, wanted, (other) => {
    const middle = other.y + other.h / 2
    const comesUp = without.get(other.id)! < other.y

    return comesUp ? wanted.y + wanted.h > middle : wanted.y >= middle
  })
}

/** Resizes an item to the right and down, pushes down what is in its way, and closes the gaps. */
export function resizeItem(
  items: readonly GridItem[],
  id: string,
  targetW: number,
  targetH: number,
): GridItem[] {
  const item = items.find((one) => one.id === id)

  if (!item) {
    return [...items]
  }

  return settle(
    items,
    clampRect({ ...item, w: Math.min(Math.round(targetW), GRID_COLS - item.x), h: targetH }),
  )
}

/** The first row below everything. */
export const rowsOf = (items: readonly GridRect[]): number =>
  Math.max(0, ...items.map(({ y, h }) => y + h))

export const sameLayout = (a: readonly GridItem[], b: readonly GridItem[]): boolean =>
  a.length === b.length &&
  a.every((item) =>
    b.some(
      ({ id, x, y, w, h }) =>
        item.id === id && item.x === x && item.y === y && item.w === w && item.h === h,
    ),
  )

export const MOVES = ['left', 'right', 'up', 'down'] as const
export const SIZES = ['narrower', 'wider', 'shorter', 'taller'] as const

export type Nudge = (typeof MOVES)[number] | (typeof SIZES)[number]

/**
 * One step from the keyboard. As everything moves up as far as it goes, a step up or down is to the
 * next row where the item can stay. The same list comes back if there is no such step.
 */
export function nudge(items: readonly GridItem[], id: string, step: Nudge): readonly GridItem[] {
  const item = items.find((one) => one.id === id)

  if (!item) {
    return items
  }

  const { x, y, w, h } = item
  const layouts = {
    left: () => [moveItem(items, id, x - 1, y)],
    right: () => [moveItem(items, id, x + 1, y)],
    up: () => Array.from({ length: y }, (_, row) => moveItem(items, id, x, y - 1 - row)),
    down: () =>
      Array.from({ length: Math.max(rowsOf(items) - y, 0) }, (_, row) =>
        moveItem(items, id, x, y + 1 + row),
      ),
    narrower: () => [resizeItem(items, id, w - 1, h)],
    wider: () => [resizeItem(items, id, w + 1, h)],
    shorter: () => [resizeItem(items, id, w, h - 1)],
    taller: () => [resizeItem(items, id, w, h + 1)],
  }[step]()
  const reached = {
    left: (to: GridItem) => to.x < x,
    right: (to: GridItem) => to.x > x,
    up: (to: GridItem) => to.y < y,
    down: (to: GridItem) => to.y > y,
    narrower: (to: GridItem) => to.w < w,
    wider: (to: GridItem) => to.w > w,
    shorter: (to: GridItem) => to.h < h,
    taller: (to: GridItem) => to.h > h,
  }[step]

  return layouts.find((layout) => reached(layout.find((one) => one.id === id)!)) ?? items
}

export const itemOf = ({ id, grid_x, grid_y, grid_w, grid_h }: WidgetBody): GridItem => ({
  id,
  x: grid_x,
  y: grid_y,
  w: grid_w,
  h: grid_h,
})

/** What the API needs to store a layout. */
export const placesOf = (items: readonly GridItem[]) =>
  items.map(({ id, x, y, w, h }) => ({ id, grid_x: x, grid_y: y, grid_w: w, grid_h: h }))

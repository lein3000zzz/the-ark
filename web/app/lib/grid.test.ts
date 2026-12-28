import { describe, expect, it } from 'vitest'

import type { WidgetBody } from '~/api/client'

import {
  clampRect,
  compactUp,
  GRID_COLS,
  itemOf,
  mobileOrder,
  MOVES,
  moveItem,
  nudge,
  placesOf,
  rectsOverlap,
  resizeItem,
  rowsOf,
  sameLayout,
  SIZES,
  type GridItem,
} from './grid'

type Cells = [x: number, y: number, w: number, h: number]

const layoutOf = (cells: Record<string, Cells>): GridItem[] =>
  Object.entries(cells).map(([id, [x, y, w, h]]) => ({ id, x, y, w, h }))
const cellsOf = (items: readonly GridItem[]): Record<string, Cells> =>
  Object.fromEntries(items.map(({ id, x, y, w, h }) => [id, [x, y, w, h]]))

/** What holds for everything that is shown or saved. */
function expectSettled(items: readonly GridItem[]) {
  for (const item of items) {
    expect(clampRect(item)).toEqual(item)

    const others = items.filter(({ id }) => id !== item.id)

    expect(others.filter((other) => rectsOverlap(item, other))).toEqual([])
    // Something is right above it, or the top is.
    expect(
      item.y === 0 || others.some((other) => rectsOverlap({ ...item, y: item.y - 1 }, other)),
    ).toBe(true)
  }
}

describe('clampRect', () => {
  it.each<[Cells, Cells]>([
    [
      [0, 0, 6, 4],
      [0, 0, 6, 4],
    ],
    [
      [-3, -1, 6, 4],
      [0, 0, 6, 4],
    ],
    [
      [9, 2, 6, 4],
      [6, 2, 6, 4],
    ],
    [
      [0, 0, 1, 1],
      [0, 0, 2, 2],
    ],
    [
      [4, 0, 99, 99],
      [0, 0, 12, 12],
    ],
    [
      [1.4, 1.6, 3.5, 2.4],
      [1, 2, 4, 2],
    ],
  ])('makes %j into %j', ([x, y, w, h], [cx, cy, cw, ch]) => {
    expect(clampRect({ x, y, w, h })).toEqual({ x: cx, y: cy, w: cw, h: ch })
  })
})

describe('rectsOverlap', () => {
  const box = { x: 2, y: 2, w: 4, h: 4 }

  it('is about shared cells, not shared edges', () => {
    expect(rectsOverlap(box, { x: 5, y: 5, w: 2, h: 2 })).toBe(true)
    expect(rectsOverlap(box, { x: 3, y: 3, w: 2, h: 2 })).toBe(true)
    expect(rectsOverlap(box, { x: 6, y: 2, w: 2, h: 4 })).toBe(false)
    expect(rectsOverlap(box, { x: 2, y: 6, w: 4, h: 2 })).toBe(false)
  })
})

describe('compactUp', () => {
  it('closes gaps and leaves the columns alone', () => {
    const items = layoutOf({ a: [0, 3, 6, 4], b: [6, 9, 6, 2], c: [0, 20, 12, 3] })

    expect(cellsOf(compactUp(items))).toEqual({
      a: [0, 0, 6, 4],
      b: [6, 0, 6, 2],
      c: [0, 4, 12, 3],
    })
    expect(items[0]!.y).toBe(3)
  })

  it('takes overlaps apart, the upper one first', () => {
    const items = layoutOf({ a: [0, 1, 6, 4], b: [0, 0, 6, 4], c: [3, 0, 6, 4] })

    expect(cellsOf(compactUp(items))).toEqual({ a: [0, 8, 6, 4], b: [0, 0, 6, 4], c: [3, 4, 6, 4] })
  })

  it('has nothing to do for nothing', () => {
    expect(compactUp([])).toEqual([])
    expect(rowsOf([])).toBe(0)
  })
})

describe('moveItem', () => {
  const rows = layoutOf({ a: [0, 0, 12, 4], b: [0, 4, 12, 4], c: [0, 8, 12, 4] })

  it('pushes down what is in the way', () => {
    expect(cellsOf(moveItem(rows, 'c', 0, 3))).toEqual({
      a: [0, 0, 12, 4],
      c: [0, 4, 12, 4],
      b: [0, 8, 12, 4],
    })
    expect(cellsOf(moveItem(rows, 'c', 0, 0))).toEqual({
      c: [0, 0, 12, 4],
      a: [0, 4, 12, 4],
      b: [0, 8, 12, 4],
    })
  })

  it('goes past what is above it once it is over the upper half of that', () => {
    expect(sameLayout(moveItem(rows, 'c', 0, 6), rows)).toBe(true)
    expect(cellsOf(moveItem(rows, 'c', 0, 5))).toMatchObject({ c: [0, 4, 12, 4] })
    expect(cellsOf(moveItem(rows, 'c', 0, 2))).toMatchObject({ c: [0, 4, 12, 4] })
    expect(cellsOf(moveItem(rows, 'c', 0, 1))).toMatchObject({ c: [0, 0, 12, 4] })
  })

  it('changes places with what is below it once it is over half of that', () => {
    expect(sameLayout(moveItem(rows, 'a', 0, 2), rows)).toBe(true)
    expect(cellsOf(moveItem(rows, 'a', 0, 3))).toEqual({
      b: [0, 0, 12, 4],
      a: [0, 4, 12, 4],
      c: [0, 8, 12, 4],
    })
    expect(cellsOf(moveItem(rows, 'a', 0, 99))).toMatchObject({ a: [0, 8, 12, 4] })
  })

  it('takes a place in another column, and lets the rest move up', () => {
    const items = layoutOf({ a: [0, 0, 4, 4], b: [4, 0, 8, 4], c: [0, 4, 4, 2], d: [4, 4, 8, 6] })

    expect(cellsOf(moveItem(items, 'a', 4, 4))).toEqual({
      a: [4, 4, 4, 4],
      b: [4, 0, 8, 4],
      c: [0, 0, 4, 2],
      d: [4, 8, 8, 6],
    })
  })

  it('stays within the grid, and leaves what it is given as it was', () => {
    const before = structuredClone(rows)

    expect(cellsOf(moveItem(rows, 'b', 40, -5))).toMatchObject({ b: [0, 0, 12, 4] })
    expect(moveItem(rows, 'x', 0, 0)).toEqual(rows)
    expect(rows).toEqual(before)
  })
})

describe('resizeItem', () => {
  const items = layoutOf({ a: [0, 0, 6, 4], b: [6, 0, 6, 4], c: [0, 4, 6, 2] })

  it('pushes down what is in the way, to the right and below', () => {
    expect(cellsOf(resizeItem(items, 'a', 8, 5))).toEqual({
      a: [0, 0, 8, 5],
      b: [6, 5, 6, 4],
      c: [0, 5, 6, 2],
    })
  })

  it('lets the others move up into the room it gives', () => {
    expect(cellsOf(resizeItem(items, 'a', 6, 2))).toMatchObject({ c: [0, 2, 6, 2] })
  })

  it('goes neither over the edge nor below the least', () => {
    expect(cellsOf(resizeItem(items, 'b', 12, 99))).toMatchObject({ b: [6, 0, 6, 12] })
    expect(cellsOf(resizeItem(items, 'b', 0, -4))).toMatchObject({ b: [6, 0, 2, 2] })
    expect(resizeItem(items, 'x', 4, 4)).toEqual(items)
  })
})

describe('nudge', () => {
  const items = layoutOf({ a: [0, 0, 6, 4], b: [0, 4, 6, 3], c: [6, 0, 6, 4] })

  it('goes to the next row where something can stay', () => {
    expect(cellsOf(nudge(items, 'a', 'down'))).toMatchObject({ b: [0, 0, 6, 3], a: [0, 3, 6, 4] })
    expect(cellsOf(nudge(items, 'b', 'up'))).toMatchObject({ b: [0, 0, 6, 3], a: [0, 3, 6, 4] })
  })

  it('goes a column at a time', () => {
    expect(cellsOf(nudge(items, 'a', 'right'))).toMatchObject({ a: [1, 0, 6, 4], c: [6, 4, 6, 4] })
    expect(cellsOf(nudge(items, 'c', 'left'))).toMatchObject({ c: [5, 0, 6, 4], a: [0, 4, 6, 4] })
  })

  it('resizes by a cell', () => {
    expect(cellsOf(nudge(items, 'b', 'wider'))).toMatchObject({ b: [0, 4, 7, 3] })
    expect(cellsOf(nudge(items, 'b', 'narrower'))).toMatchObject({ b: [0, 4, 5, 3] })
    expect(cellsOf(nudge(items, 'a', 'taller'))).toMatchObject({ a: [0, 0, 6, 5], b: [0, 5, 6, 3] })
    expect(cellsOf(nudge(items, 'a', 'shorter'))).toMatchObject({
      a: [0, 0, 6, 3],
      b: [0, 3, 6, 3],
    })
  })

  it('says by the same list that there is no way on', () => {
    expect(nudge(items, 'a', 'left')).toBe(items)
    expect(nudge(items, 'a', 'up')).toBe(items)
    expect(nudge(items, 'b', 'down')).toBe(items)
    expect(nudge(items, 'c', 'right')).toBe(items)
    expect(nudge(items, 'c', 'wider')).toBe(items)
    expect(nudge(items, 'x', 'left')).toBe(items)

    const least = layoutOf({ a: [0, 0, 2, 2] })

    expect(nudge(least, 'a', 'narrower')).toBe(least)
    expect(nudge(least, 'a', 'shorter')).toBe(least)
  })
})

/** The same numbers in every run. */
function numbers(seed: number) {
  let state = seed

  return (below: number) => {
    state = (state * 48_271) % 2_147_483_647

    return state % below
  }
}

describe('any layout', () => {
  it('is settled after every step, and then left alone', () => {
    const next = numbers(7)

    for (let round = 0; round < 40; round++) {
      let items = compactUp(
        Array.from({ length: 1 + next(14) }, (_, index) =>
          clampRect({ id: `w${index}`, x: next(12), y: next(20), w: next(13), h: next(9) }),
        ),
      )

      for (let turn = 0; turn < 12; turn++) {
        const { id } = items[next(items.length)]!

        items = [
          moveItem(items, id, next(GRID_COLS), next(24)),
          resizeItem(items, id, next(14), next(14)),
          [...nudge(items, id, [...MOVES, ...SIZES][next(8)]!)],
        ][next(3)]!

        expectSettled(items)
        expect(compactUp(items)).toEqual(items)
      }
    }
  })
})

describe('what the API knows', () => {
  it('goes there and back', () => {
    const widget = { id: 'a', grid_x: 1, grid_y: 2, grid_w: 3, grid_h: 4 } as WidgetBody

    expect(itemOf(widget)).toEqual({ id: 'a', x: 1, y: 2, w: 3, h: 4 })
    expect(placesOf([itemOf(widget)])).toEqual([
      { id: 'a', grid_x: 1, grid_y: 2, grid_w: 3, grid_h: 4 },
    ])
  })

  it('is read row by row in a single column', () => {
    const items = layoutOf({ d: [0, 4, 6, 4], c: [6, 0, 6, 4], b: [0, 0, 6, 4], a: [6, 4, 6, 4] })

    expect(mobileOrder(items).map(({ id }) => id)).toEqual(['b', 'c', 'd', 'a'])
  })
})

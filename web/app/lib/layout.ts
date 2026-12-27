import type { WidgetBody } from '~/api/client'

export const COLUMNS = 4
export const SPANS = [1, 2, 3, 4] as const

/** The list with one thing in another place. A place outside of it is its nearest end. */
export function move<T>(list: T[], from: number, to: number): T[] {
  const moved = list[from]
  const target = Math.min(Math.max(to, 0), list.length - 1)

  if (moved === undefined || target === from) {
    return list
  }

  const rest = list.toSpliced(from, 1)

  return rest.toSpliced(target, 0, moved)
}

export function resize(widgets: WidgetBody[], id: string, span: number): WidgetBody[] {
  const size = Math.min(Math.max(span, 1), COLUMNS)

  return widgets.map((widget) => (widget.id === id ? { ...widget, col_span: size } : widget))
}

/** The classes for a width. On a narrow screen a widget takes all there is. */
export const SPAN_CLASSES: Record<number, string> = {
  1: '',
  2: 'md:col-span-2',
  3: 'md:col-span-2 xl:col-span-3',
  4: 'md:col-span-2 xl:col-span-4',
}

/** What the API needs to store a layout. */
export function placesOf(widgets: WidgetBody[]) {
  return widgets.map(({ id, col_span }) => ({ id, col_span }))
}

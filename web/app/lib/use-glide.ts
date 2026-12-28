import { useLayoutEffect, useRef, type RefObject } from 'react'

const GLIDE_MS = 160

interface Place {
  left: number
  top: number
}

/**
 * Lets the cards of a grid glide to their new cells while it is being arranged, rather than jump.
 * A card is an element with data-card, and the one that is held stays under the pointer.
 */
export function useGlide(
  grid: RefObject<HTMLElement | null>,
  active: boolean,
  held: string | undefined,
) {
  const places = useRef(new Map<string, Place>())

  useLayoutEffect(() => {
    const before = places.current
    const still = window.matchMedia('(prefers-reduced-motion: reduce)').matches

    places.current = new Map()

    if (!active) {
      return
    }

    for (const card of grid.current?.querySelectorAll<HTMLElement>('[data-card]') ?? []) {
      const id = card.dataset.card!
      const { offsetLeft: left, offsetTop: top } = card
      const last = before.get(id)

      places.current.set(id, { left, top })

      // A card that changes places on the page would fade in once more.
      if (card.dataset.leinFade === 'arrives') {
        delete card.dataset.leinFade
      }

      if (last && !still && id !== held && (last.left !== left || last.top !== top)) {
        card.animate(
          [
            { transform: `translate(${last.left - left}px, ${last.top - top}px)` },
            { transform: 'none' },
          ],
          { duration: GLIDE_MS, easing: 'ease-out' },
        )
      }
    }
  })

  /** Says that a card is that far from its cell, as when it is let go. */
  return function shift(id: string, { x, y }: { x: number; y: number }) {
    const place = places.current.get(id)

    if (place) {
      places.current.set(id, { left: place.left + x, top: place.top + y })
    }
  }
}

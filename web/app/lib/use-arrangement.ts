import { useRef, useState } from 'react'

/**
 * An order that shows at once and is stored behind it. Orders are stored one at a time, and of
 * those that wait only the last, so a quick series of moves ends as it looks.
 */
export function useArrangement<T>(
  saved: T,
  store: (arrangement: T) => Promise<void>,
  /** Loads what is saved again. Has to wait until that is there. */
  reload: () => Promise<void>,
) {
  const [draft, setDraft] = useState<T | null>(null)
  const next = useRef<{ arrangement: T } | null>(null)
  const saving = useRef(false)

  async function save(arrangement: T) {
    setDraft(arrangement)
    next.current = { arrangement }

    if (saving.current) {
      return
    }

    saving.current = true

    while (next.current) {
      const { arrangement: current } = next.current

      next.current = null
      // oxlint-disable-next-line no-await-in-loop
      await store(current)

      if (!next.current) {
        // oxlint-disable-next-line no-await-in-loop
        await reload()
      }
    }

    saving.current = false
    setDraft(null)
  }

  return {
    shown: draft ?? saved,
    /** Shows an arrangement without storing it, or what is saved. */
    preview: setDraft,
    save,
  }
}

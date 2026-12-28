import { useEffect, useState } from 'react'

import type { Outcome } from '~/api/attempt'

interface Loaded<T, W> {
  /** The wish that it came of. */
  wish: { what: W }
  data: T | null
  failure: string
}

/**
 * Loads something once it is shown, and again when it is wished for. What was loaded stays when a
 * later try fails. The function has to stay the same for as long as it loads the same.
 */
export function useLoaded<T, W>(load: (what: W) => Promise<Outcome<T>>, first: W) {
  const [wish, setWish] = useState({ what: first })
  const [loaded, setLoaded] = useState<Loaded<T, W> | null>(null)

  useEffect(() => {
    let closed = false

    async function read() {
      const outcome = await load(wish.what)

      if (!closed) {
        setLoaded((before) =>
          outcome.ok
            ? { wish, data: outcome.data, failure: '' }
            : { wish, data: before?.data ?? null, failure: outcome.message },
        )
      }
    }

    void read()

    return () => {
      closed = true
    }
  }, [load, wish])

  return {
    data: loaded?.data ?? null,
    failure: loaded?.failure ?? '',
    busy: loaded?.wish !== wish,
    again: (what: W) => setWish({ what }),
  }
}

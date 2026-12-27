import { useEffect, useState } from 'react'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type HistoryBody } from '~/api/client'

import { RANGES, type HistoryRange } from './chart'

/** Charts of more than an hour have at most one value for every five minutes. */
const LONG_STEP_MS = 5 * 60 * 1000

export interface LoadedHistory {
  /** The ends of the time that was asked for, in seconds since 1970. */
  from: number
  to: number
  body: HistoryBody
}

interface Loaded extends LoadedHistory {
  connector: string
  range: HistoryRange
  /** Names the state it was loaded in. */
  version: string
}

/**
 * All metrics of a connector over some time. They are loaded again once the connector was read
 * again, which is what the time says. Without a range nothing is loaded.
 */
export function useHistory(
  connector: string,
  range: HistoryRange | null,
  readAt: string | undefined,
) {
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [failed, setFailed] = useState(false)
  const [tries, setTries] = useState(0)

  const read = readAt ? Date.parse(readAt) : 0
  const version = `${range === '1h' ? read : Math.floor(read / LONG_STEP_MS)}/${tries}`

  useEffect(() => {
    let closed = false

    async function load(period: HistoryRange) {
      const outcome = await attempt(
        createBrowserClient().GET('/api/v1/connectors/{id}/history', {
          params: { path: { id: connector }, query: { range: period } },
        }),
      )

      if (!closed) {
        setFailed(!outcome.ok)

        if (outcome.ok) {
          const to = Date.now() / 1000
          const seconds = RANGES.find(({ id }) => id === period)?.seconds ?? 0

          setLoaded({
            connector,
            range: period,
            version,
            from: to - seconds,
            to,
            body: outcome.data,
          })
        }
      }
    }

    if (range) {
      void load(range)
    }

    return () => {
      closed = true
    }
  }, [connector, range, version])

  return {
    // What was loaded for another range or connector is not for showing.
    history: loaded?.connector === connector && loaded.range === range ? loaded : null,
    failed: failed && range !== null,
    retry: () => setTries(tries + 1),
  }
}

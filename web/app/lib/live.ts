import type { LiveEvents } from '~/api/client'

/** One event of the stream, with the data that belongs to its name. */
export type LiveEvent = {
  [Name in keyof LiveEvents]: { name: Name; data: LiveEvents[Name] }
}[keyof LiveEvents]

/** live: connected. connecting: at first. offline: the connection was lost and is tried again. */
export type LiveState = 'connecting' | 'live' | 'offline'

const NAMES: Record<keyof LiveEvents, true> = {
  'bookmark.probe': true,
  'bookmark.changed': true,
  'connector.snapshot': true,
  'connector.changed': true,
  'widget.changed': true,
  'embed.changed': true,
  'update.changed': true,
  'alert.changed': true,
  'plugins.changed': true,
  resync: true,
}

const FIRST_WAIT_MS = 1000
const LONGEST_WAIT_MS = 30_000

/**
 * How long to wait before the next try: twice as long after each failure, and a little
 * different in every tab, so that they do not all come back at once.
 */
export function waitBefore(failures: number, random = Math.random()): number {
  const longest = Math.min(LONGEST_WAIT_MS, FIRST_WAIT_MS * 2 ** (failures - 1))

  return Math.round(longest * (0.5 + random / 2))
}

/** What is used of an EventSource. */
export type Source = Pick<EventSource, 'addEventListener' | 'close'>

interface LiveOptions {
  open: () => Source
  onEvent: (event: LiveEvent) => void
  onState: (state: LiveState) => void
  /** Called when a try failed before the stream opened, as signing out does that too. */
  onRefused: () => void
}

/**
 * Keeps a stream of events open. Whatever happened while there was none is lost, so each time
 * it opens, a resync event says to load everything again.
 */
export function listen({ open, onEvent, onState, onRefused }: LiveOptions) {
  let source: Source | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let failures = 0

  function connect() {
    clearTimeout(timer)
    source?.close()

    const current = open()
    let opened = false

    source = current

    current.addEventListener('open', () => {
      if (source !== current) {
        return
      }

      opened = true
      failures = 0
      onState('live')
      onEvent({ name: 'resync', data: {} })
    })

    // The browser would try again by itself, but not after an answer such as 502.
    current.addEventListener('error', () => {
      if (source !== current) {
        return
      }

      current.close()
      source = null
      failures += 1
      onState('offline')
      timer = setTimeout(connect, waitBefore(failures))

      if (!opened) {
        onRefused()
      }
    })

    for (const name of Object.keys(NAMES) as (keyof LiveEvents)[]) {
      current.addEventListener(name, (message) => {
        const event = parseEvent(name, (message as MessageEvent<unknown>).data)

        if (source === current && event) {
          onEvent(event)
        }
      })
    }
  }

  connect()

  return {
    /** Tries again now, unless it is connected. */
    retry() {
      if (!source) {
        connect()
      }
    },
    close() {
      clearTimeout(timer)
      source?.close()
      source = null
    },
  }
}

export function parseEvent(name: keyof LiveEvents, raw: unknown): LiveEvent | null {
  if (typeof raw !== 'string') {
    return null
  }

  try {
    const data: unknown = JSON.parse(raw)

    return typeof data === 'object' && data !== null ? ({ name, data } as LiveEvent) : null
  } catch {
    return null
  }
}

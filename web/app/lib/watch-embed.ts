import type { EmbedView } from '~/api/client'

import { waitBefore, type Source } from './live'

/** What asking for an embed once brought. gone: its address is of no use any more. */
export type EmbedAnswer = { view: EmbedView } | 'gone' | 'unavailable'

interface WatchOptions {
  /** Opens the stream, or null to ask regularly instead. */
  open: (() => Source) | null
  /** Asks once, for when there is no stream. */
  ask: () => Promise<EmbedAnswer>
  onView: (view: EmbedView) => void
  onGone: () => void
  /** Called when nothing answered, so that what is shown may be out of date. */
  onLost: () => void
}

/** How often to ask without a stream. */
const ASK_MS = 15_000

/** How many streams the frames of one page may hold over HTTP/1.1. */
const MOST_STREAMS = 3

/**
 * Whether an embed may hold a stream. Over HTTP/1.1 a browser has six connections to a site, and
 * each stream takes one for good: with many frames on a page, some would never load.
 */
export function mayStream(site: { protocol: string; scheme: string; frames: number }): boolean {
  // Browsers do not always say, but speak nothing else without encryption.
  const old = site.protocol ? site.protocol.startsWith('http/1') : site.scheme === 'http:'

  return !old || site.frames <= MOST_STREAMS
}

/** Says so of this page. How many frames the page around it has, it may know of any site. */
export function mayStreamHere(): boolean {
  const [navigation] = performance.getEntriesByType('navigation') as PerformanceNavigationTiming[]

  return mayStream({
    protocol: navigation?.nextHopProtocol ?? '',
    scheme: window.location.protocol,
    frames: window.parent.length,
  })
}

/**
 * Keeps an embed up to date over a stream of its own. Where a proxy lets none through, it still
 * asks once with every try to connect.
 */
export function watchEmbed({ open, ask, onView, onGone, onLost }: WatchOptions) {
  let source: Source | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let failures = 0
  let closed = false

  function close() {
    closed = true
    clearTimeout(timer)
    source?.close()
    source = null
  }

  function end() {
    if (!closed) {
      close()
      onGone()
    }
  }

  function connect() {
    clearTimeout(timer)

    if (!open) {
      timer = setTimeout(connect, ASK_MS)
      void lookOnce()

      return
    }

    const current = open()

    source = current

    current.addEventListener('embed', (message) => {
      const view = parseView((message as MessageEvent<unknown>).data)

      if (source === current && view) {
        failures = 0
        onView(view)
      }
    })

    current.addEventListener('gone', () => {
      if (source === current) {
        end()
      }
    })

    current.addEventListener('error', () => {
      if (source !== current) {
        return
      }

      current.close()
      source = null
      failures += 1
      timer = setTimeout(connect, waitBefore(failures))
      void lookOnce()
    })
  }

  async function lookOnce() {
    const answer = await ask()

    // By now there may be a stream again, which knows better.
    if (closed || source) {
      return
    }

    if (answer === 'gone') {
      end()
    } else if (answer === 'unavailable') {
      onLost()
    } else {
      onView(answer.view)
    }
  }

  connect()

  return {
    /** Tries again now, unless it is connected. */
    retry() {
      if (!closed && !source) {
        connect()
      }
    },
    close,
  }
}

export function parseView(raw: unknown): EmbedView | null {
  if (typeof raw !== 'string') {
    return null
  }

  try {
    const data: unknown = JSON.parse(raw)

    return typeof data === 'object' && data !== null && 'kind' in data && 'allowed_origins' in data
      ? (data as EmbedView)
      : null
  } catch {
    return null
  }
}

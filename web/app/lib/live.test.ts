import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { listen, parseEvent, waitBefore, type LiveEvent, type LiveState } from './live'

type Listener = (event: { data?: unknown }) => void

/** An EventSource that a test speaks for. */
class FakeSource {
  closed = false
  listeners = new Map<string, Listener>()

  addEventListener(name: string, listener: unknown) {
    this.listeners.set(name, listener as Listener)
  }

  close() {
    this.closed = true
  }

  say(name: string, data?: unknown) {
    this.listeners.get(name)?.({ data })
  }
}

function start() {
  const sources: FakeSource[] = []
  const events: LiveEvent[] = []
  const states: LiveState[] = []
  const onRefused = vi.fn()
  const live = listen({
    open() {
      const source = new FakeSource()

      sources.push(source)

      return source
    },
    onEvent: (event) => events.push(event),
    onState: (state) => states.push(state),
    onRefused,
  })

  return { live, sources, events, states, onRefused }
}

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

describe('listen', () => {
  it('passes events on, and asks for everything to be loaded when it opens', () => {
    const { sources, events, states } = start()

    sources[0]!.say('open')
    sources[0]!.say('widget.changed', '{"action":"deleted","id":"x"}')
    sources[0]!.say('widget.changed', 'not JSON')

    expect(states).toEqual(['live'])
    expect(events).toEqual([
      { name: 'resync', data: {} },
      { name: 'widget.changed', data: { action: 'deleted', id: 'x' } },
    ])
  })

  it('connects again, after longer and longer waits, until it works', () => {
    const { sources, events, states } = start()

    sources[0]!.say('open')

    for (let failure = 1; failure <= 8; failure += 1) {
      const count = sources.length

      sources.at(-1)!.say('error')
      expect(sources.at(-1)!.closed).toBe(true)
      expect(sources).toHaveLength(count)
      vi.advanceTimersByTime(30_000)
      expect(sources).toHaveLength(count + 1)
    }

    sources.at(-1)!.say('open')
    expect(states.at(-1)).toBe('live')
    expect(events.filter(({ name }) => name === 'resync')).toHaveLength(2)

    // Having worked, it does not wait long the next time.
    const count = sources.length

    sources.at(-1)!.say('error')
    vi.advanceTimersByTime(1000)
    expect(sources).toHaveLength(count + 1)
  })

  it('says when it was refused, but not when a working connection ends', () => {
    const { sources, onRefused } = start()

    sources[0]!.say('open')
    sources[0]!.say('error')
    expect(onRefused).not.toHaveBeenCalled()

    vi.advanceTimersByTime(1000)
    sources[1]!.say('error')
    expect(onRefused).toHaveBeenCalledOnce()
  })

  it('tries at once when told to, unless it is connected', () => {
    const { live, sources } = start()

    live.retry()
    expect(sources).toHaveLength(1)

    sources[0]!.say('error')
    live.retry()
    expect(sources).toHaveLength(2)

    vi.advanceTimersByTime(60_000)
    expect(sources).toHaveLength(2)
  })

  it('stays closed', () => {
    const { live, sources, events } = start()

    sources[0]!.say('error')
    live.close()
    vi.advanceTimersByTime(60_000)
    expect(sources).toHaveLength(1)

    const second = start()

    second.live.close()
    second.sources[0]!.say('open')
    second.sources[0]!.say('error')
    vi.advanceTimersByTime(60_000)
    expect(second.sources).toHaveLength(1)
    expect([...events, ...second.events]).toEqual([])
  })
})

describe('waitBefore', () => {
  it('doubles up to half a minute, with something left to chance', () => {
    expect([1, 2, 3, 6, 50].map((failures) => waitBefore(failures, 1))).toEqual([
      1000, 2000, 4000, 30_000, 30_000,
    ])
    expect(waitBefore(1, 0)).toBe(500)
  })
})

describe('parseEvent', () => {
  it.each(['', 'null', '7', '{', undefined])('ignores %j', (raw) => {
    expect(parseEvent('resync', raw)).toBeNull()
  })
})

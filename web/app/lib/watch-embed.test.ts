import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { EmbedView } from '~/api/client'

import { mayStream, parseView, watchEmbed, type EmbedAnswer } from './watch-embed'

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

const viewOf = (title: string): EmbedView => ({
  kind: 'system_health',
  title,
  status: 'ok',
  updated_at: null,
  allowed_origins: [],
})

function start(answer: EmbedAnswer = 'unavailable', streams = true) {
  const sources: FakeSource[] = []
  const titles: string[] = []
  const onGone = vi.fn()
  const onLost = vi.fn()
  const ask = vi.fn(async () => answer)
  const live = watchEmbed({
    open: streams
      ? () => {
          const source = new FakeSource()

          sources.push(source)

          return source
        }
      : null,
    ask,
    onView: ({ title }) => titles.push(title),
    onGone,
    onLost,
  })

  return { live, sources, titles, onGone, onLost, ask }
}

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

describe('watchEmbed', () => {
  it('passes on what is new', () => {
    const { sources, titles } = start()

    sources[0]!.say('embed', JSON.stringify(viewOf('one')))
    sources[0]!.say('embed', 'not JSON')
    sources[0]!.say('embed', JSON.stringify(viewOf('two')))

    expect(titles).toEqual(['one', 'two'])
  })

  it('ends for good once the embed is gone', () => {
    const { live, sources, onGone } = start()

    sources[0]!.say('gone', '{}')
    expect(onGone).toHaveBeenCalledOnce()
    expect(sources[0]!.closed).toBe(true)

    live.retry()
    vi.advanceTimersByTime(60_000)
    expect(sources).toHaveLength(1)
  })

  it('asks once with each try while there is no stream', async () => {
    const { sources, titles, ask } = start({ view: viewOf('asked') })

    sources[0]!.say('error')
    await vi.advanceTimersByTimeAsync(0)
    expect(titles).toEqual(['asked'])
    expect(sources).toHaveLength(1)

    await vi.advanceTimersByTimeAsync(1000)
    expect(sources).toHaveLength(2)

    sources[1]!.say('error')
    await vi.advanceTimersByTimeAsync(2000)
    expect(ask).toHaveBeenCalledTimes(2)
    expect(sources).toHaveLength(3)
  })

  it('finds out that the embed is gone from a refusal', async () => {
    const { sources, onGone } = start('gone')

    sources[0]!.say('error')
    await vi.advanceTimersByTimeAsync(60_000)

    expect(onGone).toHaveBeenCalledOnce()
    expect(sources).toHaveLength(1)
  })

  it('says when nothing answers', async () => {
    const { sources, onLost, onGone } = start()

    sources[0]!.say('error')
    await vi.advanceTimersByTimeAsync(0)

    expect(onLost).toHaveBeenCalledOnce()
    expect(onGone).not.toHaveBeenCalled()
  })

  it('asks regularly where it may not hold a stream', async () => {
    const { live, sources, titles } = start({ view: viewOf('asked') }, false)

    await vi.advanceTimersByTimeAsync(31_000)
    expect(titles).toEqual(['asked', 'asked', 'asked'])
    expect(sources).toHaveLength(0)

    live.close()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(titles).toHaveLength(3)

    const gone = start('gone', false)

    await vi.advanceTimersByTimeAsync(60_000)
    expect(gone.onGone).toHaveBeenCalledOnce()
    expect(gone.ask).toHaveBeenCalledOnce()
  })

  it('stays closed', async () => {
    const { live, sources, titles, onGone } = start({ view: viewOf('late') })

    sources[0]!.say('error')
    live.close()
    await vi.advanceTimersByTimeAsync(60_000)

    expect(sources).toHaveLength(1)
    expect(titles).toEqual([])
    expect(onGone).not.toHaveBeenCalled()
  })
})

describe('parseView', () => {
  it.each(['', 'null', '7', '{', '{}', undefined])('ignores %j', (raw) => {
    expect(parseView(raw)).toBeNull()
  })
})

describe('mayStream', () => {
  it.each([
    ['h2', 'https:', 40, true],
    ['', 'https:', 40, true],
    ['http/1.1', 'https:', 3, true],
    ['http/1.1', 'https:', 4, false],
    ['', 'http:', 1, true],
    ['', 'http:', 12, false],
  ])('knows for %j over %s with %i frames', (protocol, scheme, frames, may) => {
    expect(mayStream({ protocol, scheme, frames })).toBe(may)
  })
})

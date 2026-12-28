import { afterEach, describe, expect, it, vi } from 'vitest'

import { createServerClient } from '~/api/client'

import { FIRING, fetchFiring } from './firing'
import type { LiveEvent } from './live'

const answer = (count: number) => Response.json({ firing_count: count, incidents: [] })

function clientOf(respond: () => Promise<Response>) {
  const requests: string[] = []
  const client = createServerClient(new Request('https://ark.example.com/'), (request) => {
    requests.push(request.url)

    return respond()
  })

  return { client, requests }
}

afterEach(() => vi.unstubAllGlobals())

describe('fetchFiring', () => {
  it('asks for no more than the count', async () => {
    const { client, requests } = clientOf(async () => answer(3))

    expect(await fetchFiring(client)).toBe(3)
    expect(requests[0]).toMatch(/\/api\/v1\/alerts\/incidents\?status=firing&limit=1$/)
  })

  it('does not fail when the API does', async () => {
    const refused = clientOf(async () => Response.json({ detail: 'x' }, { status: 500 }))
    const gone = clientOf(() => Promise.reject(new TypeError('fetch failed')))

    expect(await fetchFiring(refused.client)).toBeNull()
    expect(await fetchFiring(gone.client)).toBeNull()
  })
})

const stale = (name: string) => FIRING.stale({ name, data: {} } as LiveEvent)

describe('FIRING', () => {
  it('is loaded again when an alert changes, and after a time without a connection', () => {
    expect(stale('alert.changed')).toEqual(['count'])
    expect(stale('resync')).toEqual(['count'])
    expect(stale('bookmark.probe')).toEqual([])
  })

  it('keeps the last count when there is no new one', async () => {
    vi.stubGlobal('window', { location: { origin: 'https://ark.example.com' } })
    vi.stubGlobal('fetch', async () => answer(2))
    expect((await FIRING.load(['count'], 5))(5)).toBe(2)

    vi.stubGlobal('fetch', async () => answer(0))
    expect((await FIRING.load(['count'], 5))(5)).toBe(0)

    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('fetch failed')))
    expect((await FIRING.load(['count'], 5))(5)).toBe(5)
  })
})

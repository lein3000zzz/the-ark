import { describe, expect, it } from 'vitest'

import { attempt } from './attempt'

const failing = (status: number, error: unknown, headers: HeadersInit = {}) =>
  attempt(Promise.resolve({ error, response: new Response(null, { status, headers }) }))

describe('attempt', () => {
  it('passes on what came back', async () => {
    const request = Promise.resolve({ data: { a: 1 }, response: Response.json({}) })

    expect(await attempt(request)).toEqual({ ok: true, data: { a: 1 } })
  })

  it('shows what the API says', async () => {
    expect(await failing(401, { detail: 'The code is wrong.' })).toEqual({
      ok: false,
      status: 401,
      message: 'The code is wrong.',
    })
    expect(
      await failing(422, {
        detail: 'validation failed',
        errors: [{ location: 'body.port', message: 'expected number <= 65535' }],
      }),
    ).toMatchObject({ message: 'port: expected number <= 65535.' })
  })

  it('says how long to wait', async () => {
    expect(await failing(429, {}, { 'Retry-After': '30' })).toMatchObject({
      message: 'Too many attempts. Try again in a minute.',
    })
    expect(await failing(429, {}, { 'Retry-After': '61' })).toMatchObject({
      message: 'Too many attempts. Try again in 2 minutes.',
    })
    expect(await failing(429, {})).toMatchObject({ message: 'Too many attempts. Try again later.' })
  })

  it('does not show the page of a proxy', async () => {
    expect(await failing(502, '<h1>Bad gateway</h1>')).toMatchObject({
      message: 'The API does not answer. Try again.',
    })
  })

  it('does not throw without a connection', async () => {
    expect(await attempt(Promise.reject(new TypeError('fetch failed')))).toMatchObject({
      ok: false,
      status: 0,
    })
  })
})

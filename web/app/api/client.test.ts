import { afterEach, describe, expect, it, vi } from 'vitest'

import { apiBaseUrl, createServerClient, fetchHealth, fetchMeta, forwardedHeaders } from './client'

const report = {
  status: 'ok',
  database: { status: 'up', latencyMs: 1.2 },
  timestamp: '2026-01-02T03:04:05Z',
}

afterEach(() => vi.unstubAllEnvs())

function answering(response: () => Response | Promise<Response>, headers: HeadersInit = {}) {
  const requests: Request[] = []
  const client = createServerClient(
    new Request('https://ark.example.com/', { headers }),
    async (request) => {
      requests.push(request)

      return response()
    },
  )

  return { client, requests }
}

describe('apiBaseUrl', () => {
  it('is ARK_API_URL on the server, without a trailing slash', () => {
    vi.stubEnv('ARK_API_URL', 'http://api:8080/')
    expect(apiBaseUrl()).toBe('http://api:8080')
  })

  it('has a default for development', () => {
    vi.stubEnv('ARK_API_URL', '')
    expect(apiBaseUrl()).toBe('http://127.0.0.1:8080')
  })

  it('is the origin of the page in a browser', () => {
    vi.stubGlobal('window', { location: { origin: 'https://ark.example.com' } })
    expect(apiBaseUrl()).toBe('https://ark.example.com')
    vi.unstubAllGlobals()
  })
})

describe('forwardedHeaders', () => {
  it('passes on who the visitor is and which way they came', () => {
    const forwarded = forwardedHeaders(
      new Headers({
        Cookie: 'session=1',
        'X-Forwarded-For': '203.0.113.9, 100.100.0.5',
        'X-Forwarded-Proto': 'https',
        'CF-Connecting-IP': '203.0.113.9',
        'CF-Ray': 'abc',
        'CDN-Loop': 'cloudflare',
      }),
    )

    expect([...forwarded.keys()].toSorted()).toEqual([
      'cdn-loop',
      'cf-connecting-ip',
      'cf-ray',
      'cookie',
      'x-forwarded-for',
      'x-forwarded-proto',
    ])
    expect(forwarded.get('x-forwarded-for')).toBe('203.0.113.9, 100.100.0.5')
  })

  it('leaves out what describes the other request', () => {
    const forwarded = forwardedHeaders(
      new Headers({ Host: 'x', 'Content-Length': '3', Accept: 'text/html', Connection: 'close' }),
    )

    expect([...forwarded.keys()]).toEqual([])
  })
})

describe('fetchHealth', () => {
  it('asks the API with the headers of the visitor', async () => {
    vi.stubEnv('ARK_API_URL', 'http://api:8080')
    const { client, requests } = answering(() => Response.json(report), { 'CF-Ray': 'abc' })

    expect(await fetchHealth(client)).toEqual(report)
    expect(requests[0]?.url).toBe('http://api:8080/api/v1/health')
    expect(requests[0]?.headers.get('cf-ray')).toBe('abc')
  })

  it('takes the report of a degraded API', async () => {
    const degraded = { ...report, status: 'degraded' }
    const { client } = answering(() => Response.json(degraded, { status: 503 }))

    expect(await fetchHealth(client)).toEqual(degraded)
  })

  it.each([
    ['a proxy error page', () => new Response('<h1>Bad gateway</h1>', { status: 502 })],
    ['an empty error', () => new Response(null, { status: 503 })],
    ['a page instead of JSON', () => new Response('<h1>Hello</h1>')],
    ['other JSON', () => Response.json({ title: 'Oops' }, { status: 500 })],
    ['no connection', () => Promise.reject(new TypeError('fetch failed'))],
  ])('is null for %s', async (_, response) => {
    expect(await fetchHealth(answering(response).client)).toBeNull()
  })
})

describe('fetchMeta', () => {
  it('is null when the API fails', async () => {
    expect(await fetchMeta(answering(() => Response.json({}, { status: 500 })).client)).toBeNull()
    expect(
      await fetchMeta(answering(() => Promise.reject(new TypeError('fetch failed'))).client),
    ).toBeNull()
  })
})

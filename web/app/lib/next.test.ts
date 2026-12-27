import { describe, expect, it } from 'vitest'

import { loginPath, safeNext } from './next'

describe('safeNext', () => {
  it.each([
    ['/', '/'],
    ['/settings', '/settings'],
    ['/settings?tab=mail#smtp', '/settings?tab=mail#smtp'],
    ['/a/../proxmox', '/proxmox'],
    ['/search?q=https://evil.example', '/search?q=https://evil.example'],
    ['/%2F%2Fevil.example', '/%2F%2Fevil.example'],
  ])('keeps %s', (raw, expected) => {
    expect(safeNext(raw)).toBe(expected)
  })

  it.each([
    null,
    undefined,
    '',
    'settings',
    'https://evil.example',
    'HTTPS:evil.example',
    '//evil.example',
    '///evil.example',
    '/\\evil.example',
    '\\\\evil.example',
    '/\\/evil.example',
    '/\t/evil.example',
    '/\n/evil.example',
    '\t//evil.example',
    ' //evil.example',
    '/.//evil.example',
    '/x/..//evil.example',
    '/%2e//evil.example',
    '/%2e%2e//evil.example',
    'javascript:alert(1)',
    'data:text/html,x',
    '/login',
    '/login?next=/login',
    '/setup',
  ])('does not follow %j', (raw) => {
    expect(safeNext(raw)).toBe('/')
  })

  it('never leaves the site, whatever comes in', () => {
    const parts = [
      '/',
      '\\',
      '.',
      '..',
      '%2e',
      '\t',
      '\n',
      ' ',
      '@',
      ':',
      'https:',
      'evil.example',
      '?',
      '#',
    ]

    for (const a of parts) {
      for (const b of parts) {
        for (const c of parts) {
          for (const d of parts) {
            const next = safeNext(`/${a}${b}${c}${d}`)
            const origin = new URL(next, 'https://ark.example.com').origin

            expect(origin, JSON.stringify([a, b, c, d])).toBe('https://ark.example.com')
          }
        }
      }
    }
  })
})

describe('loginPath', () => {
  it('remembers where the visitor was going', () => {
    expect(loginPath({ pathname: '/settings', search: '?tab=mail&x=1' })).toBe(
      '/login?next=%2Fsettings%3Ftab%3Dmail%26x%3D1',
    )
    expect(loginPath({ pathname: '/', search: '' })).toBe('/login')
    expect(loginPath({ pathname: '//evil.example', search: '' })).toBe('/login')
  })
})

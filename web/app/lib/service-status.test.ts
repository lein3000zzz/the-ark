import { describe, expect, it } from 'vitest'

import { describeCertificate, formatUptime } from './service-status'

const now = Date.parse('2026-01-01T12:00:00Z')
const inHours = (hours: number) => new Date(now + hours * 3_600_000).toISOString()

describe('describeCertificate', () => {
  it.each([
    [62 * 24 + 5, 'TLS 62d', 'ok'],
    [14 * 24, 'TLS 14d', 'ok'],
    [14 * 24 - 1, 'TLS 13d', 'soon'],
    [5, 'TLS <1d', 'soon'],
    [0, 'TLS expired', 'expired'],
    [-500, 'TLS expired', 'expired'],
  ])('says of %d hours: %s', (hours, label, state) => {
    expect(describeCertificate(inHours(hours), now)).toEqual({ label, state })
  })

  it('says nothing without one', () => {
    expect(describeCertificate(undefined, now)).toBeNull()
    expect(describeCertificate('soon', now)).toBeNull()
  })
})

it('writes an uptime', () => {
  expect([100, 99.9, 50, 0].map(formatUptime)).toEqual(['100%', '99.9%', '50.0%', '0.0%'])
})

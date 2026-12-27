import { describe, expect, it } from 'vitest'

import type { AuditBody } from '~/api/client'

import { ingressOf, summarize } from './audit'

const entry = {
  ip_address: '203.0.113.9',
  via_cloudflare: false,
  via_tailnet: false,
} as AuditBody

describe('ingressOf', () => {
  it('names the way in', () => {
    expect(ingressOf({ ...entry, via_cloudflare: true })).toBe('Cloudflare')
    expect(ingressOf({ ...entry, via_tailnet: true })).toBe('Tailnet')
    expect(ingressOf(entry)).toBe('Direct')
    expect(ingressOf({ ...entry, ip_address: '' })).toBe('Server')
  })
})

describe('summarize', () => {
  it('puts everything on one line', () => {
    expect(summarize({})).toBe('')
    expect(
      summarize({ sent: true, host: 'mail.example.com', security: { trusted_device_days: 7 } }),
    ).toBe('host: mail.example.com, security › trusted device days: 7, sent: yes')
  })
})

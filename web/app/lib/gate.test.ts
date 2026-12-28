import { describe, expect, it } from 'vitest'

import type { MeReport, MetaReport } from '~/api/client'

import { gate } from './gate'

const meta: MetaReport = {
  name: 'The Ark',
  version: '1',
  commit: 'abc',
  publicUrl: 'https://ark.example.com',
  auth: { enabled: true, setup: 'complete' },
  setup_required: false,
  mail_configured: true,
}
const me = { recovery_codes_left: 3 } as MeReport
const url = new URL('https://ark.example.com/settings?tab=mail')

describe('gate', () => {
  it('opens for someone signed in', () => {
    expect(gate(meta, { state: 'signed-in', me }, url)).toEqual({
      state: 'open',
      me,
      mailConfigured: true,
    })
  })

  it('sends everyone to the setup while there is no account', () => {
    expect(gate({ ...meta, setup_required: true }, { state: 'signed-out' }, url)).toEqual({
      state: 'redirect',
      to: '/setup',
    })
  })

  it('sends a visitor to sign in and back', () => {
    expect(gate(meta, { state: 'signed-out' }, url)).toEqual({
      state: 'redirect',
      to: '/login?next=%2Fsettings%3Ftab%3Dmail',
    })
  })

  it('redirects nowhere while the API fails', () => {
    expect(gate(null, { state: 'unavailable' }, url)).toEqual({ state: 'unavailable' })
    expect(gate(meta, { state: 'unavailable' }, url)).toEqual({ state: 'unavailable' })
    expect(gate(null, { state: 'signed-out' }, url)).toEqual({ state: 'unavailable' })
  })
})

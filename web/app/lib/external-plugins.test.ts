import { describe, expect, it } from 'vitest'

import { isUnsandboxed, missingPermissions, PERMISSIONS, scanSummary } from './external-plugins'
import { externalOf, hostOf } from './external-plugins.fixture'

describe('missingPermissions', () => {
  it('has what was not allowed yet', () => {
    expect(missingPermissions(externalOf())).toEqual([])
    expect(missingPermissions(externalOf({ approved_permissions: ['network:outbound'] }))).toEqual([
      'secrets:read',
    ])
  })

  it('knows what each of them means', () => {
    for (const { title, text } of Object.values(PERMISSIONS)) {
      expect(title).toBeTruthy()
      expect(text).toBeTruthy()
    }
  })
})

describe('isUnsandboxed', () => {
  it('goes by how a plugin runs, and otherwise by how it would', () => {
    const none = hostOf({ sandbox_available: false })

    expect(isUnsandboxed(externalOf(), hostOf())).toBe(false)
    expect(isUnsandboxed(externalOf({ sandboxed: false }), none)).toBe(true)

    const stopped = externalOf({ status: 'stopped', sandboxed: false, allow_unsandboxed: true })

    expect(isUnsandboxed(stopped, none)).toBe(true)
    expect(isUnsandboxed(stopped, hostOf())).toBe(false)
    expect(isUnsandboxed({ ...stopped, allow_unsandboxed: false }, none)).toBe(false)
  })
})

describe('scanSummary', () => {
  it('says what is new, and what is wrong', () => {
    expect(scanSummary([], [], [])).toBe('There is nothing new in the directory.')
    expect(scanSummary(['a', 'b'], ['c'], [{ id: 'd', reason: 'Its program is missing.' }])).toBe(
      'New: a, b. Updated: c. d: Its program is missing.',
    )
  })
})

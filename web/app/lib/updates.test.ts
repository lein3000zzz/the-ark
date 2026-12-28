import { describe, expect, it } from 'vitest'

import {
  bannerVersion,
  DISMISSED_KEY,
  manualCommands,
  outcomeOf,
  readDismissed,
  standingOf,
  writeDismissed,
} from './updates'
import { jobOf, reportOf } from './updates.fixture'

describe('standingOf', () => {
  it('compares only releases', () => {
    expect(standingOf(reportOf())).toBe('available')
    expect(standingOf(reportOf({ update_available: false }))).toBe('current')
    expect(standingOf(reportOf({ update_available: false, latest: undefined }))).toBe('unknown')
    expect(standingOf(reportOf({ update_available: false, current_version: 'dev' }))).toBe(
      'own-build',
    )
  })
})

describe('bannerVersion', () => {
  it('reminds of a version until it is dismissed', () => {
    expect(bannerVersion(reportOf(), null)).toBe('1.1.0')
    expect(bannerVersion(reportOf(), '1.0.5')).toBe('1.1.0')
    expect(bannerVersion(reportOf(), '1.1.0')).toBeNull()
  })

  it('is silent when there is nothing to do', () => {
    expect(bannerVersion(null, null)).toBeNull()
    expect(bannerVersion(reportOf({ update_available: false }), null)).toBeNull()
    expect(bannerVersion(reportOf({ job: jobOf({ status: 'running' }) }), null)).toBeNull()
  })
})

const blocked = () => {
  throw new Error('denied')
}

describe('the dismissed version', () => {
  it('is kept, if the browser keeps anything', () => {
    const kept = new Map<string, string>()
    const storage = () => ({
      getItem: (key: string) => kept.get(key) ?? null,
      setItem: (key: string, value: string) => void kept.set(key, value),
    })
    expect(readDismissed(storage)).toBeNull()
    writeDismissed(storage, '1.1.0')
    expect(kept.get(DISMISSED_KEY)).toBe('1.1.0')
    expect(readDismissed(storage)).toBe('1.1.0')

    writeDismissed(blocked, '1.1.0')
    expect(readDismissed(blocked)).toBeNull()
  })
})

describe('outcomeOf', () => {
  it('says how an update ended', () => {
    expect(outcomeOf(jobOf({ status: 'idle' }))).toBeNull()
    expect(outcomeOf(jobOf({ status: 'running' }))).toBeNull()
    expect(outcomeOf(jobOf({ status: 'succeeded' }))).toBe('Updated to 1.1.0')
    expect(outcomeOf(jobOf({ status: 'rolled_back' }))).toContain('rolled back')
    expect(outcomeOf(jobOf({ status: 'failed' }))).toContain('failed')
  })
})

describe('manualCommands', () => {
  it('names the version', () => {
    expect(manualCommands('1.1.0')).toContain('ARK_VERSION=1.1.0')
  })
})

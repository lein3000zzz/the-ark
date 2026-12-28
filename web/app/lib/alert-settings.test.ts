import { describe, expect, it } from 'vitest'

import { settingsOf } from './alert-rules.fixture'
import { settingsRequest, zoneChoices, zoneFor } from './alert-settings'

describe('settingsRequest', () => {
  it('changes one part and keeps the other', () => {
    const quiet_hours = { enabled: true, start: '22:00', end: '07:00', timezone: 'Europe/Berlin' }
    const saved = settingsOf({ heartbeat_enabled: true, heartbeat_interval_sec: 60, quiet_hours })

    expect(settingsRequest(saved, { heartbeat_enabled: false })).toEqual({
      quiet_hours,
      heartbeat_enabled: false,
      heartbeat_interval_sec: 60,
    })
  })
})

describe('the time zone', () => {
  const { quiet_hours } = settingsOf()

  it('is that of the browser until someone chooses', () => {
    expect(zoneFor(quiet_hours, 'Asia/Tokyo')).toBe('Asia/Tokyo')
    // On the server, nobody knows.
    expect(zoneFor(quiet_hours, '')).toBe('UTC')
    expect(zoneFor({ ...quiet_hours, enabled: true }, 'Asia/Tokyo')).toBe('UTC')
    expect(zoneFor({ ...quiet_hours, timezone: 'Europe/Berlin' }, 'Asia/Tokyo')).toBe(
      'Europe/Berlin',
    )
  })

  it('can always be the one that is saved', () => {
    expect(zoneChoices(['Asia/Tokyo'], 'Europe/Kyiv', 'Asia/Tokyo')).toEqual([
      'Asia/Tokyo',
      'Europe/Kyiv',
      'UTC',
    ])
  })
})

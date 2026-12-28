import { describe, expect, it } from 'vitest'

import {
  DEFAULT_APPEARANCE,
  PALETTES,
  parseAppearance,
  serializeAppearance,
  THEMES,
} from './appearance'

describe('appearance cookie', () => {
  it('reads back every choice it writes', () => {
    for (const theme of THEMES) {
      for (const palette of PALETTES) {
        const cookie = serializeAppearance({ theme, palette }, false).split(';')[0]!

        expect(parseAppearance(cookie)).toEqual({ theme, palette })
        expect(parseAppearance(`a=1; ${cookie}; b=2`)).toEqual({ theme, palette })
      }
    }
  })

  it.each([
    null,
    '',
    'other=dark.soft',
    'xark_appearance=dark.soft',
    'ark_appearance=',
    'ark_appearance="><script>.x',
  ])('falls back to the default for %j', (header) => {
    expect(parseAppearance(header)).toEqual(DEFAULT_APPEARANCE)
  })

  it('keeps the valid half of a damaged value', () => {
    expect(parseAppearance('ark_appearance=dark.neon')).toEqual({ theme: 'dark', palette: 'stark' })
    expect(parseAppearance('ark_appearance=.soft')).toEqual({ theme: 'system', palette: 'soft' })
  })

  it('holds for the whole site, and stays off plain HTTP where there is HTTPS', () => {
    const cookie = serializeAppearance({ theme: 'dark', palette: 'soft' }, true)

    expect(cookie).toMatch(
      /^ark_appearance=dark\.soft; Path=\/; Max-Age=\d+; SameSite=Lax; Secure$/,
    )
    expect(serializeAppearance({ theme: 'dark', palette: 'soft' }, false)).not.toContain('Secure')
  })
})

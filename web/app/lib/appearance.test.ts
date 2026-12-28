import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

import {
  DEFAULT_APPEARANCE,
  DEFAULT_HUE,
  PALETTES,
  parseAppearance,
  serializeAppearance,
  THEMES,
} from './appearance'

describe('appearance cookie', () => {
  it('reads back every choice it writes', () => {
    for (const theme of THEMES) {
      for (const palette of PALETTES) {
        for (const accent of [null, 0, 7, 210, 360]) {
          const chosen = { theme, palette, accent }
          const cookie = serializeAppearance(chosen, false).split(';')[0]!

          expect(parseAppearance(cookie)).toEqual(chosen)
          expect(parseAppearance(`a=1; ${cookie}; b=2`)).toEqual(chosen)
        }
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
    expect(parseAppearance('ark_appearance=dark.neon')).toEqual({
      theme: 'dark',
      palette: 'stark',
      accent: null,
    })
    expect(parseAppearance('ark_appearance=.soft')).toEqual({
      theme: 'system',
      palette: 'soft',
      accent: null,
    })
  })

  it('reads what was written before there was a hue', () => {
    expect(parseAppearance('ark_appearance=dark.stark')).toEqual({
      theme: 'dark',
      palette: 'stark',
      accent: null,
    })
  })

  it.each(['', '-1', '361', '999', '1e2', '12.5', 'NaN', '0x10', ' 7', '2100', '7)', '210.'])(
    'does not take %j for a hue, and keeps the rest',
    (hue) => {
      expect(parseAppearance(`ark_appearance=dark.soft.${hue}`)).toMatchObject({
        theme: 'dark',
        accent: null,
      })
    },
  )

  it.each([-1, 361, 12.5, Number.NaN, Number.POSITIVE_INFINITY])('does not write %d', (accent) => {
    expect(serializeAppearance({ theme: 'dark', palette: 'soft', accent }, false)).toMatch(
      /^ark_appearance=dark\.soft;/,
    )
  })

  it('writes a hue after the others, and none as before', () => {
    const look = { theme: 'dark', palette: 'stark' } as const

    expect(serializeAppearance({ ...look, accent: 210 }, false)).toMatch(
      /^ark_appearance=dark\.stark\.210;/,
    )
    expect(serializeAppearance({ ...look, accent: null }, false)).toMatch(
      /^ark_appearance=dark\.stark;/,
    )
  })

  it('knows the hue that the stylesheet starts with', () => {
    const css = readFileSync(new URL('../app.css', import.meta.url), 'utf8')

    expect(css).toContain(`--accent-h: ${DEFAULT_HUE};`)
  })

  it('holds for the whole site, and stays off plain HTTP where there is HTTPS', () => {
    const cookie = serializeAppearance({ theme: 'dark', palette: 'soft', accent: null }, true)

    expect(cookie).toMatch(
      /^ark_appearance=dark\.soft; Path=\/; Max-Age=\d+; SameSite=Lax; Secure$/,
    )
    expect(
      serializeAppearance({ theme: 'dark', palette: 'soft', accent: null }, false),
    ).not.toContain('Secure')
  })
})

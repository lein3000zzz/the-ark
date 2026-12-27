import { describe, expect, it } from 'vitest'

import { documentAttributes, documentLook } from './document'

const look = (path: string, cookie = '') =>
  documentLook(new Request(`https://ark.example.com${path}`, { headers: { Cookie: cookie } }))

describe('documentLook', () => {
  it('follows the cookie on a page', () => {
    expect(look('/?theme=light', 'ark_appearance=dark.soft')).toEqual({
      theme: 'dark',
      palette: 'soft',
      accent: null,
      surface: null,
    })
  })

  it('follows the address in an embed, whatever the visitor chose', () => {
    const cookie = 'ark_appearance=dark.soft'

    expect(look('/embed/health?theme=light&accent=30&bg=transparent', cookie)).toEqual({
      theme: 'light',
      palette: 'stark',
      accent: 30,
      surface: 'transparent',
    })
    expect(look('/embed/health', cookie)).toMatchObject({ theme: 'system', surface: 'solid' })
  })

  it('does not take a page with a similar name for an embed', () => {
    expect(look('/embeds?theme=dark').surface).toBeNull()
  })
})

describe('documentAttributes', () => {
  it('leaves the theme to the stylesheet when it follows the system', () => {
    expect(documentAttributes(look('/'))).toEqual({
      'data-theme': undefined,
      'data-palette': 'stark',
      'data-surface': undefined,
      style: undefined,
    })
  })

  it('sets what was chosen', () => {
    expect(documentAttributes(look('/embed/health?theme=dark&palette=soft&accent=0'))).toEqual({
      'data-theme': 'dark',
      'data-palette': 'soft',
      'data-surface': 'solid',
      style: { '--accent-h': 0 },
    })
  })
})

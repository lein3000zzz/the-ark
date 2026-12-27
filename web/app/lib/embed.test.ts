import { describe, expect, it } from 'vitest'

import { embedHeaders, framePolicy, parseEmbedOptions } from './embed'

const parse = (query: string) => parseEmbedOptions(new URLSearchParams(query))

describe('parseEmbedOptions', () => {
  it('has defaults', () => {
    expect(parse('')).toEqual({
      theme: 'system',
      palette: 'stark',
      accent: null,
      transparent: false,
    })
  })

  it('reads every option', () => {
    expect(parse('theme=dark&palette=soft&accent=120&bg=transparent')).toEqual({
      theme: 'dark',
      palette: 'soft',
      accent: 120,
      transparent: true,
    })
    expect(parse('theme=light').theme).toBe('light')
    expect(parse('theme=auto').theme).toBe('system')
  })

  it.each([
    ['0', 0],
    ['360', 360],
    ['12.5', 12.5],
  ])('takes the hue %s', (raw, hue) => {
    expect(parse(`accent=${raw}`).accent).toBe(hue)
  })

  it.each(['361', '-1', '1e2', '0x10', 'NaN', '', ' 20', '20)', '1;color:red', 'var(--x)'])(
    'refuses the hue %j',
    (raw) => {
      expect(parseEmbedOptions(new URLSearchParams({ accent: raw })).accent).toBeNull()
    },
  )

  it.each(['theme=constructor', 'theme=__proto__', 'theme=toString', 'theme=DARK', 'theme=x'])(
    'ignores %s',
    (query) => {
      expect(parse(query).theme).toBe('system')
    },
  )

  it('ignores an unknown palette and background', () => {
    expect(parse('palette=neon&bg=url(x)')).toMatchObject({ palette: 'stark', transparent: false })
  })
})

describe('framePolicy', () => {
  it('leaves an embed for everyone alone', () => {
    expect(framePolicy([])).toBeNull()
    expect(embedHeaders([])).toEqual({ 'Cache-Control': 'no-store', 'X-Robots-Tag': 'noindex' })
  })

  it('names the sites, and always this one', () => {
    const origins = ['https://notes.example.com', 'http://10.0.0.5:8080']
    const policy = "frame-ancestors 'self' https://notes.example.com http://10.0.0.5:8080"

    expect(framePolicy(origins)).toBe(policy)
    expect(embedHeaders(origins)).toMatchObject({ 'Content-Security-Policy': policy })
  })

  it.each([
    '*',
    'https://*.example.com',
    'https://a.example; script-src *',
    'https://a.example\r\nX-Evil: 1',
    'https://a.example https://b.example',
    'https://a.example/',
    'javascript:alert(1)',
    '',
  ])('allows nothing more for %j', (origin) => {
    expect(framePolicy([origin])).toBe("frame-ancestors 'self'")
  })
})

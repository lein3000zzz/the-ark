import { isPalette, type Palette, type Theme } from './appearance'

/** How the page that shows an embed wants it to look, from the embed's address. */
export interface EmbedOptions {
  theme: Theme
  palette: Palette
  /** The accent's hue in degrees, or null for the usual one. */
  accent: number | null
  transparent: boolean
}

export const EMBED_PREFIX = '/embed/'

const EMBED_THEMES: Record<string, Theme> = { light: 'light', dark: 'dark', auto: 'system' }

/**
 * Reads theme, palette, accent and bg. The address is anyone's to write, so only known
 * words and a number come out of it, never a text that could end up in a style.
 */
export function parseEmbedOptions(params: URLSearchParams): EmbedOptions {
  const theme = params.get('theme') ?? ''
  const palette = params.get('palette')

  return {
    theme: Object.hasOwn(EMBED_THEMES, theme) ? EMBED_THEMES[theme]! : 'system',
    palette: isPalette(palette) ? palette : 'stark',
    accent: parseHue(params.get('accent')),
    transparent: params.get('bg') === 'transparent',
  }
}

function parseHue(raw: string | null): number | null {
  if (raw === null || !/^\d{1,3}(\.\d{1,2})?$/.test(raw)) {
    return null
  }

  const hue = Number(raw)

  return hue <= 360 ? hue : null
}

const ORIGIN = /^https?:\/\/[a-z0-9_.-]+(:\d{1,5})?$/

/**
 * The policy that says which sites may frame an embed, or null when any may. The API has checked
 * the list; here, whatever could be more than the name of a site is left out, which allows less.
 */
export function framePolicy(origins: string[]): string | null {
  return origins.length === 0
    ? null
    : ['frame-ancestors', "'self'", ...origins.filter((origin) => ORIGIN.test(origin))].join(' ')
}

/** The headers of an embed's page. */
export function embedHeaders(origins: string[]): Record<string, string> {
  const policy = framePolicy(origins)

  return {
    'Cache-Control': 'no-store',
    'X-Robots-Tag': 'noindex',
    ...(policy && { 'Content-Security-Policy': policy }),
  }
}

export const THEMES = ['system', 'light', 'dark'] as const
export const PALETTES = ['stark', 'soft'] as const

export type Theme = (typeof THEMES)[number]
export type Palette = (typeof PALETTES)[number]

export interface Appearance {
  theme: Theme
  palette: Palette
  /** The accent's hue in whole degrees, or null for the usual one. */
  accent: number | null
}

export const DEFAULT_APPEARANCE: Appearance = { theme: 'system', palette: 'stark', accent: null }

/** The usual hue, which is --accent-h in app.css. */
export const DEFAULT_HUE = 195
export const MAX_HUE = 360

const COOKIE_NAME = 'ark_appearance'
const COOKIE_MAX_AGE = 60 * 60 * 24 * 365

export function isTheme(value: unknown): value is Theme {
  return THEMES.includes(value as Theme)
}

export function isPalette(value: unknown): value is Palette {
  return PALETTES.includes(value as Palette)
}

export function isHue(value: unknown): value is number {
  return Number.isInteger(value) && (value as number) >= 0 && (value as number) <= MAX_HUE
}

/** Only digits, so that nothing else can end up in a style. */
function parseHue(raw: string | undefined): number | null {
  const hue = /^\d{1,3}$/.test(raw ?? '') ? Number(raw) : null

  return isHue(hue) ? hue : null
}

/** Reads the choice from a Cookie header. Whatever is missing or unknown is the default. */
export function parseAppearance(cookieHeader: string | null): Appearance {
  const prefix = `${COOKIE_NAME}=`
  const pair = (cookieHeader ?? '')
    .split(';')
    .map((part) => part.trim())
    .find((part) => part.startsWith(prefix))
  const [theme, palette, accent, ...rest] = pair?.slice(prefix.length).split('.') ?? []

  return {
    theme: isTheme(theme) ? theme : DEFAULT_APPEARANCE.theme,
    palette: isPalette(palette) ? palette : DEFAULT_APPEARANCE.palette,
    accent: rest.length === 0 ? parseHue(accent) : DEFAULT_APPEARANCE.accent,
  }
}

/**
 * The cookie that keeps the choice for a year, for document.cookie. The browser writes it, so
 * a choice needs no request and cannot fail with one; the server reads it on the next page.
 */
export function serializeAppearance(
  { theme, palette, accent }: Appearance,
  secure: boolean,
): string {
  // As it was before there was a hue to choose, unless there is one.
  const value = [theme, palette, ...(isHue(accent) ? [accent] : [])].join('.')
  const cookie = `${COOKIE_NAME}=${value}; Path=/; Max-Age=${COOKIE_MAX_AGE}; SameSite=Lax`

  return secure ? `${cookie}; Secure` : cookie
}

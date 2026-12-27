export const THEMES = ['system', 'light', 'dark'] as const
export const PALETTES = ['stark', 'soft'] as const

export type Theme = (typeof THEMES)[number]
export type Palette = (typeof PALETTES)[number]

export interface Appearance {
  theme: Theme
  palette: Palette
}

export const DEFAULT_APPEARANCE: Appearance = { theme: 'system', palette: 'stark' }

const COOKIE_NAME = 'ark_appearance'
const COOKIE_MAX_AGE = 60 * 60 * 24 * 365

export function isTheme(value: unknown): value is Theme {
  return THEMES.includes(value as Theme)
}

export function isPalette(value: unknown): value is Palette {
  return PALETTES.includes(value as Palette)
}

/** Reads the choice from a Cookie header. Whatever is missing or unknown is the default. */
export function parseAppearance(cookieHeader: string | null): Appearance {
  const prefix = `${COOKIE_NAME}=`
  const pair = (cookieHeader ?? '')
    .split(';')
    .map((part) => part.trim())
    .find((part) => part.startsWith(prefix))
  const [theme, palette] = pair?.slice(prefix.length).split('.') ?? []

  return {
    theme: isTheme(theme) ? theme : DEFAULT_APPEARANCE.theme,
    palette: isPalette(palette) ? palette : DEFAULT_APPEARANCE.palette,
  }
}

/**
 * The cookie that keeps the choice for a year, for document.cookie. The browser writes it, so
 * a choice needs no request and cannot fail with one; the server reads it on the next page.
 */
export function serializeAppearance({ theme, palette }: Appearance, secure: boolean): string {
  const cookie = `${COOKIE_NAME}=${theme}.${palette}; Path=/; Max-Age=${COOKIE_MAX_AGE}; SameSite=Lax`

  return secure ? `${cookie}; Secure` : cookie
}

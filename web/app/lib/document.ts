import type { CSSProperties } from 'react'

import { parseAppearance, type Appearance } from './appearance'
import { EMBED_PREFIX, parseEmbedOptions } from './embed'

/** What <html> needs for the first paint to be the right one. */
export interface DocumentLook extends Appearance {
  accent: number | null
  /** Only an embed has a surface: the page's own background, or none. */
  surface: 'solid' | 'transparent' | null
}

/** An embed looks as its address says, any other page as its visitor chose. */
export function documentLook(request: Request): DocumentLook {
  const url = new URL(request.url)

  if (url.pathname.startsWith(EMBED_PREFIX)) {
    const { theme, palette, accent, transparent } = parseEmbedOptions(url.searchParams)

    return { theme, palette, accent, surface: transparent ? 'transparent' : 'solid' }
  }

  return { ...parseAppearance(request.headers.get('Cookie')), accent: null, surface: null }
}

/** The attributes of <html>. No data-theme means the stylesheet follows the system. */
export function documentAttributes(look: DocumentLook) {
  return {
    'data-theme': look.theme === 'system' ? undefined : look.theme,
    'data-palette': look.palette,
    'data-surface': look.surface ?? undefined,
    style: look.accent === null ? undefined : ({ '--accent-h': look.accent } as CSSProperties),
  }
}

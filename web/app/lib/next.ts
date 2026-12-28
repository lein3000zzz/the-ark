const HERE = 'http://ark.invalid'
const FALLBACK = '/'

/** Pages that lead back to signing in. */
const AUTH_PAGES = new Set(['/login', '/setup'])

/**
 * Where to go after signing in, from ?next. Anyone can make a link with a ?next in it, so
 * only a path on this site comes out: read the way a browser would read it, and checked again
 * after that, as tidying a path up can turn it into the address of another site.
 */
export function safeNext(raw: string | null | undefined): string {
  if (!raw || !raw.startsWith('/') || hasUnsafeCharacters(raw)) {
    return FALLBACK
  }

  let url: URL

  try {
    url = new URL(raw, HERE)
  } catch {
    return FALLBACK
  }

  if (url.origin !== HERE || url.pathname.startsWith('//') || AUTH_PAGES.has(url.pathname)) {
    return FALLBACK
  }

  return url.pathname + url.search + url.hash
}

/** Browsers read a backslash as a slash and skip line breaks and tabs. */
function hasUnsafeCharacters(raw: string): boolean {
  return [...raw].some(
    (character) => character === '\\' || character <= ' ' || character === '\x7f',
  )
}

/** The sign-in page, for coming back to this address after it. */
export function loginPath({ pathname, search }: { pathname: string; search: string }): string {
  const next = safeNext(pathname + search)

  return next === FALLBACK ? '/login' : `/login?next=${encodeURIComponent(next)}`
}

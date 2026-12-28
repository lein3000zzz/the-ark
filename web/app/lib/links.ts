/**
 * The address, if it is safe to put into a page as a link. The API only stores such addresses;
 * this is for the day that something else gets one in.
 */
export function webAddress(raw: string): string | undefined {
  try {
    const { protocol, href } = new URL(raw)

    return protocol === 'http:' || protocol === 'https:' ? href : undefined
  } catch {
    return undefined
  }
}

/** A path of the dashboard. Browsers read //host and /\host as the address of another site. */
export function isPath(raw: string): boolean {
  return /^\/(?![/\\])/.test(raw)
}

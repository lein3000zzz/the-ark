import type { AuditBody } from '~/api/client'

export const AUDIT_PAGE = 50

/** Which way a request came in. */
export function ingressOf(entry: AuditBody): string {
  if (entry.via_cloudflare) {
    return 'Cloudflare'
  }

  if (entry.via_tailnet) {
    return 'Tailnet'
  }

  // What the server did itself, or an admin on its command line, has no address.
  return entry.ip_address ? 'Direct' : 'Server'
}

/** The details of an entry on one line. */
export function summarize(metadata: Record<string, unknown>, prefix = ''): string {
  return Object.entries(metadata)
    .toSorted(([a], [b]) => a.localeCompare(b, 'en'))
    .map(([key, value]) => {
      const name = prefix + key.replaceAll('_', ' ')

      if (typeof value === 'object' && value !== null && !Array.isArray(value)) {
        return summarize(value as Record<string, unknown>, `${name} › `)
      }

      if (typeof value === 'boolean') {
        return `${name}: ${value ? 'yes' : 'no'}`
      }

      return `${name}: ${typeof value === 'string' ? value : JSON.stringify(value)}`
    })
    .filter(Boolean)
    .join(', ')
}

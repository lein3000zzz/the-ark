/** How much longer a certificate is good for, in the words of a badge. */
export interface CertificateView {
  label: string
  /** Whether someone should look after it. */
  state: 'ok' | 'soon' | 'expired'
}

const DAY_MS = 24 * 60 * 60 * 1000

/** From how many days on a certificate should have been renewed. */
const SOON_DAYS = 14

/** What to say of a certificate, or null when there is none. */
export function describeCertificate(
  expires: string | null | undefined,
  now: number,
): CertificateView | null {
  const left = expires ? Date.parse(expires) - now : Number.NaN

  if (Number.isNaN(left)) {
    return null
  }

  if (left <= 0) {
    return { label: 'TLS expired', state: 'expired' }
  }

  const days = Math.floor(left / DAY_MS)

  return { label: days === 0 ? 'TLS <1d' : `TLS ${days}d`, state: days < SOON_DAYS ? 'soon' : 'ok' }
}

/** A percentage that the API has rounded down already. */
export const formatUptime = (percent: number): string =>
  `${percent === 100 ? '100' : percent.toFixed(1)}%`

/** Below this, a service was down for more than an hour of the day. */
export const LOW_UPTIME = 95

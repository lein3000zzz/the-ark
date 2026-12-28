import type { MeReport, MetaReport, SessionState } from '~/api/client'

import { loginPath } from './next'

/** What a visitor of the dashboard gets to see. */
export type Gate =
  | { state: 'open'; me: MeReport; mailConfigured: boolean }
  | { state: 'redirect'; to: string }
  /** The API cannot say. Sending the visitor to sign in would only bring them back here. */
  | { state: 'unavailable' }

export function gate(meta: MetaReport | null, session: SessionState, url: URL): Gate {
  if (meta?.setup_required) {
    return { state: 'redirect', to: '/setup' }
  }

  if (session.state === 'signed-out') {
    // Without knowing whether there is an account, neither page is the right one.
    return meta ? { state: 'redirect', to: loginPath(url) } : { state: 'unavailable' }
  }

  if (session.state === 'signed-in') {
    return { state: 'open', me: session.me, mailConfigured: meta?.mail_configured ?? false }
  }

  return { state: 'unavailable' }
}

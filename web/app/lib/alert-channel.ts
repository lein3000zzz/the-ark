import type { Outcome } from '~/api/attempt'
import type { AlertChannelBody, AlertLink } from '~/api/client'

import { webAddress } from './links'

type Values = Record<string, unknown>

/** The config with what was entered. What the form does not ask for stays, and what is empty goes. */
export function configWith(saved: Values, asked: string[], entered: Values): Values {
  const others = Object.entries(saved).filter(([key]) => !asked.includes(key))

  return { ...Object.fromEntries(others), ...entered }
}

/** The credentials to send. One that is left out keeps the saved one, and null removes it. */
export const secretWith = (entered: Values, removed: string[]): Values => ({
  ...Object.fromEntries(removed.map((key) => [key, null])),
  ...entered,
})

export const channelSettings = ({ name, enabled, config }: AlertChannelBody) => ({
  name,
  enabled,
  config,
})

/** What is used of a tab. */
type Tab = Pick<Window, 'close'> & { opener: unknown; location: Pick<Location, 'replace'> }

/**
 * Asks for the address that links a chat, and opens it in another tab. The tab has to be there
 * before the answer is, or the browser takes it for a pop-up that nobody asked for.
 */
export async function openInvitation(
  openTab: () => Tab | null,
  ask: () => Promise<Outcome<AlertLink> | null>,
): Promise<Outcome<AlertLink> | null> {
  const tab = openTab()

  if (tab) {
    // The other page has no business with this one.
    tab.opener = null
  }

  const outcome = await ask()
  const address = outcome?.ok ? webAddress(outcome.data.url) : undefined

  if (address) {
    tab?.location.replace(address)
  } else {
    tab?.close()
  }

  return outcome
}

/** Whether a chat has to be linked before anything can be sent. */
export const isWaiting = ({ linkable, linked_to }: AlertChannelBody): boolean =>
  linkable && !linked_to

/** Whether anything that fires reaches anyone. */
export const isReachable = (channel: AlertChannelBody): boolean =>
  channel.enabled && !isWaiting(channel)

import { describe, expect, it, vi } from 'vitest'

import {
  channelSettings,
  configWith,
  isReachable,
  isWaiting,
  openInvitation,
  secretWith,
} from './alert-channel'
import { channelOf } from './alert-rules.fixture'

const link = { url: 'https://t.me/ark_bot?start=abc', expires_at: '2026-01-02T12:10:00Z' }

function tabOf() {
  return { opener: {} as unknown, close: vi.fn(), location: { replace: vi.fn() } }
}

describe('openInvitation', () => {
  it('opens the tab before it asks, and leads it there after that', async () => {
    const tab = tabOf()
    const order: string[] = []
    const outcome = await openInvitation(
      () => {
        order.push('tab')

        return tab
      },
      async () => {
        order.push('ask')

        return { ok: true, data: link }
      },
    )

    expect(order).toEqual(['tab', 'ask'])
    expect(tab.opener).toBeNull()
    expect(tab.location.replace).toHaveBeenCalledWith(link.url)
    expect(tab.close).not.toHaveBeenCalled()
    expect(outcome).toEqual({ ok: true, data: link })
  })

  it('closes the tab when there is no link', async () => {
    const tab = tabOf()

    await openInvitation(
      () => tab,
      async () => ({ ok: false, status: 422, message: 'No.' }),
    )
    expect(tab.close).toHaveBeenCalled()
  })

  it('leads nowhere but to a web address', async () => {
    const tab = tabOf()

    await openInvitation(
      () => tab,
      // oxlint-disable-next-line no-script-url
      async () => ({ ok: true, data: { ...link, url: 'javascript:alert(1)' } }),
    )
    expect(tab.location.replace).not.toHaveBeenCalled()
    expect(tab.close).toHaveBeenCalled()
  })

  it('has the link all the same when the browser opens no tab', async () => {
    const outcome = await openInvitation(
      () => null,
      async () => ({ ok: true, data: link }),
    )

    expect(outcome).toEqual({ ok: true, data: link })
  })
})

describe('what is sent of a channel', () => {
  it('keeps what the form does not ask for, and drops what was emptied', () => {
    expect(configWith({ to: 'a', later: 1 }, ['to', 'prefix'], { prefix: 'x' })).toEqual({
      later: 1,
      prefix: 'x',
    })
  })

  it('removes a credential only when asked to', () => {
    expect(secretWith({}, [])).toEqual({})
    expect(secretWith({ url: 'x' }, ['signing_secret'])).toEqual({ url: 'x', signing_secret: null })
  })

  it('has no credentials when it is only turned on or off', () => {
    expect(Object.keys(channelSettings(channelOf()))).toEqual(['name', 'enabled', 'config'])
  })
})

describe('whether a channel reaches anyone', () => {
  it('needs a chat where there has to be one', () => {
    const { linked_to: _, ...unlinked } = channelOf()

    expect(isReachable(channelOf())).toBe(true)
    expect(isReachable(channelOf({ enabled: false }))).toBe(false)
    expect(isWaiting(unlinked)).toBe(true)
    expect(isReachable(unlinked)).toBe(false)
    expect(isReachable({ ...unlinked, linkable: false })).toBe(true)
  })
})

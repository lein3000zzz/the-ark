import { describe, expect, it } from 'vitest'

import type { AlertChannelBody } from '~/api/client'
import { channelKinds, channelOf, NOW } from '~/lib/alert-rules.fixture'
import { fieldOf, pluginOf } from '~/lib/plugins.fixture'
import { renderPage } from '~/lib/render.fixture'

import { ChannelForm, KindPicker } from './channel-dialog'
import { readChannel } from './channel-fields'
import { ChannelsTab } from './channels'
import { Invitation } from './telegram-link'

const kindOf = (id: string) => channelKinds().find((kind) => kind.id === id)!

const list = (...channels: AlertChannelBody[]) =>
  renderPage(
    <ChannelsTab list={{ channels, kinds: channelKinds() }} now={NOW} onReload={() => {}} />,
  )
const form = (id: string, channel: AlertChannelBody | null = null) =>
  renderPage(
    <ChannelForm kind={kindOf(id)} channel={channel} onClose={() => {}} onSaved={() => {}} />,
  )
const inputOf = (html: string, name: string): string =>
  html.match(new RegExp(`<input[^>]*name="${name.replace('.', '\\.')}"[^>]*>`))?.[0] ?? ''

function filled(values: Record<string, string>): FormData {
  const data = new FormData()

  for (const [name, value] of Object.entries(values)) {
    data.set(name, value)
  }

  return data
}

describe('the channels', () => {
  it('say how sending to them goes', () => {
    const html = list(channelOf({ last_error: 'The chat is gone' }))

    expect(html).toContain('My phone')
    expect(html).toContain('Linked to @ada')
    expect(html).toContain('Last sent 2026-01-02 10:00 UTC')
    expect(html).toContain('The last one failed: The chat is gone')
    expect(html).toContain('aria-label="Send a test to My phone"')
    expect(html).toContain('aria-label="Unlink My phone"')
    expect(html).not.toContain('Link Telegram')
  })

  it('offer to link a chat where there is none', () => {
    const { linked_to: _, ...unlinked } = channelOf({ last_sent_at: null })

    expect(list(unlinked)).toContain('Link Telegram')
    expect(list(unlinked)).toContain('Not linked to a chat yet')
    expect(list(unlinked)).toContain('Nothing sent yet')
    expect(list({ ...unlinked, enabled: false })).toContain('Turn the channel on to link a chat')
    expect(list(channelOf({ kind: 'email', linkable: false }))).not.toContain('Link Telegram')
  })

  it('say that there are none, or that nobody knows', () => {
    expect(list()).toContain('There are no channels yet')
    expect(renderPage(<ChannelsTab list={null} now={NOW} onReload={() => {}} />)).toContain(
      'The channels could not be loaded',
    )
  })

  it('are of one of the kinds that there are', () => {
    const html = renderPage(<KindPicker kinds={channelKinds()} onChoose={() => {}} />)

    expect(html.match(/<button/g)).toHaveLength(3)
  })
})

describe('the invitation', () => {
  const link = { url: 'https://t.me/ark_bot?start=abc', expires_at: '2026-01-02T12:09:30Z' }

  it('is a link to open or to copy, for as long as it works', () => {
    const html = renderPage(<Invitation link={link} now={NOW} />)

    expect(html).toContain('href="https://t.me/ark_bot?start=abc"')
    expect(html).toContain('aria-label="Copy https://t.me/ark_bot?start=abc"')
    expect(html).toContain('is over in 9 min')
  })

  it('is over after that', () => {
    const html = renderPage(<Invitation link={link} now={NOW + 600_000} />)

    expect(html).toContain('The link is over')
    expect(html).not.toContain('href')
  })
})

describe('the form of a channel', () => {
  it('asks for the token of a bot, and never shows it', () => {
    const fresh = form('telegram')
    const saved = form('telegram', channelOf({ config: { mode: 'webhook', bot_token: 'hunter2' } }))

    expect(fresh).toContain('@BotFather')
    expect(inputOf(fresh, 'secret.bot_token')).toContain('type="password"')
    expect(inputOf(fresh, 'secret.bot_token')).toContain('required')
    expect(fresh).toContain('Works everywhere')

    expect(inputOf(saved, 'secret.bot_token')).toContain('Saved. Leave blank to keep it')
    expect(inputOf(saved, 'secret.bot_token')).not.toContain('required')
    expect(saved).toContain('a public address that begins with https')
    expect(saved).toContain('the chat has to be linked again')
    expect(saved).not.toContain('hunter2')
  })

  it('says how a webhook is signed, and can remove the secret', () => {
    const html = form(
      'webhook',
      channelOf({
        kind: 'webhook',
        config: { timeout_sec: 5, allow_insecure_tls: true },
        secret_fields: ['url', 'signing_secret'],
      }),
    )

    expect(html).toContain('X-Ark-Signature-256')
    expect(html).toContain('HMAC-SHA256')
    expect(inputOf(html, 'config.timeout_sec')).toContain('value="5"')
    expect(inputOf(html, 'config.allow_insecure_tls')).toContain('checked')
    expect(inputOf(html, 'remove.signing_secret')).not.toBe('')
    // Nothing could be sent without the address.
    expect(inputOf(html, 'remove.url')).toBe('')
  })

  it('has the fields of any other kind', () => {
    const kind = pluginOf({
      id: 'pager',
      name: 'Pager',
      config_schema: [fieldOf({ key: 'room', label: 'Room', required: true })],
      secret_schema: [
        fieldOf({ key: 'pem', label: 'Private key', type: 'textarea', secret: true }),
      ],
    })
    const html = renderPage(
      <ChannelForm kind={kind} channel={null} onClose={() => {}} onSaved={() => {}} />,
    )

    expect(inputOf(html, 'config.room')).toContain('required')
    expect(html).toContain('name="secret.pem"')
  })
})

describe('readChannel', () => {
  it('sends the credentials that were entered', () => {
    expect(
      readChannel(
        filled({
          name: 'Hook',
          enabled: 'on',
          'config.timeout_sec': '5',
          'secret.url': 'https://hooks.example.com/ark',
          'secret.signing_secret': '',
        }),
        kindOf('webhook'),
        null,
      ),
    ).toEqual({
      name: 'Hook',
      enabled: true,
      config: { timeout_sec: 5, allow_insecure_tls: false },
      secret: { url: 'https://hooks.example.com/ark' },
    })
  })

  it('keeps those that are saved when nothing is entered', () => {
    const body = readChannel(
      filled({ name: 'My phone', 'config.mode': 'webhook', 'secret.bot_token': '' }),
      kindOf('telegram'),
      channelOf(),
    )

    expect(body).toEqual({
      name: 'My phone',
      enabled: false,
      config: { mode: 'webhook', chat_id: '1' },
    })
  })

  it('removes one when asked to', () => {
    expect(
      readChannel(
        filled({ name: 'Hook', 'remove.signing_secret': 'on' }),
        kindOf('webhook'),
        channelOf({ kind: 'webhook', config: { timeout_sec: 5 } }),
      ),
    ).toEqual({
      name: 'Hook',
      enabled: false,
      config: { allow_insecure_tls: false },
      secret: { signing_secret: null },
    })
  })
})

import { Unlink } from 'lucide-react'
import { useState } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type AlertChannelBody,
  type AlertLink,
} from '~/api/client'
import { CopyButton } from '~/components/copy-button'
import { ExternalLink } from '~/components/external-link'
import { openInvitation } from '~/lib/alert-channel'
import { formatDateTime } from '~/lib/health'
import { formatUntil } from '~/lib/units'
import { useApi } from '~/lib/use-api'

import { Failure } from './parts'
import { useAct } from './use-act'

interface TelegramLinkProps {
  channel: AlertChannelBody
  /** The time in milliseconds. */
  now: number
  onChanged: () => void
}

/** Links a chat to a channel. That it is linked is heard of live, as it happens in Telegram. */
export function TelegramLink({ channel, now, onChanged }: TelegramLinkProps) {
  const { busy, run } = useApi()
  const [link, setLink] = useState<AlertLink | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const { id, name, enabled, linked_to } = channel

  // It works once. Should the chat be unlinked later, this one is of no use.
  if (linked_to && link) {
    setLink(null)
  }

  async function start() {
    if (busy) {
      return
    }

    setFailure(null)

    const outcome = await openInvitation(
      () => window.open('about:blank', '_blank'),
      () =>
        // Telegram is asked for the name of the bot first.
        run(() =>
          createBrowserClient(CONNECTOR_TIMEOUT_MS).POST(
            '/api/v1/alerts/channels/{id}/telegram/link',
            { params: { path: { id } } },
          ),
        ),
    )

    if (outcome?.ok) {
      setLink(outcome.data)
    } else if (outcome) {
      setFailure(outcome.message)
    }
  }

  if (linked_to) {
    return <Linked channel={channel} onChanged={onChanged} />
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] justify-items-start gap-2">
      <button
        type="button"
        className="lein-button lein-button-small lein-button-primary"
        aria-label={`Link Telegram to ${name}`}
        aria-busy={busy}
        disabled={!enabled}
        onClick={() => void start()}
      >
        Link Telegram
      </button>
      {!enabled && (
        <p className="text-xs text-muted-foreground">Turn the channel on to link a chat.</p>
      )}
      <Failure text={failure} />
      <div className="w-full" aria-live="polite">
        {link && <Invitation link={link} now={now} />}
      </div>
    </div>
  )
}

export function Invitation({ link: { url, expires_at }, now }: { link: AlertLink; now: number }) {
  const left = formatUntil(expires_at, now)

  if (!left) {
    return <p className="lein-notice">The link is over. Make another one to try again.</p>
  }

  return (
    <div className="lein-notice">
      <b>Press Start in Telegram</b>
      <span>
        This page notices once you have. If no tab has opened, use{' '}
        <ExternalLink to={url}>this link</ExternalLink>, or open it on your phone:
      </span>
      <span className="my-1 min-w-0 break-all">
        <CopyButton text={url} />
      </span>
      <span className="text-xs" title={formatDateTime(expires_at)}>
        It works once, and is over {left}. Whoever opens it gets the alerts.
      </span>
    </div>
  )
}

function Linked({ channel, onChanged }: Omit<TelegramLinkProps, 'now'>) {
  const { busy, failure, act } = useAct(onChanged)
  const [asked, setAsked] = useState(false)
  const { id, name } = channel

  return (
    <>
      <button
        type="button"
        className={`lein-button lein-button-small justify-self-start ${
          asked ? 'lein-button-danger' : ''
        }`}
        aria-label={asked ? undefined : `Unlink ${name}`}
        aria-busy={busy}
        onClick={() =>
          asked
            ? void act((client) =>
                client.POST('/api/v1/alerts/channels/{id}/telegram/unlink', {
                  params: { path: { id } },
                }),
              )
            : setAsked(true)
        }
      >
        <Unlink size={13} aria-hidden />
        {asked ? 'Really unlink this chat' : 'Unlink'}
      </button>
      <Failure text={failure} />
    </>
  )
}

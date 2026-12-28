import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type AlertChannelBody,
  type AlertChannelList,
  type PluginManifest,
} from '~/api/client'
import { MessageNotice, type Message } from '~/components/form'
import { channelSettings, isWaiting } from '~/lib/alert-channel'
import { kindName } from '~/lib/alert-words'
import { formatDateTime } from '~/lib/health'
import { useApi } from '~/lib/use-api'

import { ChannelDialog } from './channel-dialog'
import { ChannelIcon } from './channel-icon'
import { DeleteDialog, Failure, IconAction, LoadFailure, Toggle } from './parts'
import { TelegramLink } from './telegram-link'
import { useAct } from './use-act'

interface ChannelsTabProps {
  list: AlertChannelList | null
  /** The time in milliseconds. */
  now: number
  onReload: () => void
}

type Open = { what: 'new' } | { what: 'edit' | 'delete'; id: string } | null

/** Where alerts go. */
export function ChannelsTab({ list, now, onReload }: ChannelsTabProps) {
  const [open, setOpen] = useState<Open>(null)

  if (!list) {
    return <LoadFailure what="The channels" onRetry={onReload} />
  }

  const { channels, kinds } = list
  const about = open && open.what !== 'new' && channels.find(({ id }) => id === open.id)
  const add = (
    <button
      type="button"
      className="lein-button lein-button-small"
      onClick={() => setOpen({ what: 'new' })}
    >
      <Plus size={13} aria-hidden />
      Add channel
    </button>
  )

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">
          A rule goes to all of them, unless it names some.
        </p>
        {add}
      </div>
      {channels.length === 0 && (
        <div className="lein-notice">
          <b>There are no channels yet</b>
          Add one to be told of what fires in Telegram, by email, or by a request to another
          service.
        </div>
      )}
      <ul className="grid grid-cols-[minmax(0,1fr)] items-start gap-4 xl:grid-cols-2">
        {channels.map((channel) => (
          <Channel
            key={channel.id}
            channel={channel}
            kinds={kinds}
            now={now}
            onOpen={(what) => setOpen({ what, id: channel.id })}
            onChanged={onReload}
          />
        ))}
      </ul>

      {(open?.what === 'new' || (open?.what === 'edit' && about)) && (
        <ChannelDialog
          channel={about || null}
          kinds={kinds}
          onClose={() => setOpen(null)}
          onSaved={onReload}
        />
      )}
      {open?.what === 'delete' && about && (
        <DeleteDialog
          what="channel"
          id={about.id}
          name={about.name}
          onClose={() => setOpen(null)}
          onDone={onReload}
        />
      )}
    </div>
  )
}

interface ChannelProps {
  channel: AlertChannelBody
  kinds: PluginManifest[]
  now: number
  onOpen: (what: 'edit' | 'delete') => void
  onChanged: () => void
}

function Channel({ channel, kinds, now, onOpen, onChanged }: ChannelProps) {
  const { busy, failure, act } = useAct(onChanged)
  const { id, kind, name, enabled, linkable, linked_to, last_error, last_sent_at } = channel
  const waiting = isWaiting(channel)

  return (
    <li className="lein-box grid grid-cols-[minmax(0,1fr)] gap-3 p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span className="pt-0.5 text-muted-foreground">
            <ChannelIcon kind={kind} />
          </span>
          <div className="grid min-w-0 gap-1">
            <h2 className="text-sm font-medium break-words">{name}</h2>
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span className="lein-chip">{kindName(kinds, kind)}</span>
              {linked_to && <span className="break-all">Linked to {linked_to}</span>}
              {waiting && <span className="text-destructive">Not linked to a chat yet</span>}
              <span>
                {last_sent_at ? `Last sent ${formatDateTime(last_sent_at)}` : 'Nothing sent yet'}
              </span>
            </p>
          </div>
        </div>
        <label className="flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
          {enabled ? 'On' : 'Off'}
          <Toggle
            label={`${name} is turned on`}
            checked={enabled}
            busy={busy}
            onToggle={() =>
              void act((client) =>
                client.PUT('/api/v1/alerts/channels/{id}', {
                  params: { path: { id } },
                  body: { ...channelSettings(channel), enabled: !enabled },
                }),
              )
            }
          />
        </label>
      </div>
      {last_error && (
        <p className="text-xs break-words text-destructive">The last one failed: {last_error}</p>
      )}
      <Failure text={failure} />
      {linkable && kind === 'telegram' && (
        <TelegramLink channel={channel} now={now} onChanged={onChanged} />
      )}
      <ChannelActions channel={channel} waiting={waiting} onOpen={onOpen} onChanged={onChanged} />
    </li>
  )
}

interface ChannelActionsProps {
  channel: AlertChannelBody
  waiting: boolean
  onOpen: (what: 'edit' | 'delete') => void
  onChanged: () => void
}

function ChannelActions({
  channel: { id, name },
  waiting,
  onOpen,
  onChanged,
}: ChannelActionsProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function test() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/alerts/channels/{id}/test', {
        params: { path: { id } },
      }),
    )

    if (!outcome) {
      return
    }

    if (outcome.ok && outcome.data.ok) {
      setMessage({ kind: 'done', text: outcome.data.message || 'It was sent.' })
    } else {
      setMessage({
        kind: 'failed',
        text: outcome.ok ? (outcome.data.error ?? 'It was not sent.') : outcome.message,
      })
    }

    onChanged()
  }

  return (
    <>
      <MessageNotice message={message} />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          className="lein-button lein-button-small"
          aria-label={`Send a test to ${name}`}
          aria-busy={busy}
          onClick={() => void test()}
        >
          {waiting ? 'Test the token' : 'Send a test'}
        </button>
        <span className="flex gap-1">
          <IconAction label={`Edit ${name}`} onClick={() => onOpen('edit')}>
            <Pencil size={13} aria-hidden />
          </IconAction>
          <IconAction label={`Delete ${name}`} onClick={() => onOpen('delete')}>
            <Trash2 size={13} aria-hidden />
          </IconAction>
        </span>
      </div>
    </>
  )
}

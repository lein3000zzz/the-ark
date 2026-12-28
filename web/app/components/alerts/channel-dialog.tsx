import { useState, type FormEvent } from 'react'

import { createBrowserClient, type AlertChannelBody, type PluginManifest } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, type Message } from '~/components/form'
import { SwitchField } from '~/components/form-switch'
import { useApi } from '~/lib/use-api'

import { ChannelFields, readChannel } from './channel-fields'
import { ChannelIcon } from './channel-icon'

interface ChannelDialogProps {
  /** The channel to change, or null for a new one. */
  channel: AlertChannelBody | null
  kinds: PluginManifest[]
  onClose: () => void
  onSaved: () => void
}

export function ChannelDialog({ channel, kinds, onClose, onSaved }: ChannelDialogProps) {
  const [chosen, setChosen] = useState(channel?.kind ?? null)
  const kind = kinds.find(({ id }) => id === chosen)

  return (
    <Dialog
      title={channel ? 'Edit channel' : kind ? `Add ${kind.name}` : 'Add channel'}
      onClose={onClose}
    >
      {kind ? (
        <ChannelForm kind={kind} channel={channel} onClose={onClose} onSaved={onSaved} />
      ) : channel ? (
        <div className="lein-notice">
          <b>The plugin for this channel is not there</b>
          It can be deleted, or changed once the plugin is back.
        </div>
      ) : (
        <KindPicker kinds={kinds} onChoose={setChosen} />
      )}
    </Dialog>
  )
}

interface KindPickerProps {
  kinds: PluginManifest[]
  onChoose: (id: string) => void
}

export function KindPicker({ kinds, onChoose }: KindPickerProps) {
  return (
    <ul className="grid gap-3">
      {kinds.map(({ id, name, description }) => (
        <li key={id}>
          <button
            type="button"
            className="flex w-full cursor-pointer items-start gap-3 rounded-(--radius) border border-border p-4 text-left hover:border-foreground focus-visible:outline-2 focus-visible:outline-neon"
            onClick={() => onChoose(id)}
          >
            <span className="pt-0.5">
              <ChannelIcon kind={id} />
            </span>
            <span className="grid min-w-0 gap-0.5">
              <span className="text-sm font-medium">{name}</span>
              <span className="text-xs text-muted-foreground">{description}</span>
            </span>
          </button>
        </li>
      ))}
    </ul>
  )
}

interface ChannelFormProps {
  kind: PluginManifest
  channel: AlertChannelBody | null
  onClose: () => void
  onSaved: () => void
}

export function ChannelForm({ kind, channel, onClose, onSaved }: ChannelFormProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMessage(null)

    const body = readChannel(new FormData(event.currentTarget), kind, channel)
    const client = createBrowserClient()
    const outcome = await run(() =>
      channel
        ? client.PUT('/api/v1/alerts/channels/{id}', {
            params: { path: { id: channel.id } },
            body,
          })
        : client.POST('/api/v1/alerts/channels', { body: { kind: kind.id, ...body } }),
    )

    if (outcome?.ok) {
      onSaved()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <form
      method="post"
      className="grid grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(event) => void save(event)}
    >
      <Field
        label="Name"
        name="name"
        defaultValue={channel?.name ?? kind.name}
        maxLength={100}
        autoComplete="off"
        required
      />
      <ChannelFields kind={kind} channel={channel} />
      <SwitchField
        label="Turned on"
        name="enabled"
        defaultChecked={channel?.enabled ?? true}
        hint="Nothing is sent to it while it is off."
      />
      <MessageNotice message={message} />
      <div className="flex flex-wrap items-center gap-2">
        <SubmitButton busy={busy}>{channel ? 'Save' : 'Add'}</SubmitButton>
        <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
          Cancel
        </button>
      </div>
    </form>
  )
}

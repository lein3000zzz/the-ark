import { useState, type FormEvent, type ReactNode } from 'react'

import {
  createBrowserClient,
  type ConnectorBody,
  type ConnectorSettings,
  type SnapshotBody,
} from '~/api/client'
import { DeleteButton, Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { SwitchField } from '~/components/form-switch'
import type { ConnectorKind } from '~/lib/connector-page'
import { useApi } from '~/lib/use-api'

const DEFAULT_INTERVAL = 30

export interface ConnectorForm {
  kind: ConnectorKind
  /** What one is called, such as cluster. */
  noun: string
  /** Whether the fields need more room than usual. */
  wide?: boolean
  /** The fields for the config and the secret. What the connector said last may help with them. */
  fields: (connector: ConnectorBody | null, snapshot?: SnapshotBody | null) => ReactNode
  /** Reads those fields. A secret with only empty texts keeps the one that is saved. */
  read: (form: FormData) => Pick<ConnectorSettings, 'config' | 'secret'>
}

interface ConnectorDialogProps {
  form: ConnectorForm
  /** The connector to change, or null for a new one. */
  connector: ConnectorBody | null
  /** What it said last. */
  snapshot?: SnapshotBody | null
  onClose: () => void
  /** Gets the ID of what was saved, or null after it was deleted. */
  onSaved: (id: string | null) => void
}

export function ConnectorDialog({
  form,
  connector,
  snapshot,
  onClose,
  onSaved,
}: ConnectorDialogProps) {
  const { kind, noun, wide, fields, read } = form
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const [asked, setAsked] = useState(false)

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMessage(null)

    const data = new FormData(event.currentTarget)
    const client = createBrowserClient()
    const body: ConnectorSettings = {
      name: textOf(data, 'name'),
      enabled: data.has('enabled'),
      poll_interval_sec: Number(textOf(data, 'interval')),
      ...read(data),
    }
    const outcome = await run(() =>
      connector
        ? client.PUT('/api/v1/connectors/{id}', { params: { path: { id: connector.id } }, body })
        : client.POST('/api/v1/connectors', { body: { kind, ...body } }),
    )

    if (outcome?.ok) {
      onSaved(outcome.data.id)
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  async function remove(id: string) {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().DELETE('/api/v1/connectors/{id}', { params: { path: { id } } }),
    )

    // Someone else may have deleted it already.
    if (outcome?.ok || outcome?.status === 404) {
      onSaved(null)
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={connector ? `Edit ${noun}` : `Add ${noun}`} wide={wide} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void save(event)}>
        <div className="grid gap-4 sm:grid-cols-[1fr_9rem]">
          <Field
            label="Name"
            name="name"
            defaultValue={connector?.name}
            placeholder="Home"
            maxLength={100}
            autoComplete="off"
            required
          />
          <Field
            label="Read every (seconds)"
            name="interval"
            type="number"
            min={10}
            max={86400}
            defaultValue={connector?.poll_interval_sec ?? DEFAULT_INTERVAL}
            required
          />
        </div>
        {fields(connector, snapshot)}
        <SwitchField
          label="Read from it regularly"
          name="enabled"
          defaultChecked={connector?.enabled ?? true}
        />
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <SubmitButton busy={busy && !asked}>{connector ? 'Save' : 'Add'}</SubmitButton>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
          {connector && (
            <span className="ml-auto">
              <DeleteButton
                what={noun}
                busy={busy}
                asked={asked}
                onAsk={() => setAsked(true)}
                onDelete={() => void remove(connector.id)}
              />
            </span>
          )}
        </div>
      </form>
    </Dialog>
  )
}

interface SecretFieldProps {
  label: string
  name: string
  /** Whether one is saved, which an empty field keeps. */
  saved: boolean
  placeholder?: string
  hint?: ReactNode
}

/** A credential, which is never shown again once it is saved. */
export function SecretField({ label, name, saved, placeholder, hint }: SecretFieldProps) {
  return (
    <Field
      label={label}
      name={name}
      type="password"
      placeholder={saved ? 'Saved' : placeholder}
      hint={hint}
      maxLength={1024}
      // Not a password of this site, so nothing for the browser to fill in or to keep.
      autoComplete="off"
      data-1p-ignore
      data-lpignore="true"
      required={!saved}
    />
  )
}

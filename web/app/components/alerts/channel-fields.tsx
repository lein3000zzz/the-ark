import { useState, type ReactNode } from 'react'

import type { AlertChannelBody, AlertChannelSettings, PluginField } from '~/api/client'
import type { PluginManifest } from '~/api/client'
import { ExternalLink } from '~/components/external-link'
import { Field, textOf } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { readFields, SchemaFields } from '~/components/plugins/schema-form'
import { configWith, secretWith } from '~/lib/alert-channel'

/** What the names of the fields begin with, which are not those of the form itself. */
const CONFIG = 'config.'
const SECRET = 'secret.'
const REMOVE = 'remove.'

const MAX_SECRET = 2048

interface ChannelFieldsProps {
  kind: PluginManifest
  /** The channel to change, or null for a new one. */
  channel: AlertChannelBody | null
}

/** What a kind of channel asks for. Any kind has a form, made from what its plugin says. */
export function ChannelFields({ kind, channel }: ChannelFieldsProps) {
  if (kind.id === 'telegram') {
    return <TelegramFields kind={kind} channel={channel} />
  }

  const note = Object.hasOwn(NOTES, kind.id) ? NOTES[kind.id] : undefined

  return (
    <>
      <Secrets fields={kind.secret_schema} saved={channel?.secret_fields ?? []} />
      <SchemaFields
        fields={kind.config_schema}
        values={channel?.config ?? {}}
        prefix={CONFIG}
        fresh={!channel}
      />
      {note && <p className="text-xs text-muted-foreground">{note}</p>}
    </>
  )
}

const NOTES: Record<string, ReactNode> = {
  email: 'It is sent by the mail server of the settings.',
  webhook: (
    <>
      Each alert is a POST request with JSON. With a signing secret, the{' '}
      <code className="lein-code">X-Ark-Signature-256</code> header has the HMAC-SHA256 of the body,
      so that the other side can tell that it is from here.
    </>
  ),
}

interface SecretsProps {
  fields: PluginField[]
  /** The names of those that are saved, which an empty field keeps. */
  saved: string[]
}

function Secrets({ fields, saved }: SecretsProps) {
  return fields.map((field) => (
    <SecretField key={field.key} field={field} saved={saved.includes(field.key)} />
  ))
}

function SecretField({ field, saved }: { field: PluginField; saved: boolean }) {
  const { key, label, help, type, required, placeholder } = field
  const [removing, setRemoving] = useState(false)

  // Such as a private key of several lines, or a choice that goes along with a credential.
  if (type !== 'secret' && type !== 'string' && type !== 'url') {
    return (
      <SchemaFields
        fields={[{ ...field, required: required && !saved }]}
        values={{}}
        prefix={SECRET}
      />
    )
  }

  return (
    <div className="grid gap-2">
      <Field
        label={label}
        name={SECRET + key}
        type="password"
        placeholder={saved ? 'Saved. Leave blank to keep it' : placeholder}
        hint={help}
        maxLength={MAX_SECRET}
        // Not a password of this site, so nothing for the browser to fill in or to keep.
        autoComplete="off"
        data-1p-ignore
        data-lpignore="true"
        required={required && !saved}
        disabled={removing}
      />
      {saved && !required && (
        <label className="flex items-center gap-2 text-xs text-muted-foreground">
          <input
            type="checkbox"
            name={REMOVE + key}
            className="lein-check"
            checked={removing}
            onChange={({ currentTarget }) => setRemoving(currentTarget.checked)}
          />
          Remove the saved one
        </label>
      )}
    </div>
  )
}

const POLLING = 'polling'
const WEBHOOK = 'webhook'

const MODES = [
  { value: POLLING, label: 'Ask Telegram for them' },
  { value: WEBHOOK, label: 'Have Telegram send them (webhook)' },
]

function TelegramFields({ kind, channel }: ChannelFieldsProps) {
  const [mode, setMode] = useState(channel?.config.mode === WEBHOOK ? WEBHOOK : POLLING)

  return (
    <>
      <p className="text-sm text-muted-foreground">
        Make a bot with <ExternalLink to="https://t.me/BotFather">@BotFather</ExternalLink> that is
        for The Ark alone, and enter its token here. Only one program can read what is written to a
        bot, so one that something else uses already does not work.
      </p>
      <Secrets
        fields={kind.secret_schema.map((field) => ({
          ...field,
          help: channel?.linked_to
            ? 'With another token, the chat has to be linked again.'
            : undefined,
        }))}
        saved={channel?.secret_fields ?? []}
      />
      <div className="grid gap-1.5">
        <SelectField
          label="How it gets your answers"
          name={`${CONFIG}mode`}
          value={mode}
          onChange={({ currentTarget }) => setMode(currentTarget.value)}
          options={MODES}
        />
        <p className="text-xs text-muted-foreground">
          {mode === WEBHOOK
            ? 'Telegram has to reach The Ark for this, at a public address that begins with https.'
            : 'Works everywhere, also where nobody can reach The Ark from outside.'}
        </p>
      </div>
    </>
  )
}

/** What the API needs of the form. What it does not ask for stays as it is. */
export function readChannel(
  form: FormData,
  kind: PluginManifest,
  channel: AlertChannelBody | null,
): AlertChannelSettings {
  const removed = kind.secret_schema.map(({ key }) => key).filter((key) => form.has(REMOVE + key))
  const secret = secretWith(readFields(form, kind.secret_schema, SECRET), removed)

  return {
    name: textOf(form, 'name'),
    enabled: form.has('enabled'),
    config: configWith(
      channel?.config ?? {},
      kind.config_schema.map(({ key }) => key),
      readFields(form, kind.config_schema, CONFIG),
    ),
    ...(Object.keys(secret).length > 0 && { secret }),
  }
}

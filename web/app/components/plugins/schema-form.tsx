import { useId, useState } from 'react'

import type { ConnectorBody, PluginField, PluginManifest } from '~/api/client'
import type { ConnectorForm } from '~/components/connectors/connector-dialog'
import { Field, textOf } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { SwitchField } from '~/components/form-switch'

type Values = Record<string, unknown>

const MAX_TEXT = 4000
const MAX_SECRET = 1024

/** The names of the fields in a form. They must not be those that the form itself has. */
const CONFIG = 'config.'
const SECRET = 'secret.'
/** Is there while the credentials are asked for. No field has a name like this. */
const ENTERED = '$credentials'

/** A form for the connectors of any plugin, made from what the plugin says about its fields. */
export const schemaForm = (plugin: PluginManifest): ConnectorForm => ({
  kind: plugin.id,
  noun: 'connector',
  fields: (connector) => <SchemaForm plugin={plugin} connector={connector} />,
  read: (form) => ({
    config: readFields(form, plugin.config_schema, CONFIG),
    // An empty one keeps what is saved.
    secret: form.has(ENTERED) ? readFields(form, plugin.secret_schema, SECRET) : {},
  }),
})

interface SchemaFormProps {
  plugin: PluginManifest
  /** The connector to change, or null for a new one. */
  connector: ConnectorBody | null
}

export function SchemaForm({ plugin, connector }: SchemaFormProps) {
  const { config_schema, secret_schema } = plugin

  return (
    <>
      <SchemaFields
        fields={config_schema}
        values={connector?.config ?? {}}
        prefix={CONFIG}
        fresh={!connector}
      />
      {secret_schema.length > 0 && (
        <Credentials fields={secret_schema} saved={connector?.has_secret ?? false} />
      )}
    </>
  )
}

/**
 * The credentials, all of them or none: the API keeps what is saved or takes what is new in its place,
 * so one that is left out of the new ones would be gone.
 */
function Credentials({ fields, saved }: { fields: PluginField[]; saved: boolean }) {
  const [replacing, setReplacing] = useState(false)

  return (
    <fieldset className="grid gap-4 rounded-(--radius) border border-border p-4">
      <legend className="px-1 text-sm">Credentials</legend>
      {saved && !replacing ? (
        <>
          <p className="text-xs text-muted-foreground">
            Saved, and never shown again. If the connector leads somewhere else, they are needed
            again.
          </p>
          <button
            type="button"
            className="lein-button lein-button-small justify-self-start"
            onClick={() => setReplacing(true)}
          >
            Enter new ones
          </button>
        </>
      ) : (
        <>
          <input type="hidden" name={ENTERED} value="1" />
          {fields.map((field) => (
            <SecretInput key={field.key} field={field} />
          ))}
          <p className="text-xs text-muted-foreground">
            {saved
              ? 'These take the place of everything that is saved, also of what is left empty here.'
              : 'Stored encrypted, and never shown again.'}
          </p>
          {saved && (
            <button
              type="button"
              className="lein-button lein-button-small justify-self-start"
              onClick={() => setReplacing(false)}
            >
              Keep what is saved
            </button>
          )}
        </>
      )}
    </fieldset>
  )
}

interface SchemaFieldsProps {
  fields: PluginField[]
  values: Values
  prefix: string
  /** Whether nothing was entered before, so that the defaults are what to begin with. */
  fresh?: boolean
}

/** An input for each field, by its type. */
export function SchemaFields({ fields, values, prefix, fresh = false }: SchemaFieldsProps) {
  return fields.map((field) => (
    <SchemaInput
      key={field.key}
      field={field}
      name={prefix + field.key}
      // A field that is not in a config is as it is by default, also in one that was saved.
      value={values[field.key] ?? (fresh || field.type === 'boolean' ? field.default : undefined)}
    />
  ))
}

function SchemaInput({ field, name, value }: { field: PluginField; name: string; value: unknown }) {
  const { label, help, type, required, placeholder, options = [] } = field
  const common = { label, name, hint: help, required, autoComplete: 'off' }

  switch (type) {
    case 'boolean':
      return <SwitchField label={label} name={name} hint={help} defaultChecked={value === true} />
    case 'number':
      return (
        <Field
          {...common}
          type="number"
          step="any"
          placeholder={placeholder ?? textFor(field.default)}
          defaultValue={typeof value === 'number' ? value : ''}
        />
      )
    case 'select': {
      const chosen = textFor(value) || (required ? '' : textFor(field.default))

      return (
        <div className="grid gap-1.5">
          <SelectField
            label={label}
            name={name}
            required={required}
            defaultValue={chosen}
            options={[...emptyOption(field, chosen), ...options]}
          />
          {help && <p className="text-xs text-muted-foreground">{help}</p>}
        </div>
      )
    }
    case 'textarea':
    case 'json':
      return <LongField field={field} name={name} value={value} />
    case 'url':
      return (
        <Field
          {...common}
          type="url"
          pattern="[hH][tT][tT][pP][sS]?://.+"
          title="Starts with http:// or https://"
          placeholder={placeholder}
          defaultValue={textFor(value)}
          maxLength={2048}
        />
      )
    default:
      return (
        <Field
          {...common}
          placeholder={placeholder}
          defaultValue={textFor(value)}
          maxLength={MAX_TEXT}
        />
      )
  }
}

/** What stands for nothing. A choice that is needed is made by whoever fills this in. */
function emptyOption({ required, default: usual, options = [] }: PluginField, chosen: string) {
  if (!required && usual === undefined) {
    return [{ value: '', label: 'None' }]
  }

  return options.some(({ value }) => value === chosen) ? [] : [{ value: '', label: 'Choose one' }]
}

/** A text of several lines, or JSON, which has to be right before the form can be sent. */
function LongField({ field, name, value }: { field: PluginField; name: string; value: unknown }) {
  const id = useId()
  const { label, help, type, required, placeholder } = field
  const json = type === 'json'
  const [wrong, setWrong] = useState(false)

  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-sm">
        {label}
      </label>
      <textarea
        id={id}
        name={name}
        className="lein-field min-h-0!"
        rows={json ? 6 : 3}
        defaultValue={json ? jsonFor(value) : textFor(value)}
        placeholder={placeholder}
        aria-describedby={help || wrong ? `${id}-hint` : undefined}
        aria-invalid={wrong}
        spellCheck={!json}
        required={required}
        onChange={({ currentTarget }) => {
          const odd = json && parse(currentTarget.value) === undefined

          currentTarget.setCustomValidity(odd ? 'This is not JSON.' : '')
          setWrong(odd)
        }}
      />
      {(help || wrong) && (
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {wrong && <span className="text-destructive">This is not JSON yet. </span>}
          {help}
        </p>
      )}
    </div>
  )
}

/** A part of the credentials. */
function SecretInput({ field }: { field: PluginField }) {
  const { key, label, help, type, required, placeholder, secret } = field
  const name = SECRET + key

  // Such as a private key, whose line breaks count, or a choice that goes along with a credential.
  if (type !== 'secret' && type !== 'string' && type !== 'url') {
    return <SchemaInput field={field} name={name} value={undefined} />
  }

  return (
    <Field
      label={label}
      name={name}
      // Not a credential by itself, such as the name of one.
      type={secret ? 'password' : 'text'}
      hint={help}
      placeholder={placeholder}
      maxLength={MAX_SECRET}
      // Not a password of this site, so nothing for the browser to fill in or to keep.
      autoComplete="off"
      data-1p-ignore
      data-lpignore="true"
      required={required}
    />
  )
}

/** Reads the fields. What is empty is left out, which is not the same as an empty text. */
export function readFields(form: FormData, fields: PluginField[], prefix: string): Values {
  return Object.fromEntries(
    fields.flatMap(({ key, type }): [string, unknown][] => {
      const name = prefix + key

      if (type === 'boolean') {
        return [[key, form.has(name)]]
      }

      const text = textOf(form, name)

      if (text.trim() === '') {
        return []
      }

      switch (type) {
        case 'number':
          return [[key, Number(text)]]
        case 'json':
          // The API says what is wrong with what is no JSON.
          return [[key, parse(text) ?? text]]
        case 'textarea':
          return [[key, text]]
        default:
          return [[key, text.trim()]]
      }
    }),
  )
}

const textFor = (value: unknown): string =>
  typeof value === 'string' || typeof value === 'number' ? String(value) : ''

const jsonFor = (value: unknown): string =>
  value === undefined || value === null ? '' : JSON.stringify(value, null, 2)

/** What a text is as JSON, or undefined if it is none. Nothing at all is null. */
function parse(text: string): unknown {
  if (text.trim() === '') {
    return null
  }

  try {
    return JSON.parse(text)
  } catch {
    return undefined
  }
}

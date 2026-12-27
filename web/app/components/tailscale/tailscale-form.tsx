import { useState } from 'react'

import type { ConnectorBody } from '~/api/client'
import { SecretField, type ConnectorForm } from '~/components/connectors/connector-dialog'
import { Field, textOf } from '~/components/form'
import { SelectField } from '~/components/form-select'

const MODES = [
  { value: 'oauth', label: 'OAuth client' },
  { value: 'api_key', label: 'API key' },
]

export const TAILSCALE_FORM: ConnectorForm = {
  kind: 'tailscale',
  noun: 'tailnet',
  fields: (connector) => <TailscaleFields connector={connector} />,
  read(form) {
    const mode = textOf(form, 'auth_mode')
    const address = textOf(form, 'base_url').trim()

    return {
      config: {
        tailnet: textOf(form, 'tailnet').trim(),
        auth_mode: mode,
        expiry_warn_days: Number(textOf(form, 'expiry_warn_days')),
        ...(address && { base_url: address }),
      },
      secret:
        mode === 'api_key'
          ? { api_key: textOf(form, 'api_key').trim() }
          : {
              client_id: textOf(form, 'client_id').trim(),
              client_secret: textOf(form, 'client_secret').trim(),
            },
    }
  },
}

function TailscaleFields({ connector }: { connector: ConnectorBody | null }) {
  const config = connector?.config ?? {}
  const before = config.auth_mode === 'api_key' ? 'api_key' : 'oauth'
  const [mode, setMode] = useState(before)
  // The credentials of one kind are of no use for the other.
  const saved = (connector?.has_secret ?? false) && mode === before

  return (
    <>
      <div className="grid items-start gap-4 sm:grid-cols-[1fr_9rem]">
        <Field
          label="Tailnet"
          name="tailnet"
          defaultValue={typeof config.tailnet === 'string' ? config.tailnet : '-'}
          hint="A dash is the one that the credentials belong to."
          maxLength={253}
          autoComplete="off"
          autoCapitalize="off"
          required
        />
        <Field
          label="Warn before (days)"
          name="expiry_warn_days"
          type="number"
          min={1}
          max={90}
          defaultValue={typeof config.expiry_warn_days === 'number' ? config.expiry_warn_days : 14}
          required
        />
      </div>
      <SelectField
        label="Sign in with"
        name="auth_mode"
        options={MODES}
        value={mode}
        onChange={({ target }) => setMode(target.value === 'api_key' ? 'api_key' : 'oauth')}
      />
      {mode === 'api_key' ? (
        <SecretField
          key="api_key"
          label="API key"
          name="api_key"
          saved={saved}
          placeholder="tskey-api-…"
          hint="Lasts 90 days at most. An OAuth client does not expire."
        />
      ) : (
        <div key="oauth" className="grid gap-4 sm:grid-cols-2">
          <Field
            label="Client ID"
            name="client_id"
            placeholder={saved ? 'Saved' : undefined}
            maxLength={1024}
            autoComplete="off"
            required={!saved}
          />
          <SecretField
            label="Client secret"
            name="client_secret"
            saved={saved}
            placeholder="tskey-client-…"
          />
        </div>
      )}
      {saved && (
        <p className="-mt-2 text-xs text-muted-foreground">
          Leave this empty to keep what is saved. Another tailnet or address needs it again.
        </p>
      )}
      <Field
        label="Address of the API"
        name="base_url"
        type="url"
        pattern="[hH][tT][tT][pP][sS]?://.+"
        title="Starts with http:// or https://"
        defaultValue={typeof config.base_url === 'string' ? config.base_url : ''}
        placeholder="https://api.tailscale.com"
        hint="Only for a control server of your own."
        maxLength={2048}
        autoComplete="off"
      />
    </>
  )
}

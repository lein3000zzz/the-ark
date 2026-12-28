import type { ConnectorBody } from '~/api/client'
import { SecretField, type ConnectorForm } from '~/components/connectors/connector-dialog'
import { Field, textOf } from '~/components/form'
import { SwitchField } from '~/components/form-switch'

export const CLIPROXY_FORM: ConnectorForm = {
  kind: 'cliproxy',
  noun: 'proxy',
  fields: (connector) => <CLIProxyFields connector={connector} />,
  read: (form) => ({
    config: {
      base_url: textOf(form, 'base_url').trim(),
      tls_skip_verify: form.has('tls_skip_verify'),
      allow_management_actions: form.has('allow_management_actions'),
    },
    secret: { management_key: textOf(form, 'management_key').trim() },
  }),
}

function CLIProxyFields({ connector }: { connector: ConnectorBody | null }) {
  const config = connector?.config ?? {}
  const saved = connector?.has_secret ?? false

  return (
    <>
      <Field
        label="Address"
        name="base_url"
        type="url"
        pattern="[hH][tT][tT][pP][sS]?://.+"
        title="Starts with http:// or https://"
        defaultValue={typeof config.base_url === 'string' ? config.base_url : ''}
        placeholder="http://192.168.1.10:8317"
        hint="Where clients reach it, without /v1."
        maxLength={2048}
        autoComplete="off"
        required
      />
      <SecretField
        label="Management key"
        name="management_key"
        saved={saved}
        hint={
          saved
            ? 'Leave this empty to keep the saved key. Another address, or another choice about the certificate, needs it again.'
            : 'Not one of the keys that clients use.'
        }
      />
      <SwitchField
        label="Accept any certificate"
        name="tls_skip_verify"
        defaultChecked={config.tls_skip_verify === true}
        hint="Anyone between here and there could then read the key, which may change everything about the proxy."
      />
      <SwitchField
        label="Allow management actions"
        name="allow_management_actions"
        defaultChecked={config.allow_management_actions === true}
        hint="Lets this dashboard turn accounts on and off, reset quotas and cooldowns, renew tokens and change settings of the proxy. Each of these goes into the audit log. Without it, the dashboard only reads."
      />
    </>
  )
}
